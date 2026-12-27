package tunservice

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

// fakeProbe is the egressChecker seam: the controller's decision logic is what
// these tests exercise, not the HTTP call.
type fakeProbe struct {
	calls   atomic.Int32
	failing atomic.Bool
}

func (f *fakeProbe) Check([]string) error {
	f.calls.Add(1)
	if f.failing.Load() {
		return errors.New("经 direct 出站访问失败")
	}
	return nil
}

// fakeProxyProbe splits the two halves so a test can model the incident this
// watchdog exists for: the direct outbound answers while the node's outbound
// does not carry a stream.
type fakeProxyProbe struct {
	directFailing atomic.Bool
	proxyFailing  atomic.Bool
	directCalls   atomic.Int32
	proxyCalls    atomic.Int32
}

func (f *fakeProxyProbe) Check([]string) error {
	f.directCalls.Add(1)
	if f.directFailing.Load() {
		return errors.New("经直连出站探测失败")
	}
	return nil
}

func (f *fakeProxyProbe) CheckProxy([]string) (bool, error) {
	f.proxyCalls.Add(1)
	if f.proxyFailing.Load() {
		return true, errors.New("经节点出站探测失败")
	}
	return true, nil
}

// startWithProbe starts a core and installs the fake probe in place of the
// real one, which needs a live Clash API.
func startWithProbe(t *testing.T, f *fixture, probe egressChecker) int {
	t.Helper()
	path := f.writeConfig(t, "runtime.json", fakeTunConfig)
	if e := f.ctl.Start(path, os.Getpid()); e != nil {
		t.Fatalf("Start: %v", e)
	}
	f.ctl.stopEgressWatchdog()
	f.ctl.healthMu.Lock()
	f.ctl.healthNewProbe = func(string, string, string) egressChecker { return probe }
	f.ctl.healthProbe = probe
	f.ctl.physicalProbe = func(string) bool { return true }
	f.ctl.healthTargets = []string{"http://223.5.5.5/"}
	f.ctl.proxyHealthTargets = []string{"https://www.gstatic.com/generate_204"}
	f.ctl.healthInitialWait = time.Millisecond
	f.ctl.healthPeriod = 10 * time.Millisecond
	f.ctl.healthFailures = 0
	f.ctl.healthRestartAt = time.Time{}
	f.ctl.healthMu.Unlock()
	return f.ctl.Status().PID
}

// waitForRestart waits until the core has a new PID.
func waitForRestart(t *testing.T, f *fixture, firstPID int) bool {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if st := f.ctl.Status(); st.State == "running" && st.PID != firstPID {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false
}

func TestEgressWatchdogRestartsWhenTheTunnelIsBroken(t *testing.T) {
	f := newFixture(t)
	probe := &fakeProbe{}
	probe.failing.Store(true)
	firstPID := startWithProbe(t, f, probe)
	// The fixture's fake core is a live process, so the physical dial succeeds
	// and the restart path is reached.
	f.ctl.startEgressWatchdog()

	if !waitForRestart(t, f, firstPID) {
		t.Fatalf("core was not restarted after repeated egress failures; status = %+v",
			f.ctl.Status())
	}
	if got := probe.calls.Load(); got < healthFailureThreshold {
		t.Fatalf("probe calls = %d, want at least %d", got, healthFailureThreshold)
	}
	if got := f.attemptNames(t); len(got) != 2 {
		t.Fatalf("attempts = %v, want two starts", got)
	}
}

// The 2026-11-29 incident: the direct outbound and DNS stayed healthy for the
// whole window while every Naive stream ended in a QUIC protocol error. A
// direct-only probe therefore reported success and never restarted the core.
func TestEgressWatchdogRestartsWhenOnlyTheProxyOutboundFails(t *testing.T) {
	f := newFixture(t)
	probe := &fakeProxyProbe{}
	probe.proxyFailing.Store(true)
	firstPID := startWithProbe(t, f, probe)
	f.ctl.startEgressWatchdog()

	if !waitForRestart(t, f, firstPID) {
		t.Fatalf("a dead proxy outbound did not restart the core; status = %+v",
			f.ctl.Status())
	}
	if got := probe.proxyCalls.Load(); got < healthFailureThreshold {
		t.Fatalf("proxy probe calls = %d, want at least %d", got, healthFailureThreshold)
	}
	// Only the decisive outbound is probed: probing both would double the worst
	// case to the whole period, and the direct verdict cannot change the
	// outcome while a proxy outbound exists.
	if got := probe.directCalls.Load(); got != 0 {
		t.Fatalf("direct probe calls = %d, want 0 while the proxy outbound decides", got)
	}
}

// A healthy proxy outbound must keep the tunnel up even when a direct target
// is unreachable: blocking one direct address is not a reason to restart.
func TestEgressWatchdogToleratesDirectFailureWhenProxyWorks(t *testing.T) {
	f := newFixture(t)
	probe := &fakeProxyProbe{}
	probe.directFailing.Store(true)
	firstPID := startWithProbe(t, f, probe)

	for i := 0; i < healthFailureThreshold+2; i++ {
		f.ctl.checkEgress(make(chan struct{}))
	}
	if st := f.ctl.Status(); st.State != "running" || st.PID != firstPID {
		t.Fatalf("a failing direct target restarted a working tunnel: %+v", st)
	}
}

// Direct mode has no proxy outbound, so the direct verdict is the only one
// there is. A checker that does not apply must not be read as "healthy".
func TestEgressWatchdogUsesDirectVerdictWithoutProxyOutbound(t *testing.T) {
	f := newFixture(t)
	probe := &fakeProbe{}
	probe.failing.Store(true)
	firstPID := startWithProbe(t, f, probe)
	f.ctl.startEgressWatchdog()

	if !waitForRestart(t, f, firstPID) {
		t.Fatalf("a direct-only document stopped being checked: %+v", f.ctl.Status())
	}
}

func TestEgressWatchdogIgnoresTransientFailures(t *testing.T) {
	f := newFixture(t)
	probe := &fakeProbe{}
	probe.failing.Store(true)
	firstPID := startWithProbe(t, f, probe)

	// Two failures are below the threshold; a healthy probe resets the count.
	f.ctl.checkEgress(make(chan struct{}))
	f.ctl.checkEgress(make(chan struct{}))
	probe.failing.Store(false)
	f.ctl.checkEgress(make(chan struct{}))
	probe.failing.Store(true)
	f.ctl.checkEgress(make(chan struct{}))

	if st := f.ctl.Status(); st.State != "running" || st.PID != firstPID {
		t.Fatalf("transient failures restarted the core: %+v", st)
	}
	if got := f.attemptNames(t); len(got) != 1 {
		t.Fatalf("attempts = %v, want one start", got)
	}
}

func TestEgressWatchdogLeavesTheTunnelAloneWithoutPhysicalNetwork(t *testing.T) {
	f := newFixture(t)
	probe := &fakeProbe{}
	probe.failing.Store(true)
	firstPID := startWithProbe(t, f, probe)
	// What a disconnected machine looks like to the watchdog.
	f.ctl.physicalProbe = func(string) bool { return false }

	for i := 0; i < healthFailureThreshold+2; i++ {
		f.ctl.checkEgress(make(chan struct{}))
	}
	if st := f.ctl.Status(); st.State != "running" || st.PID != firstPID {
		t.Fatalf("the tunnel was restarted while the network was down: %+v", st)
	}
	if got := f.attemptNames(t); len(got) != 1 {
		t.Fatalf("attempts = %v, want one start", got)
	}
}

func TestEgressWatchdogRespectsRestartCooldown(t *testing.T) {
	f := newFixture(t)
	probe := &fakeProbe{}
	probe.failing.Store(true)
	firstPID := startWithProbe(t, f, probe)
	f.ctl.healthRestartAt = time.Now()

	for i := 0; i < healthFailureThreshold+2; i++ {
		f.ctl.checkEgress(make(chan struct{}))
	}
	if st := f.ctl.Status(); st.PID != firstPID {
		t.Fatalf("cooldown did not suppress the restart: %+v", st)
	}
}

func TestEgressWatchdogStopsWithTheCore(t *testing.T) {
	f := newFixture(t)
	probe := &fakeProbe{}
	probe.failing.Store(true)
	startWithProbe(t, f, probe)
	f.ctl.startEgressWatchdog()
	if e := f.ctl.Stop(""); e != nil {
		t.Fatalf("Stop: %v", e)
	}
	before := probe.calls.Load()
	time.Sleep(120 * time.Millisecond)
	if after := probe.calls.Load(); after != before {
		t.Fatalf("watchdog kept probing after Stop: %d -> %d", before, after)
	}
}

// The real probe must treat a non-200 answer as a failure and a 200 as
// success, because that is the only signal the Clash API gives.
func TestCoreEgressProbeReadsTheDelayEndpoint(t *testing.T) {
	var mode atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/proxies/DIRECT/delay" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.URL.Query().Get("url") == "" {
			t.Errorf("missing target url")
		}
		if mode.Load() == 0 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"message":"timeout"}`))
			return
		}
		_, _ = w.Write([]byte(`{"delay":188}`))
	}))
	defer srv.Close()
	controller := srv.Listener.Addr().String()
	probe := newCoreEgressProbe(controller, "", 3*time.Second)

	if err := probe.Check([]string{"http://223.5.5.5/"}); err == nil {
		t.Fatal("a 503 from the delay endpoint must be reported as a failure")
	}
	mode.Store(1)
	if err := probe.Check([]string{"http://223.5.5.5/"}); err != nil {
		t.Fatalf("a 200 with a delay must be a success: %v", err)
	}
}

func TestClashControllerReadsEndpointAndSecret(t *testing.T) {
	body := `{"experimental":{"clash_api":{"external_controller":"127.0.0.1:9090","secret":"s3"}}}`
	endpoint, secret := clashController([]byte(body))
	if endpoint != "127.0.0.1:9090" || secret != "s3" {
		t.Fatalf("endpoint=%q secret=%q", endpoint, secret)
	}
}

// The proxy half of the probe needs the node's tag. A document that only has
// direct/block (direct mode) must yield an empty tag so the watchdog does not
// ask the core about an outbound it does not have.
func TestProxyOutboundTagSkipsBuiltInOutbounds(t *testing.T) {
	withNode := `{"outbounds":[{"type":"direct","tag":"direct"},` +
		`{"type":"block","tag":"block"},{"type":"naive","tag":"proxy"}]}`
	directMode := `{"route":{"final":"direct"},"outbounds":[{"type":"naive","tag":"proxy"}]}`
	if got := proxyOutboundTag([]byte(directMode)); got != "" {
		t.Fatalf("direct mode probed inactive node %q", got)
	}
	if got := proxyOutboundTag([]byte(withNode)); got != "proxy" {
		t.Fatalf("tag = %q, want proxy", got)
	}
	builtInsOnly := `{"outbounds":[{"type":"direct","tag":"direct"},` +
		`{"type":"block","tag":"block"}]}`
	if got := proxyOutboundTag([]byte(builtInsOnly)); got != "" {
		t.Fatalf("tag = %q, want empty", got)
	}
	if got := proxyOutboundTag([]byte("not json")); got != "" {
		t.Fatalf("tag = %q, want empty for invalid json", got)
	}
}
