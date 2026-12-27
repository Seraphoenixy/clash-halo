package tunservice

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestConnectionBridgeRestrictsPrivilegedController(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer private" {
			t.Error("missing internal token")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer backend.Close()
	b := &connectionBridge{endpoint: strings.TrimPrefix(backend.URL, "http://"), token: "private", clientToken: "public"}
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{"GET", "/connections", 204}, {"DELETE", "/connections/id", 204}, {"DELETE", "/connections", 204},
		{"PUT", "/configs", 404}, {"POST", "/upgrade", 404}, {"GET", "/configs", 404}, {"DELETE", "/connections/%2e%2e%2fconfigs", 404},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		w := httptest.NewRecorder()
		b.ServeHTTP(w, req)
		if w.Code != 401 {
			t.Fatalf("unauthenticated %s: %d", tc.path, w.Code)
		}
		req.Header.Set("Authorization", "Bearer public")
		w = httptest.NewRecorder()
		b.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Fatalf("%s %s: %d", tc.method, tc.path, w.Code)
		}
	}
}
