package app

import (
	"net"
	"os"
	"path/filepath"
	"testing"

	"clash-halo/native/windows/internal/contract"
	"clash-halo/native/windows/internal/state"
	"clash-halo/native/windows/internal/sysproxy"
)

type testRegistry struct{ current sysproxy.State }

func (r *testRegistry) Read() (sysproxy.State, error) { return r.current, nil }
func (r *testRegistry) Apply(endpoint string) (sysproxy.State, sysproxy.State, error) {
	old := r.current
	r.current = sysproxy.State{Enable: true, Server: endpoint}
	return old, r.current, nil
}
func (r *testRegistry) RestoreIfUnchanged(from, to sysproxy.State) (bool, error) {
	if r.current != from {
		return false, nil
	}
	r.current = to
	return true, nil
}
func (r *testRegistry) DisableIfServer(string) (bool, error) { return false, nil }

func upgradeFixture(t *testing.T) (*App, *testRegistry, state.Snapshot) {
	t.Helper()
	a := newTestApp(t)
	proxy := &testRegistry{current: sysproxy.State{Server: "previous:8080"}}
	a.Proxy = proxy
	_, errObj := request(t, a, contract.ActionConfigApply, map[string]any{"config": resumeConfig, "startCore": false, "nodeId": "saved", "nodeName": "saved"})
	if errObj != nil {
		t.Fatal(errObj)
	}
	snap, err := a.Store.Update(func(sn *state.Snapshot) {
		sn.CoreWanted = true
		sn.SystemProxy = state.SystemProxy{Supported: true, Enabled: true, Restorable: true, Endpoint: "127.0.0.1:17896", AppliedValue: "127.0.0.1:17896", AppliedProxyEnable: 1, PreviousValue: proxy.current.Server}
	})
	if err != nil {
		t.Fatal(err)
	}
	return a, proxy, snap
}

func TestUpgradeResumesProxyAfterCoreListens(t *testing.T) {
	a, registry, snap := upgradeFixture(t)
	snap.CoreState = state.CoreRunning
	path := filepath.Join(a.Paths.Root, "upgrade-proxy.json")
	if err := SaveUpgradeProxy(path, snap, sysproxy.State{Enable: true, Server: snap.SystemProxy.Endpoint}); err != nil {
		t.Fatal(err)
	}
	a.prepareProxyResume()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("handoff was not consumed")
	}
	if a.Store.Snapshot().SystemProxy.Enabled {
		t.Fatal("proxy marked active before listener was ready")
	}
	a.ResumeCore()
	after := a.Store.Snapshot()
	if !registry.current.Enable || registry.current.Server != "127.0.0.1:17896" || !after.SystemProxy.Enabled || after.ActiveNodeID != "saved" {
		t.Fatalf("registry=%+v snapshot enabled=%v node=%q", registry.current, after.SystemProxy.Enabled, after.ActiveNodeID)
	}
	if _, e := a.SetSystemProxy(false); e != nil {
		t.Fatal(e)
	}
	if registry.current.Enable || registry.current.Server != "previous:8080" {
		t.Fatalf("restore lost previous setting: %+v", registry.current)
	}
}

func TestUpgradeCaptureRequiresActiveProxy(t *testing.T) {
	_, _, saved := upgradeFixture(t)
	saved.CoreState = state.CoreRunning
	for _, name := range []string{"stopped", "disabled", "not-wanted", "tun", "other-owner", "not-restorable"} {
		t.Run(name, func(t *testing.T) {
			snap := saved
			cur := sysproxy.State{Enable: true, Server: snap.SystemProxy.Endpoint}
			switch name {
			case "stopped":
				snap.CoreState = state.CoreStopped
			case "disabled":
				snap.SystemProxy.Enabled = false
			case "not-wanted":
				snap.CoreWanted = false
			case "tun":
				snap.TunState = state.TunEnabled
			case "other-owner":
				cur.Server = "elsewhere:9090"
			case "not-restorable":
				snap.SystemProxy.Restorable = false
			}
			path := filepath.Join(t.TempDir(), "upgrade-proxy.json")
			if err := SaveUpgradeProxy(path, snap, cur); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatal("unexpected upgrade handoff")
			}
		})
	}
}

func TestNoProxyTakeoverOnOrdinaryStartOrChangedSettings(t *testing.T) {
	for _, name := range []string{"ordinary", "changed-registry", "changed-config", "changed-node", "explicit-off", "missing-config"} {
		t.Run(name, func(t *testing.T) {
			a, r, snap := upgradeFixture(t)
			snap.CoreState = state.CoreRunning
			if name == "changed-config" {
				snap.ConfigHash = "other"
			}
			if name == "changed-node" {
				snap.ActiveNodeID = "other"
			}
			if name != "ordinary" {
				err := SaveUpgradeProxy(filepath.Join(a.Paths.Root, "upgrade-proxy.json"), snap, sysproxy.State{Enable: true, Server: snap.SystemProxy.Endpoint})
				if err != nil {
					t.Fatal(err)
				}
			}
			a.prepareProxyResume()
			if name == "changed-registry" {
				r.current = sysproxy.State{Enable: true, Server: "third-party:9999"}
			}
			if name == "explicit-off" {
				if _, err := a.SetSystemProxy(false); err != nil {
					t.Fatal(err)
				}
			}
			if name == "missing-config" {
				if err := os.Remove(a.activeConfigPath()); err != nil {
					t.Fatal(err)
				}
			}
			before := r.current
			a.ResumeCore()
			if r.current != before || a.Store.Snapshot().SystemProxy.Enabled {
				t.Fatalf("proxy changed: %+v", r.current)
			}
		})
	}
}

func TestMixedListenerMustBelongToNewCore(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	port := l.Addr().(*net.TCPAddr).Port
	if !ownsMixedListener(os.Getpid(), port) || ownsMixedListener(os.Getpid()+1, port) {
		t.Fatal("listener process ownership mismatch")
	}
}
