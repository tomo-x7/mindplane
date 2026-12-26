package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

const defaultBoardPath = "data/board.mindplane"

func main() {
	port := flag.Int("port", 3000, "loopback HTTP port")
	ui := flag.String("ui", "web/dist", "directory containing the built Web UI")
	boardPath := flag.String("board", defaultBoardPath, "board state file")
	flag.Parse()

	if *port < 1 || *port > 65535 {
		log.Fatal("port must be between 1 and 65535")
	}
	index, err := os.Stat(filepath.Join(*ui, "index.html"))
	if err != nil || !index.Mode().IsRegular() {
		log.Fatalf("Web UI missing in %q; run npm --prefix web ci and npm --prefix web run build", *ui)
	}
	legacyPath := ""
	if *boardPath == defaultBoardPath {
		legacyPath = "data/board.json"
	}
	board, err := openBoard(*boardPath, legacyPath)
	if err != nil {
		log.Fatal(err)
	}

	address := fmt.Sprintf("127.0.0.1:%d", *port)
	localhost := fmt.Sprintf("localhost:%d", *port)
	origins := map[string]string{address: "http://" + address, localhost: "http://" + localhost}
	mux := http.NewServeMux()
	mux.Handle("/api/board", board)
	mux.HandleFunc("/api/board/archive", board.download)
	mux.Handle("/", http.FileServer(http.Dir(*ui)))

	listener, err := net.Listen("tcp4", address)
	if err != nil {
		log.Fatal(err)
	}
	server := &http.Server{
		Handler:           localOnly(origins, mux),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       time.Minute,
	}
	log.Printf("Mindplane: http://%s", address)
	log.Fatal(server.Serve(listener))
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
