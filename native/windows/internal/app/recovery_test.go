package app

import (
	"os"
	"testing"
	"time"

	"clash-halo/native/windows/internal/contract"
	"clash-halo/native/windows/internal/state"
	"clash-halo/native/windows/internal/sysproxy"
)

func crashTestCore(t *testing.T) (*App, *testRegistry, state.Snapshot) {
	t.Helper()
	a, r, saved := upgradeFixture(t)
	r.current = sysproxy.State{Enable: true, Server: saved.SystemProxy.Endpoint}
	a.ResumeCore()
	before := a.Store.Snapshot()
	if before.CorePID <= 0 || before.CorePID != a.Supervisor.Pid() {
		t.Fatal("fixture core did not start")
	}
	child, err := os.FindProcess(before.CorePID)
	if err != nil {
		t.Fatal(err)
	}
	defer child.Release()
	if err := child.Kill(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		if a.Store.Snapshot().CoreState == state.CoreFailed {
			return a, r, before
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("exit did not reach the host")
	return nil, nil, state.Snapshot{}
}

func TestUnexpectedExitRestartsOwnedCore(t *testing.T) {
	a, r, before := crashTestCore(t)
	if a.LiveSnapshot().SystemProxy.Enabled {
		t.Fatal("proxy reported ready during backoff")
	}
	for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); {
		s := a.LiveSnapshot()
		if s.SystemProxy.Enabled && s.CorePID != before.CorePID {
			if s.ActiveNodeID != before.ActiveNodeID || s.ConfigHash != before.ConfigHash ||
				s.CoreRestarts != 1 || s.LastErrorMsg != "" || r.current.Server != before.SystemProxy.Endpoint {
				t.Fatalf("unexpected recovery state: %+v", s)
			}
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("core not recovered: %+v", a.Store.Snapshot())
}

func TestUnexpectedExitRespectsChangesDuringBackoff(t *testing.T) {
	for _, change := range []string{"stop", "tun", "quit", "switch", "disk", "external"} {
		t.Run(change, func(t *testing.T) {
			a, r, _ := crashTestCore(t)
			switch change {
			case "stop":
				if _, err := request(t, a, contract.ActionCoreStop, nil); err != nil || a.Store.Snapshot().CoreWanted {
					t.Fatalf("stop during backoff: %v", err)
				}
			case "tun":
				_, _ = a.Store.Update(func(s *state.Snapshot) { s.TunState = state.TunPending })
			case "quit":
				a.RequestQuit()
			case "switch":
				_, _ = a.Store.Update(func(s *state.Snapshot) { s.ConfigHash = "new" })
			case "disk":
				if err := os.WriteFile(a.activeConfigPath(), []byte(resumeConfig+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
			case "external":
				r.current = sysproxy.State{Enable: true, Server: "elsewhere:8080"}
			}
			time.Sleep(800 * time.Millisecond)
			if change == "external" {
				if !a.Supervisor.Running() || a.LiveSnapshot().SystemProxy.Enabled || r.current.Server != "elsewhere:8080" {
					t.Fatal("recovery must respect an external Windows proxy")
				}
			} else if a.Supervisor.Running() || a.Store.Snapshot().CoreRestarts != 0 {
				t.Fatalf("stale recovery after %s", change)
			}
		})
	}
}

func TestRecoveryStopsAtRetryLimit(t *testing.T) {
	a, _, _ := upgradeFixture(t)
	for i := 0; i < 6; i++ {
		if _, ok := a.Supervisor.NextBackoff(time.Now()); !ok {
			t.Fatal("retry budget ended early")
		}
	}
	_, _ = a.Store.Update(func(s *state.Snapshot) {
		s.CoreState = state.CoreRunning
		s.CorePID = 101
	})
	a.onCoreExit(101, "unexpected exit")
	s := a.Store.Snapshot()
	if s.CorePID != 0 || s.CoreState != state.CoreFailed || s.LastErrorMsg != a.Supervisor.LastExit() || s.LastErrorMsg == "" || a.Supervisor.Running() {
		t.Fatalf("exhausted retry budget: %+v", s)
	}
}
