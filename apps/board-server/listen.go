package boardserver

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/tomo-x7/mindplane/apps/board-server/internal/ownerauth"
)

type listenOptions struct {
	mode      string
	ip        string
	port      int
	public    string
	cert      string
	key       string
	behindTLS bool
}

type listenerPolicy struct {
	address   string
	origins   map[string]string
	secure    bool
	behindTLS bool
	local     bool
}

func (options listenOptions) policy() (listenerPolicy, error) {
	var policy listenerPolicy
	ip := net.ParseIP(options.ip)
	if ip == nil {
		return policy, errors.New("listen must be an IP address")
	}
	policy.address = net.JoinHostPort(ip.String(), strconv.Itoa(options.port))
	policy.behindTLS = options.behindTLS
	policy.local = options.mode == ownerauth.Local
	tls := options.cert != "" && options.key != ""
	if (options.cert != "") != (options.key != "") {
		return policy, errors.New("both TLS certificate and private key are required")
	}
	if policy.local && (!ip.IsLoopback() || options.public != "" || tls || options.behindTLS) {
		return policy, errors.New("local authentication must use direct loopback HTTP")
	}
	if options.behindTLS && (!ip.IsLoopback() || tls) {
		return policy, errors.New("TLS proxy mode requires a loopback listener without local TLS certificates")
	}
	if options.public == "" {
		if !ip.IsLoopback() || tls || options.behindTLS || options.mode == ownerauth.Access {
			return policy, errors.New("an explicit HTTPS public origin is required")
		}
		localhost := net.JoinHostPort("localhost", strconv.Itoa(options.port))
		policy.origins = map[string]string{policy.address: "http://" + policy.address, localhost: "http://" + localhost}
		return policy, nil
	}
	public, err := url.Parse(options.public)
	if err != nil || public.Scheme != "https" || public.Hostname() == "" || public.User != nil ||
		public.Fragment != "" || public.RawQuery != "" || public.ForceQuery || (public.Path != "/" && public.Path != "") ||
		(!tls && !options.behindTLS) {
		return policy, errors.New("public origin must be an HTTPS origin served by TLS or a trusted loopback TLS proxy")
	}
	// Browser Origin headers omit the standard port even when entered in a URL.
	if public.Port() == "443" {
		public.Host = public.Hostname()
		if net.ParseIP(public.Host) != nil && net.ParseIP(public.Host).To4() == nil {
			public.Host = "[" + public.Host + "]"
		}
	}
	policy.secure = true
	public.Host = strings.ToLower(public.Host)
	policy.origins = map[string]string{public.Host: fmt.Sprintf("https://%s", public.Host)}
	return policy, nil
}

func localOnly(origins map[string]string, next http.Handler) http.Handler {
	return originGuard(listenerPolicy{origins: origins, local: true}, next)
}

func originGuard(policy listenerPolicy, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		origin, allowed := policy.origins[r.Host]
		forwarded := r.Header.Get("Forwarded") != "" || r.Header.Get("X-Forwarded-Host") != "" ||
			r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("X-Forwarded-Proto") != ""
		if policy.behindTLS {
			source, _, _ := net.SplitHostPort(r.RemoteAddr)
			if ip := net.ParseIP(source); ip == nil || !ip.IsLoopback() {
				http.Error(w, "trusted TLS proxy required", http.StatusForbidden)
				return
			}
		}
		methodSafe := r.Method == http.MethodGet || r.Method == http.MethodHead
		fetchSite := r.Header.Get("Sec-Fetch-Site")
		navigation := !policy.local && methodSafe && r.Header.Get("Sec-Fetch-Mode") == "navigate" &&
			(r.URL.Path == "/" || r.URL.Path == "/index.html")
		if !allowed || (forwarded && !policy.behindTLS) ||
			((fetchSite == "cross-site" || fetchSite == "same-site") && !navigation) {
			http.Error(w, "host or origin not allowed", http.StatusForbidden)
			return
		}
		requestOrigin := r.Header.Get("Origin")
		if (requestOrigin != "" || !methodSafe) && requestOrigin != origin {
			http.Error(w, "invalid origin", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}
