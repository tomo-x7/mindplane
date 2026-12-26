package nativerelease

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"

	"github.com/tomo-x7/mindplane/apps/board-server/internal/releaseauth"
)

const (
	MaxPackage = 128 << 20
	maxProgram = 120 << 20
	releaseAPI = 1
)

var (
	invalidPackage = errors.New("invalid or incompatible native release")
	versionName    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	slotName       = regexp.MustCompile(`^adapter-[a-z0-9][a-z0-9-]{0,47}$`)
	digestPattern  = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

type Manifest struct {
	Slot    string `json:"slot"`
	Version string `json:"version"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
	API     int    `json:"api"`
	SHA256  string `json:"sha256"`
}

func validSlot(slot string) bool {
	return slot == "board-server" || slotName.MatchString(slot)
}

func (manifest Manifest) valid() bool {
	return validSlot(manifest.Slot) && versionName.MatchString(manifest.Version) &&
		manifest.API == releaseAPI && digestPattern.MatchString(manifest.SHA256)
}

func BuildPackage(programPath, privateKey string, release Manifest) ([]byte, string, error) {
	program, err := readFile(programPath, maxProgram)
	if err != nil {
		return nil, "", err
	}
	release.API = releaseAPI
	release.SHA256 = digest(program)
	if !release.valid() || !matchesTarget(program, release.OS, release.Arch) {
		return nil, "", invalidPackage
	}
	var key ed25519.PrivateKey
	if privateKey != "" {
		key, err = releaseauth.Private(privateKey)
		if err != nil {
			return nil, "", err
		}
	}
	manifest, err := json.Marshal(release)
	if err != nil {
		return nil, "", err
	}
	var output bytes.Buffer
	archive := zip.NewWriter(&output)
	members := map[string][]byte{"manifest.json": manifest, "program": program}
	names := []string{"manifest.json", "program"}
	if key != nil {
		members["manifest.sig"] = []byte(releaseauth.Sign(key, manifest))
		names = append(names, "manifest.sig")
	}
	for _, name := range names {
		entry, err := archive.Create(name)
		if err != nil {
			return nil, "", err
		}
		if _, err := entry.Write(members[name]); err != nil {
			return nil, "", err
		}
	}
	if err := archive.Close(); err != nil {
		return nil, "", err
	}
	if key == nil {
		return output.Bytes(), "", nil
	}
	return output.Bytes(), releaseauth.Sign(key, output.Bytes()), nil
}

func digest(data []byte) string {
	checksum := sha256.Sum256(data)
	return hex.EncodeToString(checksum[:])
}

func readFile(path string, size int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readLimit(f, size)
}

func readLimit(reader io.Reader, size int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(reader, size+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > size {
		return nil, invalidPackage
	}
	return data, nil
}

func matchesTarget(program []byte, targetOS, arch string) bool {
	if arch != "amd64" && arch != "arm64" {
		return false
	}
	reader := bytes.NewReader(program)
	switch targetOS {
	case "linux":
		file, err := elf.NewFile(reader)
		if err != nil {
			return false
		}
		return file.Class == elf.ELFCLASS64 && (file.Type == elf.ET_EXEC || file.Type == elf.ET_DYN) &&
			((arch == "amd64" && file.Machine == elf.EM_X86_64) || (arch == "arm64" && file.Machine == elf.EM_AARCH64))
	case "windows":
		file, err := pe.NewFile(reader)
		if err != nil || file.OptionalHeader == nil || file.Characteristics&pe.IMAGE_FILE_DLL != 0 {
			return false
		}
		return (arch == "amd64" && file.Machine == pe.IMAGE_FILE_MACHINE_AMD64) || (arch == "arm64" && file.Machine == pe.IMAGE_FILE_MACHINE_ARM64)
	case "darwin":
		want := macho.CpuAmd64
		if arch == "arm64" {
			want = macho.CpuArm64
		}
		if file, err := macho.NewFile(reader); err == nil {
			return file.Cpu == want && file.Type == macho.TypeExec
		}
		if file, err := macho.NewFatFile(reader); err == nil {
			for _, candidate := range file.Arches {
				if candidate.Cpu == want && candidate.Type == macho.TypeExec {
					return true
				}
			}
		}
	}
	return false
}
