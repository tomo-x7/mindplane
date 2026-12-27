package peerboard

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"strings"
	"sync"

	"github.com/pion/stun/v4"
	"github.com/pion/webrtc/v4"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/disk"
)

type ICEOptions struct {
	STUN       []string `json:"stun"`
	TURN       []string `json:"turn"`
	Username   string   `json:"username"`
	Credential string   `json:"credential,omitempty"`
}

type ICESettings struct {
	mu      sync.Mutex
	path    string
	startup ICEOptions
	saved   ICEOptions
}

func OpenICESettings(path string, startup ICEOptions) (*ICESettings, []webrtc.ICEServer, error) {
	settings := &ICESettings{path: path, startup: startup, saved: startup}
	settings.saved.Credential = ""
	data, err := os.ReadFile(path)
	if err == nil {
		if json.Unmarshal(data, &settings.saved) != nil {
			return nil, nil, errors.New("invalid persisted WebRTC settings")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, nil, err
	}
	servers, err := settings.servers(settings.saved)
	return settings, servers, err
}

func (settings *ICESettings) servers(options ICEOptions) ([]webrtc.ICEServer, error) {
	if len(options.STUN)+len(options.TURN) > 8 {
		return nil, errors.New("configure no more than eight STUN and TURN URLs")
	}
	for _, address := range options.STUN {
		uri, err := stun.ParseURI(address)
		if err != nil || len(address) > 512 || (uri.Scheme != stun.SchemeTypeSTUN && uri.Scheme != stun.SchemeTypeSTUNS) {
			return nil, errors.New("invalid STUN URL")
		}
	}
	for _, address := range options.TURN {
		uri, err := stun.ParseURI(address)
		if err != nil || len(address) > 512 || (uri.Scheme != stun.SchemeTypeTURN && uri.Scheme != stun.SchemeTypeTURNS) {
			return nil, errors.New("invalid TURN URL")
		}
	}
	if len(options.Username) > 256 || len(options.Credential) > 512 {
		return nil, errors.New("TURN credentials exceed the size limit")
	}
	var servers []webrtc.ICEServer
	if len(options.STUN) > 0 {
		servers = append(servers, webrtc.ICEServer{URLs: options.STUN})
	}
	if len(options.TURN) > 0 {
		credential := options.Credential
		if credential == "" {
			credential = settings.startup.Credential
		}
		if options.Username == "" || credential == "" {
			return nil, errors.New("TURN requires a username and password")
		}
		servers = append(servers, webrtc.ICEServer{URLs: options.TURN, Username: options.Username, Credential: credential})
	}
	return servers, nil
}

func ParseICEServerList(value string) []string {
	return cleanURLs(strings.Split(value, ","))
}

func cleanURLs(addresses []string) []string {
	list := make([]string, 0, len(addresses))
	for _, address := range addresses {
		if address = strings.TrimSpace(address); address != "" {
			list = append(list, address)
		}
	}
	return list
}

func (settings *ICESettings) RegisterOwner(mux *http.ServeMux, hub *Hub) {
	mux.HandleFunc("GET /api/network/ice", func(w http.ResponseWriter, r *http.Request) {
		settings.mu.Lock()
		saved := settings.saved
		settings.mu.Unlock()
		writeJSON(w, struct {
			STUN          []string `json:"stun"`
			TURN          []string `json:"turn"`
			Username      string   `json:"username"`
			HasCredential bool     `json:"hasCredential"`
		}{saved.STUN, saved.TURN, saved.Username, len(saved.TURN) > 0 && (saved.Credential != "" || settings.startup.Credential != "")})
	})
	mux.HandleFunc("PUT /api/network/ice", func(w http.ResponseWriter, r *http.Request) {
		media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if media != "application/json" {
			http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
			return
		}
		var options ICEOptions
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
		decoder.DisallowUnknownFields()
		var extra json.RawMessage
		if decoder.Decode(&options) != nil || decoder.Decode(&extra) != io.EOF {
			http.Error(w, "invalid WebRTC settings", http.StatusBadRequest)
			return
		}
		options.STUN, options.TURN = cleanURLs(options.STUN), cleanURLs(options.TURN)
		options.Username = strings.TrimSpace(options.Username)
		settings.mu.Lock()
		defer settings.mu.Unlock()
		if len(options.TURN) == 0 {
			options.Username, options.Credential = "", ""
		} else if options.Credential == "" {
			options.Credential = settings.saved.Credential
		}
		servers, err := settings.servers(options)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		data, err := json.Marshal(options)
		if err != nil || disk.WriteAtomic(settings.path, data) != nil {
			http.Error(w, "could not save WebRTC settings", http.StatusInternalServerError)
			return
		}
		settings.saved = options
		hub.setICE(servers)
		w.WriteHeader(http.StatusNoContent)
	})
}
