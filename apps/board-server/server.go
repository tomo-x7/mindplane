package boardserver

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/tomo-x7/mindplane/apps/board-server/internal/agent"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/board"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/boardtools"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/chatrun"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/guestshare"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/ownerauth"
)

const defaultBoardPath = "data/board.mindplane"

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
	ui := flags.String("ui", "apps/web/dist", "directory containing the built Web UI")
	boardPath := flags.String("board", defaultBoardPath, "board state file")
	aiConfig := flags.String("ai-config", "", "path to a trusted local AI provider configuration")
	boardMCP := flags.Bool("board-mcp", false, "grant each AI turn board read and pointer tools")
	boardWrites := flags.Bool("board-mcp-write", false, "allow AI to save board edits via MCP")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}

	if *port < 1 || *port > 65535 {
		return errors.New("port must be between 1 and 65535")
	}
	index, err := os.Stat(filepath.Join(*ui, "index.html"))
	if err != nil || !index.Mode().IsRegular() {
		return fmt.Errorf("Web UI missing in %q; run npm ci and npm run build", *ui)
	}
	legacyPath := ""
	if *boardPath == defaultBoardPath {
		legacyPath = "data/board.json"
	}
	store, err := board.Open(*boardPath, legacyPath)
	if err != nil {
		return err
	}

	provider, err := agent.Load(*aiConfig)
	if err != nil {
		return fmt.Errorf("AI configuration: %w", err)
	}
	var tools *boardtools.Host
	var grant func() (agent.MCPConnection, func(), error)
	if *boardMCP || *boardWrites {
		if provider == nil {
			return errors.New("board MCP requires an AI provider")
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
	chats.Register(mux)
	if tools != nil {
		tools.Register(mux)
	}
	share := guestshare.New(store, policy.secure)
	share.RegisterOwner(mux)
	mux.Handle("/", http.FileServer(http.Dir(*ui)))
	routes := http.NewServeMux()
	routes.Handle("/api/guest/", share.GuestHandler())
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
