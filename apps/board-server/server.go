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
)

const defaultBoardPath = "data/board.mindplane"

// Run starts the local Board Server with the given CLI arguments.
func Run(args []string) error {
	flags := flag.NewFlagSet("mindplane", flag.ContinueOnError)
	port := flags.Int("port", 3000, "loopback HTTP port")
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

	address := fmt.Sprintf("127.0.0.1:%d", *port)
	localhost := fmt.Sprintf("localhost:%d", *port)
	origins := map[string]string{address: "http://" + address, localhost: "http://" + localhost}
	mux := http.NewServeMux()
	mux.Handle("/api/board", store)
	mux.HandleFunc("/api/board/archive", store.Download)
	chats.Register(mux)
	if tools != nil {
		tools.Register(mux)
	}
	mux.Handle("/", http.FileServer(http.Dir(*ui)))

	listener, err := net.Listen("tcp4", address)
	if err != nil {
		return err
	}
	server := &http.Server{
		Handler:           localOnly(origins, mux),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       time.Minute,
	}
	log.Printf("Mindplane: http://%s", address)
	signaled, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	serverError := make(chan error, 1)
	go func() { serverError <- server.Serve(listener) }()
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

func localOnly(origins map[string]string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		origin, allowed := origins[r.Host]
		fetchSite := r.Header.Get("Sec-Fetch-Site")
		if !allowed || r.Header.Get("Forwarded") != "" || r.Header.Get("X-Forwarded-Host") != "" ||
			r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("X-Forwarded-Proto") != "" ||
			fetchSite == "cross-site" || fetchSite == "same-site" {
			http.Error(w, "local access only", http.StatusForbidden)
			return
		}
		requestOrigin := r.Header.Get("Origin")
		if (requestOrigin != "" || (r.Method != http.MethodGet && r.Method != http.MethodHead)) && requestOrigin != origin {
			http.Error(w, "invalid origin", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}
