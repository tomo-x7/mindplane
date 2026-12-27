package boardserver

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/pion/webrtc/v4"

	"github.com/tomo-x7/mindplane/apps/board-server/internal/agent"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/board"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/boardtools"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/chatrun"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/guestshare"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/joinai"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/nativerelease"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/ownerauth"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/peerboard"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/webrelease"
)

const defaultBoardPath = "data/board.mindplane"

var bundledWeb fs.FS

// Run starts the local Board Server with the given CLI arguments.
func Run(args []string) error {
	flags := flag.NewFlagSet("mindplane", flag.ContinueOnError)
	port := flags.Int("port", 3000, "HTTP port")
	bind := flags.String("listen", "127.0.0.1", "listener IP address")
	mode := flags.String("auth", ownerauth.Local, "Owner authentication mode (local, pairing, cloudflare-access)")
	public := flags.String("public-origin", "", "externally visible HTTPS origin")
	cert := flags.String("tls-cert", "", "TLS certificate path")
	key := flags.String("tls-key", "", "TLS private key path")
	proxy := flags.Bool("behind-tls-proxy", false, "accept a trusted TLS reverse proxy on loopback")
	devices := flags.String("owner-devices", "", "Owner device state file, separate from the board")
	issuer := flags.String("access-issuer", "", "Cloudflare Access HTTPS team domain")
	audience := flags.String("access-audience", "", "Cloudflare Access application audience")
	email := flags.String("access-owner", "", "single Owner email admitted by Cloudflare Access")
	ui := flags.String("ui", "", "override the bundled Web UI with a directory (source build defaults to apps/web/dist)")
	uiKey := flags.String("ui-release-key", "", "trusted Ed25519 Web UI signing public key (PEM)")
	uiRoot := flags.String("ui-releases", "", "directory holding installed Web UI releases")
	nativeKey := flags.String("native-release-key", "", "trusted Ed25519 native release public key (PEM)")
	nativeRoot := flags.String("native-releases", "", "directory holding Board Server and adapter releases")
	releaseRepo := flags.String("release-repo", "", "trusted public GitHub repository URL for release updates")
	boardPath := flags.String("board", defaultBoardPath, "board state file")
	aiConfig := flags.String("ai-config", "", "path to a trusted local AI provider configuration")
	aiProviders := flags.String("ai-providers", "", "directory of trusted local AI provider JSON configurations")
	boardMCP := flags.Bool("board-mcp", false, "grant each AI turn board read and pointer tools")
	boardWrites := flags.Bool("board-mcp-write", false, "allow AI to save board edits via MCP")
	peerEnabled := flags.Bool("webrtc", false, "allow guests to use a WebRTC data channel")
	stun := flags.String("stun", "", "comma-separated STUN URLs for WebRTC")
	turn := flags.String("turn", "", "comma-separated TURN URLs for WebRTC")
	turnUser := flags.String("turn-user", "", "TURN username (password read from MINDPLANE_TURN_CREDENTIAL)")
	signaling := flags.String("signaling", "", "URL of the optional external signaling service")
	guestWeb := flags.String("guest-web", "", "static Mindplane UI URL for external signaling invites")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}

	if *port < 1 || *port > 65535 {
		return errors.New("port must be between 1 and 65535")
	}
	if *uiRoot == "" {
		*uiRoot = filepath.Join(filepath.Dir(*boardPath), "web-releases")
	}
	var web *webrelease.Manager
	var err error
	if *ui == "" && bundledWeb != nil {
		web, err = webrelease.OpenFS(bundledWeb, *uiRoot, *uiKey)
	} else {
		if *ui == "" {
			*ui = "apps/web/dist"
		}
		web, err = webrelease.Open(*ui, *uiRoot, *uiKey)
	}
	if err != nil {
		return err
	}
	legacyPath := ""
	if *boardPath == defaultBoardPath {
		legacyPath = "data/board.json"
	}
	store, err := board.Open(*boardPath, legacyPath)
	if err != nil {
		return err
	}

	var native *nativerelease.Manager
	var resolveAdapter func(string) (string, error)
	if *nativeKey != "" || *releaseRepo != "" {
		if *nativeRoot == "" {
			*nativeRoot = filepath.Join(filepath.Dir(*boardPath), "native-releases")
		}
		native, err = nativerelease.OpenWithGitHub(*nativeRoot, *nativeKey, *releaseRepo)
		if err != nil {
			return err
		}
		resolveAdapter = native.ResolveAdapter
	}
	registry, provider, err := agent.OpenRegistry(*aiConfig, *aiProviders, filepath.Join(filepath.Dir(*boardPath), "ai-selection.json"), resolveAdapter)
	if err != nil {
		return fmt.Errorf("AI configuration: %w", err)
	}
	var tools *boardtools.Host
	var grant func() (agent.MCPConnection, func(), error)
	if *boardMCP || *boardWrites {
		if provider == nil && *aiProviders == "" && *aiConfig == "" {
			return errors.New("board MCP requires an AI provider configuration")
		}
		tools, err = boardtools.Open(store, *boardWrites)
		if err != nil {
			return err
		}
		defer tools.Close()
		grant = tools.Grant
	}
	chats := chatrun.New(store, provider, grant)

	policy, err := (listenOptions{
		mode: *mode, ip: *bind, port: *port, public: *public, cert: *cert, key: *key, behindTLS: *proxy,
	}).policy()
	if err != nil {
		return err
	}
	lifetime, end := context.WithCancel(context.Background())
	defer end()
	if *devices == "" {
		*devices = filepath.Join(filepath.Dir(*boardPath), "owner-devices.json")
	}
	gate, err := ownerauth.Open(lifetime, ownerauth.Config{
		Mode: *mode, Secure: policy.secure, DeviceFile: *devices,
		AccessIssuer: *issuer, AccessAudience: *audience, OwnerEmail: *email,
	})
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	gate.Register(mux)
	mux.Handle("/api/board", store)
	mux.HandleFunc("/api/board/archive", store.Download)
	mux.HandleFunc("GET /api/board/backup", store.DownloadBackup)
	mux.HandleFunc("GET /api/diagnostics", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(struct {
			Storage board.StorageStatus `json:"storage"`
			AI      chatrun.RunStatus   `json:"ai"`
			WebRTC  bool                `json:"webrtc"`
			Relay   bool                `json:"relay"`
		}{store.StorageStatus(), chats.RunStatus(), *peerEnabled || *signaling != "", *signaling != ""})
	})
	chats.Register(mux)
	joining := joinai.New(chats.Provider, *boardMCP || *boardWrites, *boardWrites)
	defer joining.Close()
	joining.Register(mux)
	registry.Register(mux, chats.SetProvider)
	if tools != nil {
		tools.Register(mux)
	}
	share := guestshare.New(store, policy.secure)
	share.OnChatUpdate(chats.Notify)
	defer share.Close()
	share.RegisterOwner(mux)
	store.RegisterRestore(mux, func(replace func() error) error {
		return share.ReplaceBoard(func() error { return chats.ReplaceBoard(replace) })
	})
	web.Register(mux)
	if native != nil {
		native.Register(mux)
	}
	mux.Handle("/", web)
	routes := http.NewServeMux()
	routes.Handle("/api/guest/", share.GuestHandler())
	var peers *peerboard.Hub
	if *peerEnabled || *signaling != "" {
		var ice []webrtc.ICEServer
		for _, address := range strings.Split(*stun, ",") {
			if address = strings.TrimSpace(address); address != "" {
				if !strings.HasPrefix(address, "stun:") && !strings.HasPrefix(address, "stuns:") {
					return errors.New("STUN URLs must use stun: or stuns:")
				}
				ice = append(ice, webrtc.ICEServer{URLs: []string{address}})
			}
		}
		if *turn != "" {
			credential := os.Getenv("MINDPLANE_TURN_CREDENTIAL")
			if *turnUser == "" || credential == "" {
				return errors.New("TURN requires -turn-user and MINDPLANE_TURN_CREDENTIAL")
			}
			var servers []string
			for _, address := range strings.Split(*turn, ",") {
				address = strings.TrimSpace(address)
				if !strings.HasPrefix(address, "turn:") && !strings.HasPrefix(address, "turns:") {
					return errors.New("TURN URLs must use turn: or turns:")
				}
				servers = append(servers, address)
			}
			ice = append(ice, webrtc.ICEServer{URLs: servers, Username: *turnUser, Credential: credential})
		}
		peers = peerboard.New(store, share, ice)
		defer peers.Close()
		peers.Register(routes)
		if *signaling != "" {
			relay, err := peerboard.NewRelay(peers, *signaling, *guestWeb, os.Getenv("MINDPLANE_SIGNAL_CREATE_TOKEN"))
			if err != nil {
				return err
			}
			share.UseRelay(relay.Invite)
		}
	}
	routes.Handle("/", gate.Guard(mux))

	listener, err := net.Listen("tcp", policy.address)
	if err != nil {
		return err
	}
	server := &http.Server{
		Handler:           originGuard(policy, routes),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       time.Minute,
	}
	if *public != "" {
		log.Printf("Mindplane: %s", *public)
	} else {
		log.Printf("Mindplane: http://%s", policy.address)
	}
	signaled, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	serverError := make(chan error, 1)
	go func() {
		if *cert != "" {
			serverError <- server.ServeTLS(listener, *cert, *key)
		} else {
			serverError <- server.Serve(listener)
		}
	}()
	select {
	case <-signaled.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		chats.Stop(shutdown)
		share.Close()
		if peers != nil {
			peers.Close()
		}
		if err := server.Shutdown(shutdown); err != nil {
			server.Close()
			return err
		}
		return nil
	case err := <-serverError:
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		chats.Stop(shutdown)
		return err
	}
}
