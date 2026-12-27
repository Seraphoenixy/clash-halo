package tunservice

import (
	"crypto/rand"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// The elevated controller also has endpoints for configuration and upgrades.
// Keep its token in memory and expose only the host's connection operations.
type connectionBridge struct {
	endpoint, token, clientToken string
	server                       *http.Server
}

func openConnectionBridge(address, secret string) (*connectionBridge, error) {
	public, err := net.Listen("tcp", address)
	if err != nil {
		return nil, err
	}
	private, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		public.Close()
		return nil, err
	}
	b := &connectionBridge{endpoint: private.Addr().String(), token: rand.Text(), clientToken: secret}
	private.Close()
	b.server = &http.Server{Handler: b, ReadHeaderTimeout: 3 * time.Second, IdleTimeout: 10 * time.Second, WriteTimeout: 8 * time.Second}
	go b.server.Serve(public)
	return b, nil
}

func (b *connectionBridge) configure(raw []byte) ([]byte, error) {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	doc["experimental"], _ = json.Marshal(map[string]any{"clash_api": map[string]string{"external_controller": b.endpoint, "secret": b.token}})
	return json.Marshal(doc)
}

func (b *connectionBridge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if b.clientToken != "" && r.Header.Get("Authorization") != "Bearer "+b.clientToken {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	path := r.URL.Path
	valid := path == "/connections" && (r.Method == "GET" || r.Method == "DELETE")
	if r.Method == "DELETE" && strings.HasPrefix(path, "/connections/") {
		id := strings.TrimPrefix(path, "/connections/")
		valid = len(id) > 0 && len(id) <= 128 && !strings.ContainsAny(id, "./\\?#%")
	}
	if !valid {
		http.NotFound(w, r)
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, "http://"+b.endpoint+r.URL.EscapedPath(), nil)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	req.Header.Set("Authorization", "Bearer "+b.token)
	client := http.Client{Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		http.Error(w, "Mihomo 连接接口不可用", http.StatusBadGateway)
		return
	}
	defer res.Body.Close()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(res.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(res.Body, 16<<20))
}
