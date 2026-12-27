package app

import (
	"errors"
	"testing"
	"time"

	"clash-halo/native/windows/internal/state"
	"clash-halo/native/windows/internal/sysproxy"
)

type unreadableProxy struct{ *testRegistry }

func (unreadableProxy) Read() (sysproxy.State, error) {
	return sysproxy.State{}, errors.New("registry unavailable")
}

func TestLiveProxyAfterReboot(t *testing.T) {
	a, r, saved := upgradeFixture(t)
	owned := sysproxy.State{Enable: true, Server: saved.SystemProxy.Endpoint}
	r.current = owned
	a.prepareProxyResume()
	check := func(when, status string) {
		t.Helper()
		want := status == "ready"
		if got := a.snapshot().SystemProxy; got.Enabled != want || got.Status != status {
			t.Errorf("%s: snapshot proxy=%v/%s, want %v/%s", when, got.Enabled, got.Status, want, status)
		}
		if got := a.hostStatus().(map[string]any)["systemProxy"]; got != want {
			t.Errorf("%s: host.status proxy=%v, want %v", when, got, want)
		}
	}
	check("before resume", "unavailable")
	a.ResumeCore()
	pid := a.Supervisor.Pid()
	deadline := time.Now().Add(5 * time.Second)
	for !ownsMixedListener(pid, 17896) {
		if time.Now().After(deadline) {
			t.Fatal("Mihomo did not bind the mixed listener")
		}
		time.Sleep(30 * time.Millisecond)
	}
	check("listener ready", "ready")
	r.current.Enable = false
	check("disabled in Windows", "off")
	r.current = sysproxy.State{Enable: true, Server: "elsewhere:9876"}
	check("replaced by another app", "external")
	a.repointSystemProxy(`{"inbounds":[{"type":"mixed","listen_port":12345}]}`)
	if r.current.Server != "elsewhere:9876" {
		t.Fatal("port change replaced an external Windows proxy")
	}
	a.Proxy = unreadableProxy{r}
	a.prepareProxyResume()
	check("read failed", "unknown")
	a.Proxy = r
	r.current = owned
	_, _ = a.Store.Update(func(s *state.Snapshot) { s.CorePID++ })
	check("wrong PID", "unavailable")
	_, _ = a.Store.Update(func(s *state.Snapshot) { s.CorePID = pid })
	check("recovered", "ready")
	if err := a.Supervisor.Stop(); err != nil {
		t.Fatal(err)
	}
	check("stale running snapshot", "unavailable")
	if a.Store.Snapshot().SystemProxy != saved.SystemProxy || r.current != owned {
		t.Fatal("reading status changed the restore record or Windows settings")
	}
	if _, e := a.SetSystemProxy(false); e != nil || r.current.Enable || r.current.Server != "previous:8080" {
		t.Fatalf("restore failed: %+v, %v", r.current, e)
	}
}
