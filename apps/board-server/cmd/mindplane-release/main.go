package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"syscall"

	"github.com/tomo-x7/mindplane/apps/board-server/internal/disk"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/nativerelease"
)

func main() {
	err := execute(os.Args[1:])
	if err == nil {
		return
	}
	var child *exec.ExitError
	if errors.As(err, &child) && child.ExitCode() > 0 {
		os.Exit(child.ExitCode())
	}
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

func execute(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: mindplane-release <package|update|install|list|rollback|run> [options]")
	}
	action := args[0]
	if action == "package" {
		return packageRelease(args[1:])
	}
	flags := flag.NewFlagSet(action, flag.ContinueOnError)
	root := flags.String("root", "data/native-releases", "component release directory")
	key := flags.String("key", "", "trusted Ed25519 public key in PEM format")
	repository := flags.String("repo", "", "trusted public GitHub release repository URL")
	slot := flags.String("slot", "board-server", "board-server or adapter-NAME")
	archive := flags.String("archive", "", "signed ZIP file to install")
	tag := flags.String("tag", "", "stable GitHub release tag, defaults to the latest release")
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	manager, err := nativerelease.OpenWithGitHub(*root, *key, *repository)
	if err != nil {
		return err
	}
	ctx := context.Background()
	switch action {
	case "update":
		state, err := manager.UpdateFromGitHub(ctx, *slot, *tag)
		return display(state, err)
	case "install":
		data, err := boundedFile(*archive, nativerelease.MaxPackage)
		if err != nil {
			return err
		}
		signature, err := boundedFile(*archive+".sig", 256)
		if err != nil {
			return err
		}
		state, err := manager.Install(ctx, data, string(signature))
		return display(state, err)
	case "rollback":
		state, err := manager.Rollback(ctx, *slot)
		return display(state, err)
	case "list":
		states, err := manager.States()
		return display(states, err)
	case "run":
		path, err := manager.Resolve(*slot)
		if err != nil {
			return err
		}
		childArgs := flags.Args()
		if *slot == "board-server" && *repository != "" {
			config := []string{"-release-repo", *repository, "-native-releases", *root}
			if *key != "" {
				config = append(config, "-native-release-key", *key)
			}
			childArgs = append(config, childArgs...)
		}
		return runProgram(path, childArgs)
	default:
		return errors.New("unknown action; use package, update, install, list, rollback, or run")
	}
}

func packageRelease(args []string) error {
	flags := flag.NewFlagSet("package", flag.ContinueOnError)
	binary := flags.String("binary", "", "compiled executable to package")
	key := flags.String("key", "", "optional Ed25519 private key for manually installed packages")
	out := flags.String("out", "", "output ZIP filename")
	slot := flags.String("slot", "board-server", "board-server or adapter-NAME")
	version := flags.String("version", "", "release version")
	targetOS := flags.String("os", runtime.GOOS, "target operating system")
	targetArch := flags.String("arch", runtime.GOARCH, "target architecture")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	pkg, signature, err := nativerelease.BuildPackage(*binary, *key, nativerelease.Manifest{
		Slot: *slot, Version: *version, OS: *targetOS, Arch: *targetArch,
	})
	if err != nil {
		return err
	}
	if err := disk.WriteAtomic(*out, pkg); err != nil {
		return err
	}
	if signature != "" {
		return disk.WriteAtomic(*out+".sig", []byte(signature+"\n"))
	}
	return nil
}

func display(data any, err error) error {
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(data)
}

func boundedFile(path string, limit int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if int64(len(data)) > limit {
		return nil, errors.New("release file exceeds the size limit")
	}
	return data, err
}

func runProgram(path string, args []string) error {
	child := exec.Command(path, args...)
	child.Stdout, child.Stderr, child.Stdin = os.Stdout, os.Stderr, os.Stdin
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)
	if err := child.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- child.Wait() }()
	for {
		select {
		case err := <-done:
			return err
		case forwarded := <-signals:
			if runtime.GOOS != "windows" {
				_ = child.Process.Signal(forwarded)
			}
		}
	}
}
