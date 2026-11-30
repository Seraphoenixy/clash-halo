package tunservice

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// coreEgressProbe asks the running core to fetch a URL through its own direct
// outbound and reports whether that succeeded.
//
// The Clash API's delay endpoint performs the request inside the core, so the
// probe exercises the same dialer, interface binding and route lookup that
// user traffic uses. A plain connection from this service would not: the
// service can bind to the physical adapter itself and would therefore keep
// reporting success while the core is stuck in a routing loop.
//
// Direct egress alone is not enough. A tunnel whose direct outbound works but
// whose proxy outbound cannot hold a stream still carries no proxied traffic:
// the 2026-11-29 incident had a healthy direct outbound and DNS for the whole
// failure window while every Naive stream ended in a QUIC protocol error, so a
// direct-only probe never armed the restart. The proxy outbound is therefore
// probed with the same endpoint and must also succeed.
type coreEgressProbe struct {
	controller string
	secret     string
	client     *http.Client
	// proxyTag is the outbound tag the generated document uses for the
	// selected node. Empty disables the proxy half of the probe, which is what
	// a document without a proxy outbound needs.
	proxyTag string
}

func newCoreEgressProbe(controller, secret string, timeout time.Duration) *coreEgressProbe {
	return &coreEgressProbe{
		controller: strings.TrimSpace(controller),
		secret:     secret,
		client:     &http.Client{Timeout: timeout},
	}
}

// Check returns nil when at least one target is reachable through the core.
//
// Every target is tried before reporting failure: one unreachable address is
// not evidence that the tunnel is broken.
func (p *coreEgressProbe) Check(targets []string) error {
	if p == nil || p.controller == "" {
		return errNoController
	}
	return p.checkOutbound("direct", targets, "直连")
}

// CheckProxy is Check for the node's own outbound.
//
// The direct probe answers "can this machine still reach the network through
// the core". This one answers the question a user actually asks: "does the
// node still carry traffic". They fail independently — a core that lost its
// QUIC session to the node keeps a perfectly working direct outbound.
//
// The bool reports whether the probe applies at all. A document without a
// proxy outbound (direct mode) has nothing to check, and the caller must then
// keep the direct verdict instead of reading a nil error as "healthy".
func (p *coreEgressProbe) CheckProxy(targets []string) (bool, error) {
	if p == nil || p.controller == "" {
		return false, errNoController
	}
	if p.proxyTag == "" {
		return false, nil
	}
	return true, p.checkOutbound(p.proxyTag, targets, "节点")
}

func (p *coreEgressProbe) checkOutbound(tag string, targets []string, label string) error {
	if len(targets) == 0 {
		return errNoProbeTargets
	}
	var lastErr error
	for _, target := range targets {
		if err := p.checkOne(tag, target); err != nil {
			lastErr = err
			continue
		}
		return nil
	}
	if lastErr == nil {
		lastErr = errNoProbeTargets
	}
	return fmt.Errorf("经 %s 出站探测失败: %w", label, lastErr)
}

var errNoController = fmt.Errorf("核心未开启控制接口，无法探测出站")
var errNoProbeTargets = fmt.Errorf("没有可用的探测目标")

// egressChecker is the seam the controller uses so tests can decide the
// outcome of a probe without a running core.
type egressChecker interface {
	Check(targets []string) error
}

// proxyEgressChecker is the optional second half of a probe. A checker that
// does not implement it is treated as direct-only, which keeps the seam small
// for tests that only exercise the restart decision.
type proxyEgressChecker interface {
	CheckProxy(targets []string) (bool, error)
}

func (p *coreEgressProbe) checkOne(tag, target string) error {
	endpoint := "http://" + p.controller + "/proxies/" + url.PathEscape(tag) + "/delay?url=" +
		url.QueryEscape(target) + "&timeout=" +
		fmt.Sprint(healthDelayTimeout.Milliseconds())
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	if p.secret != "" {
		req.Header.Set("Authorization", "Bearer "+p.secret)
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return fmt.Errorf("控制接口无响应: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("经 %s 出站访问 %s 失败（HTTP %d）：%s",
			tag, target, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var delay struct {
		Delay int `json:"delay"`
	}
	if err := json.Unmarshal(body, &delay); err != nil {
		return fmt.Errorf("控制接口返回无法解析: %w", err)
	}
	return nil
}

// physicalProbeTarget is dialled with a source address bound to the physical
// adapter, so the packet cannot enter the tunnel.
const physicalProbeTarget = "223.5.5.5:443"

// physicalProbeTarget6 is the IPv6 half of the physical probe: Alibaba's
// public DNS over IPv6, tried only when the IPv4 dial could not leave.
const physicalProbeTarget6 = "[2400:3200::1]:443"
