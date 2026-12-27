package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// probeDoHURL is the DNS transport used by the relay while TUN is active.
//
// Plain UDP/53 from the physical address is blocked by the live TUN on this
// machine even though TCP/443 to the same resolver works. DoH keeps the query
// on the same verified physical path without introducing a cleartext DNS
// dependency.
const probeDoHURL = "https://223.5.5.5/dns-query"

// probeEgress is the physical path measurements must use.
//
// When TUN is active it owns the default route, so an unbound socket from the
// host (the TCP/UDP reachability checks) and an unbound outbound in the
// disposable probe core would both be captured by the tunnel — the test would
// silently measure the active node instead of the node under test. Binding the
// sockets and outbounds to the physical adapter keeps measurement traffic off
// both the system proxy and the tunnel.
type probeEgress struct {
	Name string
	IPv4 net.IP
	// DNSListen is the loopback address the relay listens on while a probe run
	// is in flight. It is what the probe core is configured to use.
	DNSListen string
}

// discoverProbeEgress picks the physical adapter that should carry
// measurements, excluding the TUN adapter by name.
//
// Candidates must be up, not loopback or tunnel interfaces, and have a global
// IPv4 address. An adapter with a default gateway and a lower IPv4 metric wins;
// without a gateway the adapter is still usable on a single-homed machine, so
// it is kept as a fallback instead of failing the whole measurement.
func discoverProbeEgress(excludeAdapter string) (*probeEgress, error) {
	const flags = windows.GAA_FLAG_INCLUDE_GATEWAYS
	size := uint32(16 << 10)
	var first *windows.IpAdapterAddresses
	var buf []byte
	ok := false
	for attempt := 0; attempt < 4; attempt++ {
		buf = make([]byte, size)
		first = (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, flags, 0, first, &size)
		if err == nil {
			ok = true
			break
		}
		if !errors.Is(err, windows.ERROR_BUFFER_OVERFLOW) {
			return nil, fmt.Errorf("无法枚举网卡: %w", err)
		}
		if size < 8<<10 {
			size = 8 << 10
		}
	}
	if !ok || first == nil {
		return nil, errors.New("无法枚举网卡")
	}

	type candidate struct {
		egress probeEgress
		score  uint64
	}
	var best *candidate
	for adapter := first; adapter != nil; adapter = adapter.Next {
		if adapter.OperStatus != windows.IfOperStatusUp {
			continue
		}
		if adapter.IfType == windows.IF_TYPE_SOFTWARE_LOOPBACK ||
			adapter.IfType == windows.IF_TYPE_TUNNEL {
			continue
		}
		name := windows.UTF16PtrToString(adapter.FriendlyName)
		if name == "" || strings.EqualFold(name, excludeAdapter) {
			continue
		}
		ip := firstIPv4Unicast(adapter.FirstUnicastAddress)
		if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
			continue
		}
		gateway := hasIPv4Gateway(adapter.FirstGatewayAddress)
		score := uint64(adapter.Ipv4Metric)
		if !gateway {
			score += 1 << 40
		}
		if best != nil && score >= best.score {
			continue
		}
		best = &candidate{egress: probeEgress{Name: name, IPv4: ip}, score: score}
	}
	if best == nil {
		return nil, fmt.Errorf("找不到可用的物理网卡（已排除 %q）", excludeAdapter)
	}
	return &best.egress, nil
}

func firstIPv4Unicast(list *windows.IpAdapterUnicastAddress) net.IP {
	for entry := list; entry != nil; entry = entry.Next {
		if ip := sockaddrIPv4(entry.Address); ip != nil {
			return ip
		}
	}
	return nil
}

func hasIPv4Gateway(list *windows.IpAdapterGatewayAddress) bool {
	for entry := list; entry != nil; entry = entry.Next {
		if sockaddrIPv4(entry.Address) != nil {
			return true
		}
	}
	return false
}

func sockaddrIPv4(sa windows.SocketAddress) net.IP {
	if sa.Sockaddr == nil || sa.SockaddrLength < 2 {
		return nil
	}
	if sa.Sockaddr.Addr.Family != windows.AF_INET {
		return nil
	}
	if int(sa.SockaddrLength) < int(unsafe.Sizeof(syscall.RawSockaddrInet4{})) {
		return nil
	}
	v4 := (*syscall.RawSockaddrInet4)(unsafe.Pointer(sa.Sockaddr))
	return net.IPv4(v4.Addr[0], v4.Addr[1], v4.Addr[2], v4.Addr[3]).To4()
}

// tcpDialer binds to the physical adapter so the kernel does not send the SYN
// into the TUN default route.
func (e *probeEgress) tcpDialer(timeout time.Duration) *net.Dialer {
	return &net.Dialer{Timeout: timeout, LocalAddr: &net.TCPAddr{IP: e.IPv4}}
}

// udpListen binds a datagram socket to the physical adapter.
func (e *probeEgress) udpListen() (*net.UDPConn, error) {
	return net.ListenUDP("udp4", &net.UDPAddr{IP: e.IPv4})
}

// resolve resolves a node host through the physical path, not through the TUN's
// DNS hijack. Literal IPs are returned unchanged.
func (e *probeEgress) resolve(ctx context.Context, host string) (net.IP, error) {
	if ip := net.ParseIP(host); ip != nil {
		return ip, nil
	}
	server := e.DNSListen
	if server == "" {
		return nil, errors.New("没有可用于测试的 DNS 服务器")
	}
	resolver := &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			dialer := &net.Dialer{Timeout: 4 * time.Second}
			return dialer.DialContext(ctx, network, server)
		},
	}
	ips, err := resolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	for _, addr := range ips {
		if v4 := addr.IP.To4(); v4 != nil {
			return v4, nil
		}
	}
	return nil, fmt.Errorf("%s 没有 IPv4 地址", host)
}

// dnsRelay receives loopback DNS datagrams and forwards them over HTTPS
// through the selected physical adapter.
type dnsRelay struct {
	conn   *net.UDPConn
	dohURL string
	client *http.Client
	once   sync.Once
}

func startDoHRelay(e *probeEgress, endpoint string) (*dnsRelay, error) {
	listen, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return nil, err
	}
	dialer := &net.Dialer{
		Timeout:   4 * time.Second,
		LocalAddr: &net.TCPAddr{IP: e.IPv4},
	}
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   4 * time.Second,
		ResponseHeaderTimeout: 4 * time.Second,
	}
	r := &dnsRelay{
		conn:   listen,
		dohURL: endpoint,
		client: &http.Client{Transport: transport, Timeout: 6 * time.Second},
	}
	go r.serve()
	return r, nil
}

func (r *dnsRelay) Addr() string { return r.conn.LocalAddr().String() }

func (r *dnsRelay) serve() {
	buf := make([]byte, 4096)
	for {
		n, from, err := r.conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		query := append([]byte(nil), buf[:n]...)
		go r.forward(query, from)
	}
}

func (r *dnsRelay) forward(query []byte, from *net.UDPAddr) {
	response, err := r.forwardDoH(query)
	if err != nil {
		return
	}
	_, _ = r.conn.WriteToUDP(response, from)
}

func (r *dnsRelay) forwardDoH(query []byte) ([]byte, error) {
	req, err := http.NewRequest(http.MethodPost, r.dohURL, bytes.NewReader(query))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/dns-message")
	req.Header.Set("Accept", "application/dns-message")
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("DoH 返回 %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return nil, err
	}
	if len(body) == 0 {
		return nil, errors.New("DoH 返回空响应")
	}
	return body, nil
}

func (r *dnsRelay) Close() {
	r.once.Do(func() {
		_ = r.conn.Close()
		r.client.CloseIdleConnections()
	})
}

// applyProbeEgress rewrites a disposable probe config so every outbound and
// every DNS lookup uses the physical adapter and the relay.
func applyProbeEgress(config map[string]any, e *probeEgress) error {
	if e == nil || e.Name == "" {
		return errors.New("缺少测试出口")
	}
	outbounds, ok := config["outbounds"].([]any)
	if !ok || len(outbounds) == 0 {
		return errors.New("测试配置没有出站")
	}
	for _, raw := range outbounds {
		outbound, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if outbound["type"] == "block" {
			continue
		}
		outbound["bind_interface"] = e.Name
	}
	host, portText, err := net.SplitHostPort(e.DNSListen)
	if err != nil {
		return err
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		return err
	}
	config["dns"] = map[string]any{
		"servers": []any{map[string]any{
			"type":        "udp",
			"tag":         "probe-local",
			"server":      host,
			"server_port": port,
		}},
	}
	return nil
}
