package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"clash-halo/native/windows/internal/contract"
	"clash-halo/native/windows/internal/sysproxy"
	"clash-halo/native/windows/internal/tunconfig"
	"clash-halo/native/windows/internal/tunservice"

	"golang.org/x/sys/windows"
)

// processExited reports whether a pid names a process that has terminated.
//
// OpenProcess succeeding is not enough: a terminated process whose object is
// still referenced can still be opened, so the exit code is the real answer.
func processExited(pid int) (bool, error) {
	const stillActive = 259
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return true, err
	}
	return code != stillActive, nil
}

// tunServiceBinary builds halo-tun-service.exe into the stage.
func tunServiceBinary(t *testing.T, stage string) string {
	t.Helper()
	out := filepath.Join(stage, "halo-tun-service.exe")
	cmd := exec.Command("go", "build", "-o", out, "./cmd/halo-tun-service")
	cmd.Dir = filepath.Join("..")
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build tun service: %v\n%s", err, b)
	}
	return out
}

// stageCore copies the core into the stage.
//
// The service installer copies the core from the app directory into its
// protected directory, exactly as an installed layout would. A hard link keeps
// the 82 MB binary from being duplicated when the volume allows it.
func stageCore(t *testing.T, core, stage string) string {
	t.Helper()
	dst := filepath.Join(stage, "mihomo.exe")
	if err := os.Link(core, dst); err == nil {
		return dst
	}
	src, err := os.Open(core)
	if err != nil {
		t.Fatalf("open core: %v", err)
	}
	defer src.Close()
	out, err := os.Create(dst)
	if err != nil {
		t.Fatalf("create staged core: %v", err)
	}
	defer out.Close()
	if _, err := io.Copy(out, src); err != nil {
		t.Fatalf("copy core: %v", err)
	}
	return dst
}

// callSlow is call() with an explicit deadline.
//
// Enabling TUN blocks until the user answers the UAC prompt, so the 30 second
// default would fail a perfectly healthy run.
func (p *pipeClient) callSlow(t *testing.T, action string, params any, timeout time.Duration) contract.Response {
	t.Helper()
	req := map[string]any{"v": contract.ProtocolVersion, "id": "tun-e2e", "action": action}
	if params != nil {
		req["params"] = params
	}
	line, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = p.conn.SetDeadline(time.Now().Add(timeout))
	if _, err := p.conn.Write(append(line, '\n')); err != nil {
		t.Fatalf("write: %v", err)
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		payload, err := p.reader.ReadString('\n')
		if err != nil {
			t.Fatalf("read response for %s: %v", action, err)
		}
		var probe map[string]json.RawMessage
		if err := json.Unmarshal([]byte(payload), &probe); err != nil {
			t.Fatalf("bad frame %q: %v", payload, err)
		}
		if _, isEvent := probe["event"]; isEvent {
			continue
		}
		var resp contract.Response
		if err := json.Unmarshal([]byte(payload), &resp); err != nil {
			t.Fatalf("bad response %q: %v", payload, err)
		}
		if resp.ID != "tun-e2e" {
			continue
		}
		return resp
	}
	t.Fatalf("no response for %s within %s", action, timeout)
	return contract.Response{}
}

func psOutput(t *testing.T, script string) string {
	t.Helper()
	cmd := exec.Command("pwsh", "-NoProfile", "-NonInteractive", "-Command", script)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("powershell: %v\n%s", err, out)
	}
	return strings.TrimSpace(string(out))
}

// adapterUp reports the adapter's status line, or "" when it does not exist.
func adapterUp(t *testing.T, name string) string {
	return psOutput(t, fmt.Sprintf(
		"$a = Get-NetAdapter -Name '%s' -ErrorAction SilentlyContinue | Select-Object -First 1; "+
			"if ($a) { \"$($a.Status)|$($a.InterfaceDescription)\" } else { '' }", name))
}

func adapterSource(t *testing.T, name string) string {
	t.Helper()
	iface, err := net.InterfaceByName(name)
	if err != nil {
		t.Fatal(err)
	}
	addrs, err := iface.Addrs()
	if err != nil {
		t.Fatal(err)
	}
	want := netip.MustParsePrefix(tunconfig.DefaultOptions().Address)
	for _, addr := range addrs {
		if p, err := netip.ParsePrefix(addr.String()); err == nil && p == want {
			t.Logf("adapter IPv4: %s", p)
			return p.Addr().String()
		}
	}
	t.Fatalf("adapter %s has %v, want %s", name, addrs, want)
	return ""
}

// adapterBytes returns received and sent byte counters for the adapter.
func adapterBytes(t *testing.T, name string) (int64, int64, bool) {
	out := psOutput(t, fmt.Sprintf(
		"$s = Get-NetAdapterStatistics -Name '%s' -ErrorAction SilentlyContinue; "+
			"if ($s) { \"$($s.ReceivedBytes),$($s.SentBytes)\" } else { '' }", name))
	if out == "" {
		return 0, 0, false
	}
	parts := strings.Split(out, ",")
	if len(parts) != 2 {
		return 0, 0, false
	}
	rx, err1 := strconv.ParseInt(strings.TrimSpace(parts[0]), 10, 64)
	tx, err2 := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64)
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return rx, tx, true
}

func waitForAdapterGone(t *testing.T, name string, timeout time.Duration) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if adapterUp(t, name) == "" {
			return true
		}
		time.Sleep(500 * time.Millisecond)
	}
	return false
}

// stagedTunClient is only used when no service registration exists.
func stagedTunClient(t *testing.T) (*pipeClient, string) {
	t.Helper()
	core := corePath(t)
	stage := t.TempDir()
	corePath := stageCore(t, core, stage)
	tunServiceBinary(t, stage)
	hostExe := hostBinary(t, stage)
	base := filepath.Join(stage, "data")
	if err := os.MkdirAll(base, 0o700); err != nil {
		t.Fatal(err)
	}

	port := freePort(t)
	cfg := fmt.Sprintf(`{
  "log": { "level": "warn" },
  "inbounds": [ { "type": "mixed", "tag": "mixed-in", "listen": "127.0.0.1", "listen_port": %d } ],
  "outbounds": [ { "type": "direct", "tag": "direct" } ],
  "route": { "final": "direct" }
}`, port)

	hostCmd := exec.Command(hostExe, "-no-tray", "-dir", base)
	hostCmd.Env = append(envWithout("HALO_MIHOMO"), "HALO_MIHOMO="+corePath)
	hostCmd.Stdout, hostCmd.Stderr = os.Stderr, os.Stderr
	if err := hostCmd.Start(); err != nil {
		t.Fatalf("start host: %v", err)
	}
	t.Cleanup(func() {
		if err := exec.Command(hostExe, "--shutdown", "--dir", base).Run(); err != nil {
			t.Errorf("shutdown staged host: %v", err)
		}
		if err := hostCmd.Wait(); err != nil {
			t.Errorf("wait for staged host: %v", err)
		}
	})
	client := dialHost(t, base)
	t.Cleanup(func() { client.conn.Close() })

	// TUN must be advertised now that the service binary sits beside the core.
	status := client.callSlow(t, contract.ActionHostStatus, nil, 20*time.Second)
	statusPayload, _ := status.Result.(map[string]any)
	if statusPayload["tunSupported"] != true {
		t.Fatalf("host does not offer TUN: %v", statusPayload)
	}

	if resp := client.callSlow(t, contract.ActionConfigApply,
		map[string]any{"config": cfg, "startCore": true}, 60*time.Second); !resp.Ok {
		t.Fatalf("config.apply failed: %+v", resp.Error)
	}

	return client, base
}

// installedTunClient uses the running host. The service has one machine-wide
// registration, so installing a temporary copy would replace the user's service.
func installedTunClient(t *testing.T, cfg tunservice.Config) *pipeClient {
	t.Helper()
	base := os.Getenv("HALO_TUN_E2E_DIR")
	if base == "" || !strings.EqualFold(filepath.Clean(base), filepath.Clean(cfg.DataDir)) {
		t.Fatal("已有 TUN 服务。请通过 HALO_TUN_E2E_DIR 指定运行中宿主的数据目录")
	}
	svc := tunservice.NewClient(cfg.PipeName, 2*time.Second)
	ping, err := svc.Ping(context.Background())
	if err != nil || ping.ServiceState != "stopped" || ping.CoreRuntime < tunservice.CoreRuntimeVersion {
		t.Fatalf("需要可用且空闲的 TUN 服务，当前状态 %q，运行时版本 %d，错误 %v", ping.ServiceState, ping.CoreRuntime, err)
	}
	client := dialHost(t, base)
	t.Cleanup(func() { client.conn.Close() })
	before := client.snapshot(t)
	if before["tunState"] != "disabled" || before["coreState"] != "running" ||
		before["coreWanted"] != true || before["speedTestRunning"] == true {
		t.Fatal("测试需要已启动的普通内核、关闭的 TUN 且无测速任务")
	}
	proxy := before["systemProxy"].(map[string]any)
	if proxy["status"] != "off" && (proxy["status"] != "ready" || proxy["previousEnable"] != float64(0)) {
		t.Fatal("系统代理状态不适合自动还原")
	}
	t.Cleanup(func() {
		after := client.snapshot(t)
		if after["tunState"] != "disabled" || after["coreState"] != "running" ||
			after["configHash"] != before["configHash"] || after["activeNodeId"] != before["activeNodeId"] {
			t.Fatal("普通内核、节点或配置已变化，跳过系统代理写入")
		}
		if proxy["status"] == "off" {
			if after["systemProxy"].(map[string]any)["status"] != "off" {
				t.Error("测试前关闭的系统代理状态已改变")
			}
			return
		}
		if after["systemProxy"].(map[string]any)["status"] != "ready" {
			win, err := sysproxy.New().Read()
			if err != nil || win.Enable || win.Server != proxy["previousValue"] {
				t.Fatalf("系统代理设置已变化，无法还原: %v", err)
			}
			resp := client.call(t, contract.ActionSystemProxy, map[string]any{"enabled": true, "endpoint": proxy["endpoint"]})
			if !resp.Ok {
				t.Fatalf("还原系统代理失败: %+v", resp.Error)
			}
		}
		for deadline := time.Now().Add(6 * time.Second); time.Now().Before(deadline); {
			p := client.snapshot(t)["systemProxy"].(map[string]any)
			if p["status"] == "ready" && p["endpoint"] == proxy["endpoint"] {
				t.Log("original system proxy restored")
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("原系统代理未就绪")
	})
	return client
}

// Run the opt-in probes while the same elevated process owns the adapter.
func runTunProbes(t *testing.T, client *pipeClient, adapter string, pid float64) {
	t.Helper()
	names := []string{"TestDNSRelayPublicUnderTun", "TestProbeConfigThroughPhysicalEgress", "TestTunBypassRunsProbeWithRealTun",
		"TestTunBypassRawTCPWithRealTun", "TestTunBypassDownloadWithRealTun"}
	cmd := exec.Command("go", "test", "-count=1", "-v", "-timeout=2m", "-run", "^("+strings.Join(names, "|")+")$", "./internal/app")
	cmd.Dir = ".."
	cmd.Env = append(envWithout("HALO_PROBE_EGRESS_EXCLUDE"), "HALO_PROBE_EGRESS_EXCLUDE="+adapter)
	out, err := cmd.CombinedOutput()
	t.Logf("TUN probes:\n%s", out)
	if err != nil {
		t.Fatalf("TUN probes: %v", err)
	}
	for _, name := range names {
		if !strings.Contains(string(out), "--- PASS: "+name+" (") {
			t.Fatalf("probe did not run to completion: %s", name)
		}
	}
	s := client.snapshot(t)
	if s["tunState"] != "enabled" || s["tunElevated"] != true || s["tunAdapter"] != adapter || s["tunPid"] != pid {
		t.Fatal("TUN session changed during the probes")
	}
}

func TestTunEndToEnd(t *testing.T) {
	if os.Getenv("HALO_TUN_E2E") != "1" {
		t.Skip("set HALO_TUN_E2E=1 to run the elevated TUN verification")
	}
	const adapter = "clash-halo-e2e"
	if _, err := net.InterfaceByName(adapter); err == nil {
		t.Fatal("test adapter already exists")
	}
	var client *pipeClient
	q := tunservice.Query()
	if q.Installed {
		client = installedTunClient(t, q.Config)
		t.Log("using registered TUN service and current configuration")
	} else {
		if q.Problem != "" || os.Getenv("HALO_TUN_E2E_DIR") != "" {
			t.Fatalf("cannot verify installed service: %s", q.Problem)
		}
		var stagedDir string
		client, stagedDir = stagedTunClient(t)
		t.Cleanup(func() {
			cfg, installed := tunservice.Installed()
			if !installed || !strings.EqualFold(cfg.DataDir, stagedDir) {
				return
			}
			resp := client.callSlow(t, contract.ActionTunServiceUninstall, nil, 150*time.Second)
			if !resp.Ok {
				t.Errorf("uninstall test TUN service: %+v", resp.Error)
			}
		})
	}

	// Once TUN is on, every later exit path must turn it off again, including a
	// failed assertion and a panic. Leaving an elevated core behind would leave
	// the user's routing changed.
	tunOn := false
	defer func() {
		if !tunOn {
			return
		}
		t.Log("teardown: disabling TUN")
		resp := client.callSlow(t, contract.ActionTunSetEnabled,
			map[string]any{"enabled": false}, 60*time.Second)
		t.Logf("teardown tun.setEnabled(false): ok=%v err=%+v", resp.Ok, resp.Error)
		waitForAdapterGone(t, adapter, 20*time.Second)
	}()

	t.Log("enabling TUN")
	runProbes := os.Getenv("HALO_PROBE_EGRESS_NET") == "1"
	resp := client.callSlow(t, contract.ActionTunSetEnabled, map[string]any{
		"enabled":     true,
		"adapterName": adapter,
		"strictRoute": runProbes,
	}, 180*time.Second)
	if !resp.Ok {
		t.Fatalf("tun.setEnabled(true) failed: %+v", resp.Error)
	}
	tunOn = true

	payload, _ := resp.Result.(map[string]any)
	t.Logf("tun.setEnabled result: %v", payload)
	if payload["tunState"] != "enabled" {
		t.Fatalf("tunState = %v, want enabled", payload["tunState"])
	}
	if payload["tunElevated"] != true {
		t.Fatalf("host did not confirm a real elevated token: %v", payload)
	}
	pid, _ := payload["tunPid"].(float64)
	if pid <= 0 {
		t.Fatalf("no elevated core pid reported: %v", payload)
	}
	if got, _ := payload["tunAdapter"].(string); got != adapter {
		t.Fatalf("adapter = %q, want %q", got, adapter)
	}

	// The kernel's own view, not the host's claim.
	up := adapterUp(t, adapter)
	t.Logf("adapter status: %q", up)
	if up == "" {
		t.Fatalf("host reported TUN enabled but no adapter named %q exists", adapter)
	}
	if !strings.HasPrefix(up, "Up") {
		t.Fatalf("adapter %q is not Up: %q", adapter, up)
	}
	tunSourceIP := adapterSource(t, adapter)
	if psOutput(t, "Get-NetRoute -InterfaceAlias '"+adapter+"' -DestinationPrefix '0.0.0.0/0' -ErrorAction Stop | Select-Object -ExpandProperty InterfaceIndex") == "" {
		t.Fatal("no IPv4 default route through the TUN adapter")
	}
	t.Logf("default route: %s", psOutput(t, "(Get-NetRoute -DestinationPrefix '0.0.0.0/0' | "+
		"Sort-Object RouteMetric | Select-Object -First 3 | "+
		"ForEach-Object { \"$($_.InterfaceAlias) metric=$($_.RouteMetric)\" }) -join '; '"))

	// Proof that traffic really traverses the tunnel: pin the request's source
	// address to the tunnel's own IP and require the adapter's counters to move.
	beforeRx, beforeTx, ok := adapterBytes(t, adapter)
	if !ok {
		t.Fatalf("cannot read adapter statistics, so traffic through the tunnel is unproven")
	}
	t.Logf("adapter bytes before: rx=%d tx=%d", beforeRx, beforeTx)

	code, size := httpGetThroughTunnel(t, tunSourceIP, []string{
		"https://example.com/",
		"https://www.wintun.net/",
		"https://cp.cloudflare.com/generate_204",
	})
	t.Logf("request sourced from %s: status=%d bodyBytes=%d", tunSourceIP, code, size)

	afterRx, afterTx, ok := adapterBytes(t, adapter)
	if !ok {
		t.Fatal("adapter counters unavailable after transfer")
	}
	deltaRx, deltaTx := afterRx-beforeRx, afterTx-beforeTx
	t.Logf("adapter bytes after: rx=%d tx=%d (delta rx=%d tx=%d)",
		afterRx, afterTx, deltaRx, deltaTx)
	// A TLS handshake plus a response is kilobytes even when the body is empty,
	// so anything below a couple of kilobytes means the bytes never entered the
	// tunnel. Either direction is accepted because TUN statistics count reads
	// and writes from the driver's point of view.
	if deltaRx < 2048 && deltaTx < 2048 {
		t.Fatalf("adapter counters barely moved (rx +%d, tx +%d): traffic did not go through the tunnel",
			deltaRx, deltaTx)
	}
	if runProbes {
		runTunProbes(t, client, adapter, pid)
	}

	// Disabling must restore the machine: adapter gone, and the host back to a
	// runnable state rather than reporting a stale tunnel.
	resp = client.callSlow(t, contract.ActionTunSetEnabled,
		map[string]any{"enabled": false}, 60*time.Second)
	if !resp.Ok {
		t.Fatalf("tun.setEnabled(false) failed: %+v", resp.Error)
	}
	tunOn = false
	offPayload, _ := resp.Result.(map[string]any)
	t.Logf("tun.setEnabled(false) result: %v", offPayload)
	if offPayload["tunState"] != "disabled" {
		t.Fatalf("tunState = %v after disable", offPayload["tunState"])
	}
	if !waitForAdapterGone(t, adapter, 30*time.Second) {
		t.Fatalf("adapter %q still exists after TUN was disabled", adapter)
	}
	t.Log("adapter removed after disable")

	// The elevated core must be gone too, not merely detached.
	if exited, err := processExited(int(pid)); err != nil || !exited {
		t.Fatalf("elevated core pid %d survived disable (exited=%v err=%v)", int(pid), exited, err)
	}
	t.Logf("confirmed elevated core pid %d exited", int(pid))
}

// httpGetThroughTunnel fetches the first URL that answers, with the source
// address pinned to the tunnel.
//
// Binding an address that only our adapter owns forces the packet into the TUN
// regardless of how Windows breaks the tie between several default routes.
func httpGetThroughTunnel(t *testing.T, sourceIP string, urls []string) (int, int) {
	t.Helper()
	dialer := &net.Dialer{
		Timeout:   20 * time.Second,
		LocalAddr: &net.TCPAddr{IP: net.ParseIP(sourceIP)},
	}
	client := &http.Client{
		Timeout:   25 * time.Second,
		Transport: &http.Transport{DialContext: dialer.DialContext},
	}
	var lastErr error
	for _, u := range urls {
		req, err := http.NewRequest(http.MethodGet, u, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", "clash-halo-e2e")
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			t.Logf("GET %s with source %s failed: %v", u, sourceIP, err)
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		if resp.StatusCode >= 400 {
			lastErr = fmt.Errorf("%s: status %d", u, resp.StatusCode)
			continue
		}
		return resp.StatusCode, len(body)
	}
	t.Fatalf("no request succeeded with source %s: %v", sourceIP, lastErr)
	return 0, 0
}
