package app

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"clash-halo/native/windows/internal/autolaunch"
	"clash-halo/native/windows/internal/contract"
	"clash-halo/native/windows/internal/state"
)

func startupCommand(exe, dir string) string {
	return `"` + exe + `" --dir "` + dir + `" --silent-start`
}

func TestAutoLaunchSetReadsBackRegistryState(t *testing.T) {
	a := newTestApp(t)
	a.Paths.HostExe = filepath.Join(t.TempDir(), "Programs", "Clash Halo", "halo-host.exe")
	_, _ = a.Store.Update(func(s *state.Snapshot) { s.AutoLaunch = false })

	var enabled bool
	var command string
	var captured autolaunch.Spec
	statusCalls := 0
	a.autoLaunchEnable = func(spec autolaunch.Spec) (string, error) {
		captured = spec
		enabled = true
		command = startupCommand(spec.Executable, spec.DataDir)
		return command, nil
	}
	a.autoLaunchDisable = func() error {
		enabled = false
		command = ""
		return nil
	}
	a.autoLaunchStatus = func() (bool, string) {
		statusCalls++
		return enabled, command
	}

	result, errObj := request(t, a, contract.ActionAutoLaunchSet, map[string]any{"enabled": true})
	if errObj != nil {
		t.Fatalf("enable failed: %v (%s)", errObj.Message, errObj.Detail)
	}
	if captured.Executable != a.Paths.HostExe || captured.DataDir != a.Paths.Root {
		t.Fatalf("spec = %+v, want exe=%q dir=%q", captured, a.Paths.HostExe, a.Paths.Root)
	}
	if len(captured.ExtraArgs) != 1 || captured.ExtraArgs[0] != "--silent-start" {
		t.Fatalf("extra args = %v, want [--silent-start]", captured.ExtraArgs)
	}
	if statusCalls == 0 {
		t.Fatal("the handler must re-read the registry instead of trusting the request")
	}
	if got, ok := result.(map[string]any)["enabled"]; !ok || got != true {
		t.Fatalf("enable result = %v", result)
	}
	if !a.Store.Snapshot().AutoLaunch {
		t.Fatal("snapshot must report auto-launch enabled after a successful write")
	}

	result, errObj = request(t, a, contract.ActionAutoLaunchSet, map[string]any{"enabled": false})
	if errObj != nil {
		t.Fatalf("disable failed: %v (%s)", errObj.Message, errObj.Detail)
	}
	if got, ok := result.(map[string]any)["enabled"]; !ok || got != false {
		t.Fatalf("disable result = %v", result)
	}
	if a.Store.Snapshot().AutoLaunch {
		t.Fatal("snapshot must report auto-launch disabled after a successful removal")
	}
}

func TestAutoLaunchSetReportsRegistryFailure(t *testing.T) {
	a := newTestApp(t)
	_, _ = a.Store.Update(func(s *state.Snapshot) { s.AutoLaunch = false })
	a.autoLaunchEnable = func(autolaunch.Spec) (string, error) {
		return "", errors.New("registry policy")
	}
	a.autoLaunchStatus = func() (bool, string) { return false, "" }

	_, errObj := request(t, a, contract.ActionAutoLaunchSet, map[string]any{"enabled": true})
	if errObj == nil {
		t.Fatal("a rejected registry write must fail")
	}
	if errObj.Code != contract.ErrInternal || !strings.Contains(errObj.Detail, "registry policy") {
		t.Fatalf("error = %+v", errObj)
	}
	if a.Store.Snapshot().AutoLaunch {
		t.Fatal("snapshot must stay off after a failed write")
	}
}

func TestSnapshotGetRefreshesAutoLaunch(t *testing.T) {
	a := newTestApp(t)
	a.Paths.HostExe = filepath.Join(t.TempDir(), "Programs", "Clash Halo", "halo-host.exe")
	_, _ = a.Store.Update(func(s *state.Snapshot) { s.AutoLaunch = false })

	enabled, command := false, ""
	a.autoLaunchStatus = func() (bool, string) { return enabled, command }

	read := func() state.Snapshot {
		t.Helper()
		result, errObj := request(t, a, contract.ActionSnapshotGet, nil)
		if errObj != nil {
			t.Fatalf("snapshot.get failed: %v", errObj)
		}
		return result.(state.Snapshot)
	}

	// Task Manager or another program registers the same host executable.
	enabled = true
	command = startupCommand(a.Paths.HostExe, a.Paths.Root)
	if snap := read(); !snap.AutoLaunch {
		t.Fatal("an enabled startup entry must be reported on the next snapshot read")
	}

	// An unchanged registry must not bump the state version on every poll.
	before := a.Store.StateVersion()
	_ = read()
	if after := a.Store.StateVersion(); after != before {
		t.Fatalf("state version changed from %d to %d with no auto-launch change", before, after)
	}

	// A stale entry pointing at another install is not enabled.
	command = `"C:\Old\Clash Halo\halo-host.exe" --dir C:\Old\data`
	if snap := read(); snap.AutoLaunch {
		t.Fatal("a stale startup entry pointing at another executable must not count")
	}

	// Removing the entry outside the app clears the snapshot too.
	enabled = false
	command = ""
	if snap := read(); snap.AutoLaunch {
		t.Fatal("a removed startup entry must clear the snapshot")
	}
}
