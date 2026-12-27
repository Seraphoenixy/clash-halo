package app

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"

	"clash-halo/native/windows/internal/state"
)

// LiveSnapshot leaves the restore record intact while publishing only the
// proxy actually configured in Windows and served by the current core.
func (a *App) LiveSnapshot() state.Snapshot {
	s := a.Store.Snapshot()
	p := &s.SystemProxy
	owned := p.Enabled && p.Restorable && p.AppliedProxyEnable == 1 && p.AppliedValue == p.Endpoint
	p.Enabled = false
	p.Status = "unknown"
	if s.CoreState == state.CoreRunning && s.TunState != state.TunEnabled && s.TunState != state.TunPending &&
		(s.CorePID <= 0 || a.Supervisor.Pid() != s.CorePID) {
		s.CoreState, s.CorePID = state.CoreStopped, 0
	}
	cur, err := a.Proxy.Read()
	switch {
	case err != nil:
		return s
	case !cur.Enable:
		p.Status = "off"
	case !owned || cur.Server != p.Endpoint:
		p.Status = "external"
	default:
		p.Status = "unavailable"
		if s.CoreState != state.CoreRunning || s.TunState == state.TunEnabled || s.TunState == state.TunPending {
			return s
		}
		port := a.activeMixedPort(s.ConfigHash)
		if port > 0 && p.Endpoint == fmt.Sprintf("127.0.0.1:%d", port) && ownsMixedListener(s.CorePID, port) {
			p.Enabled = true
			p.Status = "ready"
		}
	}
	return s
}

func verifiedConfig(path, hash string) []byte {
	raw, err := os.ReadFile(path)
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(raw)) != hash {
		return nil
	}
	return raw
}

// The active configuration can exceed 1 MB. Parse it once per applied hash.
func (a *App) activeMixedPort(hash string) int {
	a.mixedMu.Lock()
	defer a.mixedMu.Unlock()
	if hash == "" {
		return 0
	}
	if hash != a.mixedHash {
		raw := verifiedConfig(a.activeConfigPath(), hash)
		if raw == nil {
			return 0
		}
		a.mixedPort = mixedInboundPort(string(raw))
		a.mixedHash = hash
	}
	return a.mixedPort
}

// mixedInboundPort returns the port a generated config listens on for mixed
// traffic, or 0 when the document has no such inbound.
//
// Preference order matches what the generator emits: a `mixed` inbound carries
// both HTTP and SOCKS, so it is what Windows' proxy setting should point at. The
// socks/http fallbacks exist because a hand-edited or imported config may only
// have one of them, and pointing the system proxy at a closed port is worse than
// pointing it at a working but narrower one.
func mixedInboundPort(document string) int {
	var doc struct {
		Inbounds []struct {
			Type       string `json:"type"`
			ListenPort int    `json:"listen_port"`
		} `json:"inbounds"`
	}
	if err := json.Unmarshal([]byte(document), &doc); err != nil {
		return 0
	}
	best := 0
	for _, inbound := range doc.Inbounds {
		if inbound.ListenPort <= 0 {
			continue
		}
		switch inbound.Type {
		case "mixed":
			return inbound.ListenPort
		case "socks", "http":
			if best == 0 {
				best = inbound.ListenPort
			}
		}
	}
	return best
}

// repointSystemProxy keeps the Windows proxy aimed at the port the config that
// was just applied actually listens on.
//
// Before this, changing the mixed port in the UI left the registry pointing at
// the previous port: the dashboard said "系统代理 已开启", Windows said the same,
// and every application got connection refused because nothing listened there.
//
// Only the applied value is rewritten here. `SetSystemProxy` must not be reused:
// it records the *current* registry value as the user's original, so calling it
// while the proxy is already on would overwrite the restore bookkeeping and
// leave the user's own proxy setting unrecoverable.
func (a *App) repointSystemProxy(document string) {
	a.proxyMu.Lock()
	defer a.proxyMu.Unlock()
	snapshot := a.Store.Snapshot()
	port := mixedInboundPort(document)
	if port <= 0 {
		return
	}
	endpoint := fmt.Sprintf("127.0.0.1:%d", port)
	if endpoint == snapshot.SystemProxy.Endpoint {
		return
	}
	if !snapshot.SystemProxy.Enabled {
		_, _ = a.Store.Update(func(s *state.Snapshot) { s.SystemProxy.Endpoint = endpoint })
		return
	}
	cur, readErr := a.Proxy.Read()
	if readErr != nil || !cur.Enable || cur.Server != snapshot.SystemProxy.AppliedValue {
		return
	}
	_, applied, err := a.Proxy.Apply(endpoint)
	if err != nil {
		a.Log.Writef("[host] 更新系统代理端点失败: %v", err)
		return
	}
	_, _ = a.Store.Update(func(s *state.Snapshot) {
		s.SystemProxy.Endpoint = endpoint
		s.SystemProxy.AppliedValue = applied.Server
		s.SystemProxy.AppliedProxyEnable = 1
	})
	a.Log.Writef("[host] 系统代理端点已跟随配置更新为 %s", endpoint)
}
