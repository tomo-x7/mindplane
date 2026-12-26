package boardserver

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLocalOnly(t *testing.T) {
	const address = "127.0.0.1:3000"
	const origin = "http://" + address
	handler := localOnly(map[string]string{address: origin}, http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) },
	))
	tests := []struct {
		method string
		host   string
		origin string
		header string
		value  string
		want   int
	}{
		{http.MethodGet, address, "", "", "", http.StatusNoContent},
		{http.MethodPut, address, origin, "Sec-Fetch-Site", "same-origin", http.StatusNoContent},
		{http.MethodGet, "foreign.example:3000", "", "", "", http.StatusForbidden},
		{http.MethodPut, address, "", "", "", http.StatusForbidden},
		{http.MethodPut, address, "https://foreign.example", "", "", http.StatusForbidden},
		{http.MethodGet, address, "", "X-Forwarded-For", "192.0.2.1", http.StatusForbidden},
		{http.MethodGet, address, "", "Sec-Fetch-Site", "cross-site", http.StatusForbidden},
	}
	for _, tt := range tests {
		request := httptest.NewRequest(tt.method, "http://"+tt.host+"/api/board", nil)
		request.Header.Set("Origin", tt.origin)
		if tt.header != "" {
			request.Header.Set(tt.header, tt.value)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != tt.want {
			t.Errorf("%s %s origin %q %s=%q: got %d, want %d",
				tt.method, tt.host, tt.origin, tt.header, tt.value, response.Code, tt.want)
		}
	}
}
