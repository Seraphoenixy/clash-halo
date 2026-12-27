package app

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"clash-halo/mihomo"
	"clash-halo/native/windows/internal/state"
	"clash-halo/native/windows/internal/tunconfig"
)

// The probe's own config must not carry the active core's listener or
// controller: in proxy mode that would route the test through the proxy.
func TestPrepareProbeDocumentDropsActiveCore(t *testing.T) {
	document := `{
	  "log": {"level": "info"},
	  "inbounds": [
	    {"type": "mixed", "tag": "mixed-in", "listen": "127.0.0.1", "listen_port": 7890},
	    {"type": "http", "tag": "old", "listen": "127.0.0.1", "listen_port": 7891}
	  ],
	  "outbounds": [{"type": "direct", "tag": "proxy"}],
	  "experimental": {"clash_api": {"external_controller": "127.0.0.1:9090"}},
	  "services": [{"type": "example"}]
	}`
	body, err := prepareProbeDocument(document, 45871, "user", "pass", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatal(err)
	}
	inbounds, _ := doc["inbounds"].([]any)
	if len(inbounds) != 1 {
		t.Fatalf("inbounds = %v, want exactly the probe listener", inbounds)
	}
	in := inbounds[0].(map[string]any)
	if in["listen_port"] != float64(45871) {
		t.Fatalf("probe port = %v", in["listen_port"])
	}
	if _, ok := doc["experimental"]; ok {
		t.Fatal("the active core's controller survived into the probe config")
	}
	if _, ok := doc["services"]; ok {
		t.Fatal("active-core services survived into the probe config")
	}
	if strings.Contains(string(body), "7890") || strings.Contains(string(body), "9090") {
		t.Fatalf("probe config references the active core: %s", body)
	}
}

func TestProbeOnlyEmitsMihomoBindingOptions(t *testing.T) {
	e := &probeEgress{Name: "WLAN", IPv4: net.IPv4(192, 0, 2, 1), DNSListen: "127.0.0.1:5353"}
	raw, err := prepareProbeDocument(`{"outbounds":[{"type":"direct","tag":"direct"}]}`, 45872, "u", "p", e, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"inet4_bind_address", "auto_detect_interface", "default_domain_resolver"} {
		if strings.Contains(string(raw), key) {
			t.Errorf("redundant probe field: %s", key)
		}
	}
}

func TestPrepareProbeDocumentBindsEgress(t *testing.T) {
	document := `{
	  "inbounds": [{"type": "mixed", "tag": "mixed-in", "listen_port": 7890}],
	  "outbounds": [
	    {"type": "direct", "tag": "direct"},
	    {"type": "block", "tag": "block"}
	  ]
	}`
	egress := &probeEgress{Name: "WLAN", IPv4: net.IPv4(192, 168, 1, 20), DNSListen: "127.0.0.1:5353"}
	body, err := prepareProbeDocument(document, 45872, "u", "p", egress, "")
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatal(err)
	}
	outbounds := doc["outbounds"].([]any)
	direct := outbounds[0].(map[string]any)
	if direct["bind_interface"] != "WLAN" {
		t.Fatal("测速未绑定物理网卡")
	}
	block := outbounds[1].(map[string]any)
	if _, ok := block["bind_interface"]; ok {
		t.Fatal("block outbound must not gain dial fields")
	}
	compiled, err := mihomo.Compile(body, 0)
	if err != nil {
		t.Fatal(err)
	}
	var actual struct {
		Interface string `json:"interface-name"`
		DNS       struct {
			Nameservers []string `json:"nameserver"`
		} `json:"dns"`
	}
	if err := json.Unmarshal(compiled, &actual); err != nil {
		t.Fatal(err)
	}
	if actual.Interface != egress.Name || len(actual.DNS.Nameservers) != 1 || actual.DNS.Nameservers[0] != egress.DNSListen {
		t.Fatalf("unexpected Mihomo egress: %+v", actual)
	}
	dns := doc["dns"].(map[string]any)
	servers := dns["servers"].([]any)
	first := servers[0].(map[string]any)
	if first["tag"] != "probe-local" || first["server"] != "127.0.0.1" || first["server_port"] != float64(5353) {
		t.Fatalf("dns server = %v", first)
	}
}

// A bare endpoint is not a proxy. Before this guard the host would dial it as
// one, which is exactly how a test could end up inside the active proxy.
func TestBareEndpointProbeIsRejected(t *testing.T) {
	a := newTestApp(t)
	p := speedParams{
		Metric:    metricProxyLatency,
		Endpoints: []string{"127.0.0.1:7890"},
		NodeIDs:   []string{"n1"},
	}
	results := a.runProbes(p, make(chan struct{}))
	if len(results) != 1 || results[0].ErrorCode != "probe_failed" {
		t.Fatalf("results = %+v", results)
	}
	if !strings.Contains(results[0].ErrorMsg, "当前代理入口") &&
		!strings.Contains(results[0].ErrorMsg, "物理网卡") {
		t.Fatalf("message = %q", results[0].ErrorMsg)
	}
}

func TestDoHRelayForwardsFromBoundSocket(t *testing.T) {
	egress := &probeEgress{IPv4: net.IPv4(127, 0, 0, 1)}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		host, _, _ := net.SplitHostPort(req.RemoteAddr)
		if host != egress.IPv4.String() || req.Method != http.MethodPost || req.Header.Get("Content-Type") != "application/dns-message" {
			t.Errorf("unexpected DNS request from %s", req.RemoteAddr)
		}
		_, _ = w.Write([]byte("reply:"))
		_, _ = io.Copy(w, req.Body)
	}))
	defer upstream.Close()
	relay, err := startDoHRelay(egress, upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer relay.Close()

	conn, err := net.DialUDP("udp4", nil, mustUDPAddr(t, relay.Addr()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := conn.Write([]byte("query")); err != nil {
		t.Fatal(err)
	}
	response := make([]byte, 512)
	n, err := conn.Read(response)
	if err != nil {
		t.Fatal(err)
	}
	if string(response[:n]) != "reply:query" {
		t.Fatalf("response = %q", response[:n])
	}
}

func TestDiscoverProbeEgressFindsAPhysicalPath(t *testing.T) {
	e, err := discoverProbeEgress("")
	if err != nil {
		t.Skipf("no physical adapter on this machine: %v", err)
	}
	if e.Name == "" || e.IPv4 == nil {
		t.Fatalf("incomplete egress: %+v", e)
	}
	if e.IPv4.IsLoopback() || e.IPv4.IsLinkLocalUnicast() {
		t.Fatalf("unexpected address: %v", e.IPv4)
	}
	t.Logf("egress: %s %s", e.Name, e.IPv4)
}

func TestPhysicalResolverRequiresRelay(t *testing.T) {
	e := &probeEgress{IPv4: net.IPv4(127, 0, 0, 1)}
	missingNIC := &probeEgress{DNSListen: "127.0.0.1:5353"}
	if _, err := prepareProbeDocument(`{"outbounds":[{"type":"direct","tag":"direct"}]}`, 45872, "u", "p", missingNIC, ""); err == nil {
		t.Fatal("probe without an interface must not use the default route")
	}
	if _, err := e.resolve(context.Background(), "test.invalid"); err == nil {
		t.Fatal("missing relay must not trigger a system DNS lookup")
	}
	ip, err := e.resolve(context.Background(), "192.0.2.1")
	if err != nil || ip.String() != "192.0.2.1" {
		t.Fatalf("literal IP: %v, %v", ip, err)
	}
}

func mustUDPAddr(t *testing.T, raw string) *net.UDPAddr {
	t.Helper()
	addr, err := net.ResolveUDPAddr("udp4", raw)
	if err != nil {
		t.Fatal(err)
	}
	return addr
}

// Require the same live Windows adapter before and after each network probe.
func requireLiveTun(t *testing.T) string {
	t.Helper()
	adapter := strings.TrimSpace(os.Getenv("HALO_PROBE_EGRESS_EXCLUDE"))
	if adapter == "" {
		t.Skip("set HALO_PROBE_EGRESS_EXCLUDE to the live TUN adapter name")
	}
	verify := func(index int) int {
		t.Helper()
		iface, err := net.InterfaceByName(adapter)
		if err != nil || iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 ||
			(index != 0 && iface.Index != index) {
			t.Fatalf("TUN adapter %q unavailable or changed: %v", adapter, err)
		}
		addrs, err := iface.Addrs()
		if err != nil {
			t.Fatal(err)
		}
		want := tunconfig.DefaultOptions().Address
		for _, a := range addrs {
			if a.String() == want {
				return iface.Index
			}
		}
		t.Fatalf("TUN adapter %q has no address %s", adapter, want)
		return 0
	}
	index := verify(0)
	t.Cleanup(func() { verify(index) })
	return adapter
}

// TestDNSRelayPublicUnderTun checks the relay against the physical resolver,
// not only the loopback upstream used by the unit test.
func TestDNSRelayPublicUnderTun(t *testing.T) {
	if os.Getenv("HALO_PROBE_EGRESS_NET") != "1" {
		t.Skip("set HALO_PROBE_EGRESS_NET=1 to run the networked DNS test")
	}
	adapter := requireLiveTun(t)
	egress, err := discoverProbeEgress(adapter)
	if err != nil {
		t.Skipf("no physical egress: %v", err)
	}
	relay, err := startDoHRelay(egress, probeDoHURL)
	if err != nil {
		t.Fatalf("dns relay: %v", err)
	}
	defer relay.Close()
	resolver := &net.Resolver{
		PreferGo: true,
		Dial: func(context.Context, string, string) (net.Conn, error) {
			return net.Dial("udp4", relay.Addr())
		},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	ips, err := resolver.LookupHost(ctx, "www.baidu.com")
	if err != nil {
		t.Fatalf("relay lookup via %s failed: %v", probeDoHURL, err)
	}
	t.Logf("relay via %s -> %v", probeDoHURL, ips)
}

// TestProbeConfigThroughPhysicalEgress exercises the actual binding support in
// the pinned core. It needs the network, so it is opt-in.
func TestProbeConfigThroughPhysicalEgress(t *testing.T) {
	if os.Getenv("HALO_PROBE_EGRESS_NET") != "1" {
		t.Skip("set HALO_PROBE_EGRESS_NET=1 to run the networked egress test")
	}
	core := testCorePath(t)
	a := &App{Paths: DefaultPaths(t.TempDir(), core)}
	// A live TUN adapter is not necessarily reported as IF_TYPE_TUNNEL on
	// Windows, so the caller must name it. The real probe path gets the name
	// from the snapshot or the runtime config; this opt-in test takes it from
	// the environment so a TUN-active run cannot silently select the tunnel.
	exclude := strings.TrimSpace(os.Getenv("HALO_PROBE_EGRESS_EXCLUDE"))
	egress, err := discoverProbeEgress(exclude)
	if err != nil {
		t.Skipf("no physical egress: %v", err)
	}
	relay, err := startDoHRelay(egress, probeDoHURL)
	if err != nil {
		t.Fatalf("dns relay: %v", err)
	}
	defer relay.Close()
	egress.DNSListen = relay.Addr()
	t.Logf("egress %s (%s) dns=%s relay=%s", egress.Name, egress.IPv4, probeDoHURL, relay.Addr())

	target := strings.TrimSpace(os.Getenv("HALO_PROBE_URL"))
	if target == "" {
		target = "https://www.gstatic.com/generate_204"
	}
	config := `{"outbounds":[{"type":"direct","tag":"direct"}]}`
	result := a.probeConfig(config, target, 12*time.Second, probeBodyLimit, metricProxyLatency, make(chan struct{}), egress)
	if !result.Ok {
		t.Fatalf("probe through %s (%s) failed: %+v", egress.Name, egress.IPv4, result)
	}
	t.Logf("egress %s (%s): %d ms", egress.Name, egress.IPv4, result.LatencyMs)
}

// This is the full runProbes path with TUN marked active: discovery, DNS relay,
// physical binding and the disposable core. The live TUN adapter name comes
// from the environment so the test can run while a real tunnel is up.
func TestTunBypassRunsProbeWithRealTun(t *testing.T) {
	if os.Getenv("HALO_PROBE_EGRESS_NET") != "1" {
		t.Skip("set HALO_PROBE_EGRESS_NET=1 to run the networked TUN test")
	}
	adapter := requireLiveTun(t)
	a := newTestApp(t)
	_, _ = a.Store.Update(func(s *state.Snapshot) {
		s.TunState = state.TunEnabled
		s.TunAdapter = adapter
	})
	target := strings.TrimSpace(os.Getenv("HALO_PROBE_URL"))
	if target == "" {
		target = "https://www.gstatic.com/generate_204"
	}
	p := speedParams{
		Metric:    metricProxyLatency,
		URL:       target,
		Endpoints: []string{"probe"},
		NodeIDs:   []string{"n1"},
		Configs:   []string{`{"outbounds":[{"type":"direct","tag":"direct"}]}`},
	}
	results := a.runProbes(p, make(chan struct{}))
	if len(results) != 1 || !results[0].Ok {
		t.Fatalf("TUN bypass probe failed: %+v", results)
	}
	t.Logf("TUN bypass probe through %s: %d ms", adapter, results[0].LatencyMs)
}

// The raw TCP probe has no disposable core; it resolves through the same DoH
// relay and binds the same physical source.
func TestTunBypassRawTCPWithRealTun(t *testing.T) {
	if os.Getenv("HALO_PROBE_EGRESS_NET") != "1" {
		t.Skip("set HALO_PROBE_EGRESS_NET=1 to run the networked TUN test")
	}
	adapter := requireLiveTun(t)
	a := newTestApp(t)
	_, _ = a.Store.Update(func(s *state.Snapshot) {
		s.TunState = state.TunEnabled
		s.TunAdapter = adapter
	})
	p := speedParams{
		Metric:    metricTCP,
		Endpoints: []string{"www.baidu.com:443"},
		NodeIDs:   []string{"n1"},
	}
	results := a.runProbes(p, make(chan struct{}))
	if len(results) != 1 || !results[0].Ok {
		t.Fatalf("TUN bypass raw TCP failed: %+v", results)
	}
	t.Logf("TUN bypass raw TCP through %s: %d ms", adapter, results[0].LatencyMs)
}

// The download path uses the same physical source and DoH relay as latency.
func TestTunBypassDownloadWithRealTun(t *testing.T) {
	if os.Getenv("HALO_PROBE_EGRESS_NET") != "1" {
		t.Skip("set HALO_PROBE_EGRESS_NET=1 to run the networked TUN test")
	}
	adapter := requireLiveTun(t)
	a := newTestApp(t)
	_, _ = a.Store.Update(func(s *state.Snapshot) {
		s.TunState = state.TunEnabled
		s.TunAdapter = adapter
	})
	p := speedParams{
		Metric:    metricDownload,
		URL:       defaultSpeedURL,
		Endpoints: []string{"probe"},
		NodeIDs:   []string{"n1"},
		Configs:   []string{`{"outbounds":[{"type":"direct","tag":"direct"}]}`},
	}
	results := a.runProbes(p, make(chan struct{}))
	if len(results) != 1 || !results[0].Ok || results[0].DownloadBps <= 0 {
		t.Fatalf("TUN bypass download failed: %+v", results)
	}
	t.Logf("TUN bypass download through %s: %d B/s", adapter, results[0].DownloadBps)
}

// A configured probe must not dial the active proxy. This is behavioral, not
// just a config-shape check: the active listener sees no connection.
func TestProbeConfigDoesNotDialActiveProxy(t *testing.T) {
	active, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer active.Close()
	var hits int32
	go func() {
		for {
			conn, err := active.Accept()
			if err != nil {
				return
			}
			atomic.AddInt32(&hits, 1)
			_ = conn.Close()
		}
	}()

	a := newTestApp(t)
	_, _ = a.Store.Update(func(s *state.Snapshot) {
		s.SystemProxy.Enabled = true
		s.SystemProxy.Endpoint = active.Addr().String()
	})

	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer target.Close()

	config := `{"outbounds":[{"type":"direct","tag":"proxy"}]}`
	result := a.probeConfig(config, target.URL, 5*time.Second, probeBodyLimit, metricProxyLatency, make(chan struct{}), nil)
	if !result.Ok {
		t.Fatalf("probe through its own config failed: %+v", result)
	}
	time.Sleep(100 * time.Millisecond)
	if got := atomic.LoadInt32(&hits); got != 0 {
		t.Fatalf("the probe dialed the active proxy %d times", got)
	}
}

func TestTunActiveWithBypassRejectsBareEndpoint(t *testing.T) {
	a := newTestApp(t)
	_, _ = a.Store.Update(func(s *state.Snapshot) {
		s.TunState = state.TunEnabled
	})
	p := speedParams{
		Metric:    metricProxyLatency,
		Endpoints: []string{"127.0.0.1:12345"},
		NodeIDs:   []string{"n1"},
	}
	results := a.runProbes(p, make(chan struct{}))
	if len(results) != 1 || results[0].ErrorCode != "probe_failed" {
		t.Fatalf("results = %+v", results)
	}
	if !strings.Contains(results[0].ErrorMsg, "当前代理入口") &&
		!strings.Contains(results[0].ErrorMsg, "物理网卡") {
		t.Fatalf("message = %q", results[0].ErrorMsg)
	}
}

func TestPrepareProbeDocumentRejectsActiveProxyOutbound(t *testing.T) {
	document := `{"outbounds":[{"type":"http","tag":"proxy","server":"127.0.0.1","server_port":7890}]}`
	if _, err := prepareProbeDocument(document, 45873, "u", "p", nil, "127.0.0.1:7890"); err == nil {
		t.Fatal("a probe whose node is the active proxy must be rejected")
	}
	if _, err := prepareProbeDocument(document, 45874, "u", "p", nil, "127.0.0.1:7891"); err != nil {
		t.Fatalf("a different port is not the active proxy: %v", err)
	}
}
