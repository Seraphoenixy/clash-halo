package tunservice

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"

	"clash-halo/native/windows/internal/core"
	"clash-halo/native/windows/internal/tunconfig"
	"clash-halo/native/windows/internal/tunsup"
)

// Logger is the service's diagnostic sink. The service writes to a file in its
// protected directory; tests and --console pass something else.
type Logger func(format string, args ...any)

// Controller owns the one core the service may run.
//
// All start/stop work happens under opMu, so two requests cannot race the same
// adapter. Status reads take only mu and never block on a starting core.
type Controller struct {
	cfg Config
	log Logger

	opMu sync.Mutex
	// core is non-nil only while a core is running. Guarded by opMu.
	core   *tunsup.Runner
	bridge *connectionBridge

	mu      sync.Mutex
	status  tunsup.Status
	closing bool
	// ready and grace are seams for tests: production uses the OS adapter
	// list and the production grace period.
	ready        func(string) bool
	networkReady func(string) bool
	grace        time.Duration
	hostPID      int
	host         windows.Handle
	watchEnd     chan struct{}
	// configHash identifies the staged document currently running, so a
	// repeated start with the same host and config is a no-op.
	configHash string
	// startConfig is the host's config path for the running core. It is kept
	// so a resume can restart the core without a new request from the host.
	// Guarded by opMu.
	startConfig string

	// Resume recovery. The waits are fields rather than constants so tests do
	// not have to sleep through the production schedule. resumeEpoch makes a
	// later wake supersede an earlier wait instead of being ignored by it.
	resumeMu       sync.Mutex
	resumeEpoch    int
	resumeLast     time.Time
	resumeWait     time.Duration
	resumePoll     time.Duration
	resumeSettle   time.Duration
	resumeCooldown time.Duration

	// Egress health watchdog. It catches the state the core cannot leave on
	// its own: the process is alive and the adapter exists, but its outbound
	// traffic goes back into the tunnel, so every dial and DNS query times
	// out. The fields are seams so tests can run the schedule in milliseconds.
	healthMu           sync.Mutex
	healthEnd          chan struct{}
	healthProbe        egressChecker
	healthNewProbe     func(controller, secret, proxyTag string) egressChecker
	physicalProbe      func(adapter string) bool
	healthTargets      []string
	proxyHealthTargets []string
	healthInitialWait  time.Duration
	healthPeriod       time.Duration
	healthFailures     int
	healthRestartAt    time.Time
	healthRestarts     int
}

// NewController builds an idle controller. No process is started here.
func NewController(cfg Config, log Logger) *Controller {
	if log == nil {
		log = func(string, ...any) {}
	}
	// The installer creates these, but a --console run against a prepared
	// directory may have removed them; failing later with "cannot write" would
	// be less clear than creating them now.
	_ = os.MkdirAll(cfg.RunDir, 0o700)
	return &Controller{
		cfg:                cfg,
		log:                log,
		ready:              tunsup.AdapterExists,
		networkReady:       physicalDefaultRouteExists,
		grace:              coreGracePeriod,
		resumeWait:         resumeNetworkWait,
		resumePoll:         resumeNetworkPoll,
		resumeSettle:       resumeSettleDelay,
		resumeCooldown:     resumeRestartCooldown,
		healthTargets:      healthTargets,
		proxyHealthTargets: proxyHealthTargets,
		healthNewProbe: func(controller, secret, proxyTag string) egressChecker {
			probe := newCoreEgressProbe(controller, secret, healthProbeTimeout)
			probe.proxyTag = proxyTag
			return probe
		},
		physicalProbe: func(adapter string) bool {
			return physicalEgressReachable(adapter, physicalProbeTimeout)
		},
		healthInitialWait: healthInitialDelay,
		healthPeriod:      healthInterval,
		status: tunsup.Status{
			V:       tunsup.StatusVersion,
			State:   tunsup.StateStopped,
			Message: "",
		},
	}
}

// Config returns the install description the controller was built with.
func (c *Controller) Config() Config { return c.cfg }

// Status returns a copy of the current state.
func (c *Controller) Status() tunsup.Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.status
}

// Handle dispatches one control frame.
func (c *Controller) Handle(req *Request) (any, *WireError) {
	switch req.Action {
	case ActionPing:
		return PingResult{
			Protocol:     ProtocolVersion,
			Version:      "1",
			OwnerSID:     c.cfg.OwnerSID,
			CoreSHA256:   c.cfg.CoreSHA256,
			DataDir:      c.cfg.DataDir,
			ServiceState: string(c.Status().State),
			CoreRuntime:  CoreRuntimeVersion,
		}, nil
	case ActionStatus:
		return c.Status(), nil
	case ActionStart:
		var p StartParams
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, &WireError{Code: CodeBadRequest, Message: "start 参数不是 JSON: " + err.Error()}
		}
		if e := c.Start(p.Config, p.HostPID); e != nil {
			return nil, e
		}
		return c.Status(), nil
	case ActionStop:
		if e := c.Stop(""); e != nil {
			return nil, e
		}
		return c.Status(), nil
	default:
		return nil, &WireError{Code: CodeUnknownAction, Message: "未知操作: " + req.Action}
	}
}

// Start launches one core from configPath on behalf of hostPID.
//
// The returned status is the settled state: running with the adapter that was
// actually created, or failed with the core's own explanation. A failed start
// never leaves a process behind.
func (c *Controller) Start(configPath string, hostPID int) *WireError {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	return c.startLocked(configPath, hostPID, false)
}

// startLocked is Start without the lock; force skips the "same document is
// already running" shortcut that a power-resume restart must not take.
func (c *Controller) startLocked(configPath string, hostPID int, force bool) *WireError {
	if c.isClosing() {
		return &WireError{Code: CodeServiceStopping, Message: "服务正在停止"}
	}
	if hostPID <= 0 {
		return &WireError{Code: CodeBadRequest, Message: "缺少宿主进程号"}
	}
	if !within(c.cfg.DataDir, configPath) {
		return &WireError{Code: CodeRejected, Message: "配置路径不在数据目录内"}
	}
	if err := c.verifyCore(); err != nil {
		c.setStatus(tunsup.StateFailed, 0, "", err.Error(), hostPID)
		return &WireError{Code: CodeRejected, Message: err.Error()}
	}
	raw, err := readConfig(configPath)
	if err != nil {
		c.setStatus(tunsup.StateFailed, 0, "", err.Error(), hostPID)
		return &WireError{Code: CodeRejected, Message: err.Error()}
	}
	adapter, err := CheckConfigForTun(c.cfg.DataDir, raw)
	if err != nil {
		msg := "配置未通过提权前检查: " + err.Error()
		c.setStatus(tunsup.StateFailed, 0, "", msg, hostPID)
		return &WireError{Code: CodeRejected, Message: msg}
	}
	hash := digest(raw)
	controller, controllerSecret := clashController(raw)
	proxyTag := proxyOutboundTag(raw)

	if !force && c.alreadyRunning(hash, hostPID) {
		return nil
	}

	// Watch the host before starting anything: a host that is already gone
	// must not cost a core start, and a host that dies during startup is
	// caught by the same handle.
	hostHandle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(hostPID))
	if err != nil {
		msg := fmt.Sprintf("无法监视宿主进程 %d: %v", hostPID, err)
		c.setStatus(tunsup.StateFailed, 0, "", msg, hostPID)
		return &WireError{Code: CodeRejected, Message: msg}
	}

	c.setStatus(tunsup.StateStarting, 0, adapter, "正在启动内核", hostPID)
	c.stopCoreLocked()
	c.clearHostLocked()
	watchEnd := make(chan struct{})
	c.mu.Lock()
	c.host = hostHandle
	c.hostPID = hostPID
	c.watchEnd = watchEnd
	c.mu.Unlock()
	go c.watchHost(hostHandle, hostPID, watchEnd)

	if controller != "" {
		bridge, err := openConnectionBridge(controller, controllerSecret)
		if err != nil {
			c.clearHostLocked()
			msg := "无法监听连接接口: " + err.Error()
			c.setStatus(tunsup.StateFailed, 0, "", msg, hostPID)
			return &WireError{Code: CodeStartFailed, Message: msg}
		}
		c.bridge = bridge
		controller, controllerSecret = bridge.endpoint, bridge.token
	}
	firstError := ""
	startedAt := time.Now()
	for attempt := 1; attempt <= 3; attempt++ {
		remaining := maxStartBudget - time.Since(startedAt)
		if remaining < 5*time.Second {
			if firstError == "" {
				firstError = "TUN 启动超过时间预算"
			}
			break
		}
		budget := coreStartupTimeout
		if budget > remaining {
			budget = remaining
		}
		name := adapterVariant(adapter, attempt-1)
		staged, err := tunconfig.SetAdapterName(raw, name)
		if err != nil {
			firstError = err.Error()
			break
		}
		stagedPath := filepath.Join(c.cfg.RunDir, "runtime.json")
		if err := writeFileAtomic(stagedPath, staged, 0o600); err != nil {
			firstError = "无法写入运行配置: " + err.Error()
			break
		}
		// The host's own check is skipped in service mode; validate the exact
		// bytes the core will read once, not once per retry.
		if attempt == 1 {
			if err := core.Validate(c.cfg.CorePath, stagedPath); err != nil {
				firstError = "配置未通过 Mihomo 校验: " + err.Error()
				break
			}
		}
		if c.bridge != nil {
			staged, err = c.bridge.configure(staged)
			if err != nil {
				firstError = err.Error()
				break
			}
		}
		proc, err := c.launch(staged, name, budget)
		if err == nil {
			c.core = proc
			c.configHash = hash
			c.startConfig = configPath
			c.healthMu.Lock()
			if c.healthNewProbe != nil {
				c.healthProbe = c.healthNewProbe(controller, controllerSecret, proxyTag)
			} else {
				probe := newCoreEgressProbe(controller, controllerSecret, healthProbeTimeout)
				probe.proxyTag = proxyTag
				c.healthProbe = probe
			}
			c.healthMu.Unlock()
			c.setStatus(tunsup.StateRunning, proc.PID(), name, "TUN 已启用", hostPID)
			c.startEgressWatchdog()
			c.log("tun started pid=%d adapter=%s host=%d", proc.PID(), name, hostPID)
			return nil
		}
		var conflict *adapterConflictError
		if !errors.As(err, &conflict) {
			firstError = err.Error()
			break
		}
		c.log("adapter %q conflicted, retrying with a fresh name: %s", name, conflict.Error())
		firstError = err.Error()
	}
	c.stopCoreLocked()
	c.clearHostLocked()
	c.setStatus(tunsup.StateFailed, 0, "", firstError, hostPID)
	c.log("tun start failed: %s", firstError)
	return &WireError{Code: CodeStartFailed, Message: firstError}
}

// Stop ends the running core. message, when set, is what the snapshot shows
// after a requested stop; an empty message means "stopped, no error".
func (c *Controller) Stop(message string) *WireError {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	c.stopCoreLocked()
	c.clearHostLocked()
	next := tunsup.StateStopped
	if message != "" {
		next = tunsup.StateFailed
	}
	c.setStatus(next, 0, "", message, 0)
	if message != "" {
		c.log("tun stopped: %s", message)
	}
	return nil
}

// Restart recreates the running core from the same host document.
//
// It exists for states Mihomo cannot leave on its own. The known one is a
// Windows resume: the core can come back with no default interface, its own
// power listener only resets existing connections, and every new dial then
// fails with "no route to internet" even though the adapter and process are
// still alive. Reusing the host request keeps the host watchdog and ownership
// semantics identical to a normal start; only the "already running" shortcut
// is skipped.
func (c *Controller) Restart(reason string) {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	c.restartLocked(reason)
}

// restartLocked is Restart without the lock, so the egress watchdog can reuse
// it while holding opMu.
func (c *Controller) restartLocked(reason string) {
	if c.isClosing() {
		return
	}
	st := c.Status()
	if st.State != tunsup.StateRunning || c.core == nil || c.startConfig == "" {
		return
	}
	if tunsup.ProcessState(st.HostPID) == tunsup.ProcessGone {
		c.log("restart skipped: host %d is gone", st.HostPID)
		return
	}
	c.log("restarting tun core: %s", reason)
	if e := c.startLocked(c.startConfig, st.HostPID, true); e != nil {
		// startLocked has already published the failed state. The host polls
		// it and either retries or falls back to ordinary proxy mode.
		c.log("restart failed: %s", e.Message)
	}
}

// startEgressWatchdog (re)arms the periodic egress probe for the core that is
// running now. Caller holds opMu.
//
// It is separate from startLocked's success path only so tests can start a
// core without waiting for the schedule.
func (c *Controller) startEgressWatchdog() {
	c.healthMu.Lock()
	if c.healthEnd != nil {
		close(c.healthEnd)
		c.healthEnd = nil
	}
	end := make(chan struct{})
	c.healthEnd = end
	c.healthFailures = 0
	c.healthMu.Unlock()
	go c.watchEgress(end)
}

// stopEgressWatchdog ends the probe loop. Caller holds opMu.
func (c *Controller) stopEgressWatchdog() {
	c.healthMu.Lock()
	if c.healthEnd != nil {
		close(c.healthEnd)
		c.healthEnd = nil
	}
	c.healthFailures = 0
	c.healthMu.Unlock()
}

// watchEgress probes the core's direct outbound on a fixed schedule and
// restarts the core when the probe keeps failing while the physical network
// is reachable.
//
// The failure it repairs is not a crashed core: the process and adapter stay
// alive, but the core's own dials go back into the tunnel, so every request
// and every DNS query times out until the core is restarted or the physical
// interface is reconnected. Nothing in Mihomo reports that state, and the
// host cannot see it either — the service is the only component that both
// runs the core and can ask it to fetch something.
func (c *Controller) watchEgress(end chan struct{}) {
	c.healthMu.Lock()
	wait := c.healthInitialWait
	period := c.healthPeriod
	c.healthMu.Unlock()
	if wait <= 0 {
		wait = healthInitialDelay
	}
	if !sleepUntil(end, wait) {
		return
	}
	if period <= 0 {
		period = healthInterval
	}
	ticker := time.NewTicker(period)
	defer ticker.Stop()
	for {
		c.checkEgress(end)
		select {
		case <-end:
			return
		case <-ticker.C:
		}
	}
}

// checkEgress performs one probe and restarts the core when the failure
// threshold is reached. It never blocks a control request: it takes opMu only
// for the restart itself.
func (c *Controller) checkEgress(end chan struct{}) {
	st := c.Status()
	if st.State != tunsup.StateRunning {
		return
	}
	c.healthMu.Lock()
	probe := c.healthProbe
	targets := c.healthTargets
	proxyTargets := c.proxyHealthTargets
	c.healthMu.Unlock()
	if probe == nil {
		return
	}
	// Which outbound decides health depends on what the document carries.
	//
	// With a proxy outbound, that is the one user traffic goes through: the
	// 2026-11-29 incident kept a healthy direct outbound and DNS while every
	// proxied stream failed, and a direct-only verdict would have called that
	// tunnel healthy. A failing direct target alone is not a fault either —
	// one unreachable mainland address must not tear down a working tunnel.
	//
	// Without a proxy outbound (direct mode) the direct outbound is all there
	// is, so it decides.
	//
	// Only the decisive outbound is probed. Probing both would double the worst
	// case to the whole 20 s period (each failed target costs the 4 s delay
	// timeout), and the verdict of the ignored half never changes the outcome.
	var err error
	proxyDecides := false
	if proxyProbe, ok := probe.(proxyEgressChecker); ok {
		applies, proxyErr := proxyProbe.CheckProxy(proxyTargets)
		if applies {
			proxyDecides = true
			err = proxyErr
		}
	}
	if !proxyDecides {
		err = probe.Check(targets)
	}
	if err == nil {
		c.healthMu.Lock()
		c.healthFailures = 0
		c.healthMu.Unlock()
		return
	} else {
		c.healthMu.Lock()
		c.healthFailures++
		failures := c.healthFailures
		c.healthMu.Unlock()
		if failures < healthFailureThreshold {
			c.log("egress probe failed (%d/%d): %v", failures, healthFailureThreshold, err)
			return
		}
		// A restart cannot fix a network that is down, and it would drop the
		// connections that still work. The physical dial is the
		// discriminator; without it every Wi-Fi dropout would look like a
		// tunnel fault.
		physical := c.physicalProbe
		if physical != nil && !physical(st.Adapter) {
			c.log("egress probe failed but the physical network is unreachable; not restarting")
			return
		}
		c.log("egress probe failed %d times: %v", failures, err)
		c.healthMu.Lock()
		tooSoon := !c.healthRestartAt.IsZero() && time.Since(c.healthRestartAt) < healthRestartCooldown
		if !tooSoon {
			c.healthRestartAt = time.Now()
			c.healthRestarts++
		}
		c.healthFailures = 0
		c.healthMu.Unlock()
		if tooSoon {
			c.log("egress restart suppressed by cooldown")
			return
		}
		select {
		case <-end:
			return
		default:
		}
		// The restart below holds opMu for one start budget, so a Stop or a
		// TUN toggle arriving mid-restart waits for it — the same blocking a
		// manual Start would already cause. That trade-off is accepted: the
		// restart must not race a concurrent stop.
		c.opMu.Lock()
		c.restartLocked("TUN 出站失效")
		c.opMu.Unlock()
	}
}

// sleepUntil waits for d or until the watchdog is stopped.
func sleepUntil(end chan struct{}, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-end:
		return false
	case <-timer.C:
		return true
	}
}

// ScheduleResumeRecovery restarts the core after the machine wakes, once the
// physical network is usable again.
//
// The delay is deliberate: starting Mihomo before Wi-Fi/Ethernet has
// reconnected would reproduce the very state this recovery exists to fix. A
// second power notification while one recovery is already waiting is ignored.
func (c *Controller) ScheduleResumeRecovery() {
	if c.Status().State != tunsup.StateRunning {
		return
	}
	c.resumeMu.Lock()
	if !c.resumeLast.IsZero() && time.Since(c.resumeLast) < c.resumeCooldown {
		c.resumeMu.Unlock()
		return
	}
	c.resumeLast = time.Now()
	c.resumeEpoch++
	epoch := c.resumeEpoch
	c.resumeMu.Unlock()

	go c.recoverAfterResume(epoch)
}

func (c *Controller) recoverAfterResume(epoch int) {
	st := c.Status()
	if st.State != tunsup.StateRunning || c.isClosing() {
		return
	}
	adapter := st.Adapter
	pid := st.PID
	deadline := time.Now().Add(c.resumeWait)
	for !c.networkReady(adapter) {
		if c.isClosing() || !c.resumeStillCurrent(epoch, pid) {
			return
		}
		if time.Now().After(deadline) {
			c.log("resume: physical default route did not return within %s; tunnel left running", c.resumeWait)
			return
		}
		time.Sleep(c.resumePoll)
	}
	// Give DHCP/DNS a moment to settle; a core started against a half-up
	// interface can miss its first interface notification for the same reason
	// the resume did.
	time.Sleep(c.resumeSettle)
	if !c.resumeStillCurrent(epoch, pid) {
		return
	}
	c.Restart("system resumed")
}

// resumeStillCurrent is false when a newer resume superseded this wait, or
// when the user disabled/re-enabled TUN (which changes the core pid) while it
// was waiting.
func (c *Controller) resumeStillCurrent(epoch int, pid int) bool {
	c.resumeMu.Lock()
	current := c.resumeEpoch == epoch
	c.resumeMu.Unlock()
	if !current {
		return false
	}
	st := c.Status()
	return st.State == tunsup.StateRunning && st.PID == pid
}

// Shutdown stops the core and refuses further starts. Safe to call twice.
func (c *Controller) Shutdown() {
	c.mu.Lock()
	if c.closing {
		c.mu.Unlock()
		return
	}
	c.closing = true
	c.mu.Unlock()
	c.opMu.Lock()
	c.stopCoreLocked()
	c.clearHostLocked()
	c.setStatus(tunsup.StateStopped, 0, "", "", 0)
	c.opMu.Unlock()
}

func (c *Controller) isClosing() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closing
}

// alreadyRunning is true when the same host asks again for the same document
// and the core is still healthy. It keeps a double click from restarting the
// tunnel and re-creating the adapter.
func (c *Controller) alreadyRunning(hash string, hostPID int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.status.State != tunsup.StateRunning || c.hostPID != hostPID {
		return false
	}
	if c.configHash != hash {
		return false
	}
	// Do not compare the adapter to the configured name: a conflict retry may
	// have chosen "clash-halo-1". The document hash is the identity.
	return c.core != nil && c.core.Alive() && c.ready(c.status.Adapter)
}

// launch starts one core and waits until its adapter exists or it fails.
func (c *Controller) launch(staged []byte, adapter string, budget time.Duration) (*tunsup.Runner, error) {
	logPath := filepath.Join(c.cfg.RunDir, "core.log")
	p, err := tunsup.StartRunner(tunsup.RunnerOptions{
		CorePath: c.cfg.CorePath,
		Config:   staged,
		WorkDir:  c.cfg.RunDir,
		LogPath:  logPath,
		LogLimit: coreLogLimit,
	})
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(budget)
	for time.Now().Before(deadline) {
		if !p.Alive() {
			output := tunsup.TailText(logPath, 8<<10, p.LogStart())
			err := fmt.Errorf("TUN 适配器未能建立：%s", output)
			if tunsup.IsAdapterConflict(output) {
				p.Stop(c.grace)
				return nil, &adapterConflictError{detail: err.Error()}
			}
			p.Stop(c.grace)
			return nil, err
		}
		if c.isClosing() {
			p.Stop(c.grace)
			return nil, errors.New("服务正在停止")
		}
		if c.ready(adapter) {
			return p, nil
		}
		time.Sleep(readinessPoll)
	}
	output := tunsup.TailText(logPath, 8<<10, p.LogStart())
	p.Stop(c.grace)
	return nil, fmt.Errorf("等待 TUN 适配器超时（%s）：%s", budget, output)
}

// stopCoreLocked kills the current core if any. Caller holds opMu.
func (c *Controller) stopCoreLocked() {
	c.stopEgressWatchdog()
	if c.bridge != nil {
		_ = c.bridge.server.Close()
		c.bridge = nil
	}
	if c.core != nil {
		c.core.Stop(c.grace)
		c.core = nil
	}
	c.configHash = ""
	c.startConfig = ""
	c.healthMu.Lock()
	c.healthProbe = nil
	c.healthMu.Unlock()
}

// watchHost stops the core when the owning host exits.
func (c *Controller) watchHost(handle windows.Handle, hostPID int, end chan struct{}) {
	for {
		event, err := windows.WaitForSingleObject(handle, 1000)
		if err != nil || event != uint32(windows.WAIT_TIMEOUT) {
			select {
			case <-end:
				return
			default:
			}
			c.hostGone(hostPID)
			return
		}
		select {
		case <-end:
			return
		default:
		}
	}
}

func (c *Controller) hostGone(hostPID int) {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	if c.isClosing() {
		return
	}
	c.mu.Lock()
	current := c.hostPID
	c.mu.Unlock()
	if current != hostPID {
		return
	}
	c.log("host %d exited; stopping the tunnel", hostPID)
	c.stopCoreLocked()
	c.clearHostLocked()
	c.setStatus(tunsup.StateFailed, 0, "", "宿主已退出，TUN 已停止", 0)
}

// clearHostLocked releases the watcher. Caller holds opMu.
func (c *Controller) clearHostLocked() {
	c.mu.Lock()
	end := c.watchEnd
	handle := c.host
	c.watchEnd = nil
	c.host = 0
	c.hostPID = 0
	c.mu.Unlock()
	if end != nil {
		close(end)
	}
	if handle != 0 {
		_ = windows.CloseHandle(handle)
	}
}

// setStatus publishes one transition.
func (c *Controller) setStatus(st tunsup.State, pid int, adapter, message string, hostPID int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.status = tunsup.Status{
		V:         tunsup.StatusVersion,
		State:     st,
		PID:       pid,
		Adapter:   adapter,
		Elevated:  true,
		Message:   message,
		HostPID:   hostPID,
		UpdatedMs: time.Now().UnixMilli(),
	}
}

// verifyCore refuses to run anything but the bytes approved for this build.
func (c *Controller) verifyCore() error {
	if err := statCore(c.cfg.CorePath); err != nil {
		return err
	}
	return checkApprovedCore(c.cfg.CorePath, c.cfg.CoreSHA256)
}

// adapterVariant returns the Nth candidate name. Variant 0 is the requested
// name; later variants get a numeric suffix so a dead registration cannot make
// every attempt fail.
func adapterVariant(base string, n int) string {
	base = strings.TrimSpace(base)
	if n <= 0 {
		return base
	}
	suffix := fmt.Sprintf("-%d", n)
	max := tunconfig.MaxAdapterNameBytes - len(suffix)
	if len(base) > max {
		base = base[:max]
	}
	return base + suffix
}

// adapterConflictError marks a failure that a new adapter name can fix.
type adapterConflictError struct{ detail string }

func (e *adapterConflictError) Error() string { return e.detail }

func readConfig(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("无法读取配置: %w", err)
	}
	if info.Size() <= 0 || info.Size() > maxConfigBytes {
		return nil, fmt.Errorf("配置大小 %d 不在允许范围内", info.Size())
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("无法读取配置: %w", err)
	}
	return body, nil
}

func writeFileAtomic(path string, body []byte, perm os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, body, perm); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func digest(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}
