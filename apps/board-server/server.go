package boardserver

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/tomo-x7/mindplane/apps/board-server/internal/board"
)

const defaultBoardPath = "data/board.mindplane"

// Run starts the local Board Server with the given CLI arguments.
func Run(args []string) error {
	flags := flag.NewFlagSet("mindplane", flag.ContinueOnError)
	port := flags.Int("port", 3000, "loopback HTTP port")
	ui := flags.String("ui", "apps/web/dist", "directory containing the built Web UI")
	boardPath := flags.String("board", defaultBoardPath, "board state file")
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

	address := fmt.Sprintf("127.0.0.1:%d", *port)
	localhost := fmt.Sprintf("localhost:%d", *port)
	origins := map[string]string{address: "http://" + address, localhost: "http://" + localhost}
	mux := http.NewServeMux()
	mux.Handle("/api/board", store)
	mux.HandleFunc("/api/board/archive", store.Download)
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
	return server.Serve(listener)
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
