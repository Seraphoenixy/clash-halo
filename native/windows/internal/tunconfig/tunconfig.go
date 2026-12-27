// Package tunconfig injects one TUN inbound into the host document.
// The shared Mihomo compiler translates the result for the Windows service.
package tunconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"clash-halo/mihomo"
)

// Supported TUN stacks. Anything else is rejected at option
// validation instead of at core start-up.
const (
	StackSystem = "system"
	StackGvisor = "gvisor"
	StackMixed  = "mixed"
)

// Bounds and fixed values of the injected inbound.
const (
	// TunTag is the tag of the tun inbound this package writes. A fixed tag
	// keeps the injected inbound recognisable and lets route rules refer to it.
	TunTag = "tun-in"

	// MinMTU and MaxMTU bound the MTU when it is written at all. Below 1280 the
	// tunnel cannot carry IPv6, and above 65535 the core rejects the value.
	MinMTU = 1280
	// MaxMTU is the largest MTU Mihomo accepts.
	MaxMTU = 65535

	// MaxAdapterNameBytes bounds the adapter name. The name travels through
	// IPC and the UI and is handed to Windows, so a far smaller practical
	// limit than the documented maximum is enforced here.
	MaxAdapterNameBytes = 64
)

// Sentinel errors, so callers can classify a rejection without matching text.
var (
	// ErrInvalidAdapterName rejects a missing or Windows-illegal adapter name.
	ErrInvalidAdapterName = errors.New("TUN 网卡名称无效")
	// ErrInvalidStack rejects a stack Mihomo does not implement.
	ErrInvalidStack = errors.New("TUN 协议栈无效")
	// ErrInvalidMTU rejects an MTU outside what Mihomo accepts.
	ErrInvalidMTU = errors.New("TUN MTU 无效")
	// ErrInvalidAddress rejects an address that is not a CIDR prefix.
	ErrInvalidAddress = errors.New("TUN 地址无效")
	// ErrInvalidConfig rejects a config document this package cannot rewrite.
	ErrInvalidConfig = errors.New("tunconfig: invalid config")
)

// Options describes the tun inbound to inject.
type Options struct {
	// AdapterName is the Windows adapter name (Mihomo interface_name).
	AdapterName string
	// Stack is one of StackSystem, StackGvisor or StackMixed.
	Stack string
	// Address records the IPv4 prefix in the host document.
	Address string
	// Address6 is the IPv6 CIDR prefix. It must stay non-empty while
	// StrictRoute is enabled: sing-tun's Windows backend adds a WFP "block
	// ipv6" filter when the TUN has no IPv6 address, which also makes ::1
	// unreachable and breaks localhost-only development servers.
	Address6 string
	// MTU is written only when non-zero.
	MTU int
	// AutoRoute lets Mihomo install the routes for the tunnel.
	AutoRoute bool
	// StrictRoute additionally prevents traffic from bypassing the tunnel.
	StrictRoute bool
}

// DefaultOptions matches tests/fixtures/halo/tun_inbound.json.
func DefaultOptions() Options {
	return Options{
		AdapterName: "clash-halo",
		Stack:       StackMixed,
		Address:     mihomo.FakeIPBase + "/30",
		Address6:    "fdfe:dcba:9876::1/126",
		MTU:         9000,
		AutoRoute:   true,
		StrictRoute: true,
	}
}

// wireTunInbound uses the address array expected by the shared compiler.
type wireTunInbound struct {
	Type          string   `json:"type"`
	Tag           string   `json:"tag"`
	InterfaceName string   `json:"interface_name"`
	Address       []string `json:"address"`
	MTU           int      `json:"mtu,omitempty"`
	AutoRoute     bool     `json:"auto_route"`
	StrictRoute   bool     `json:"strict_route"`
	Stack         string   `json:"stack"`
}

// inbound renders opts as the inbound object that is written into the config.
// Surrounding whitespace is trimmed so a value pasted into the UI cannot make
// the core fail on a name that merely looks different.
func (opts Options) inbound() wireTunInbound {
	addresses := []string{strings.TrimSpace(opts.Address)}
	if address6 := strings.TrimSpace(opts.Address6); address6 != "" {
		addresses = append(addresses, address6)
	}
	return wireTunInbound{
		Type:          "tun",
		Tag:           TunTag,
		InterfaceName: strings.TrimSpace(opts.AdapterName),
		Address:       addresses,
		MTU:           opts.MTU,
		AutoRoute:     opts.AutoRoute,
		StrictRoute:   opts.StrictRoute,
		Stack:         opts.Stack,
	}
}

// Validate checks Options against what the compiler accepts and what
// Windows allows as an adapter name. It never touches the config document.
func Validate(opts Options) error {
	if err := validateAdapterName(opts.AdapterName); err != nil {
		return err
	}
	switch opts.Stack {
	case StackSystem, StackGvisor, StackMixed:
	default:
		return fmt.Errorf("%w: %q（仅支持 %s、%s、%s）",
			ErrInvalidStack, opts.Stack, StackSystem, StackGvisor, StackMixed)
	}
	if opts.MTU != 0 && (opts.MTU < MinMTU || opts.MTU > MaxMTU) {
		return fmt.Errorf("%w: %d（0 表示不写入该字段，否则须为 %d..%d）",
			ErrInvalidMTU, opts.MTU, MinMTU, MaxMTU)
	}
	if err := validateTunAddress(opts.Address, false); err != nil {
		return err
	}
	if err := validateTunAddress(opts.Address6, true); err != nil {
		return err
	}
	return nil
}

func validateTunAddress(raw string, ipv6 bool) error {
	address := strings.TrimSpace(raw)
	ip, _, err := net.ParseCIDR(address)
	if err != nil {
		return fmt.Errorf("%w: %q 不是合法的 CIDR 前缀", ErrInvalidAddress, raw)
	}
	if ipv6 && ip.To4() != nil {
		return fmt.Errorf("%w: %q 不是 IPv6 地址", ErrInvalidAddress, raw)
	}
	if !ipv6 && ip.To4() == nil {
		return fmt.Errorf("%w: %q 不是 IPv4 地址", ErrInvalidAddress, raw)
	}
	return nil
}

// validateAdapterName applies the Windows name rules without requiring the
// rest of Options.
func validateAdapterName(raw string) error {
	name := strings.TrimSpace(raw)
	if name == "" {
		return fmt.Errorf("%w: 不能为空", ErrInvalidAdapterName)
	}
	if len(name) > MaxAdapterNameBytes {
		return fmt.Errorf("%w: %q 为 %d 字节，最多 %d 字节",
			ErrInvalidAdapterName, name, len(name), MaxAdapterNameBytes)
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return fmt.Errorf("%w: %q 含有控制字符 %q", ErrInvalidAdapterName, name, r)
		}
		if strings.ContainsRune(`\/:*?"<>|`, r) {
			return fmt.Errorf("%w: %q 含有非法字符 %q", ErrInvalidAdapterName, name, r)
		}
	}
	return nil
}

// SetAdapterName rewrites the interface_name of the first tun inbound.
//
// The service uses this to retry a TUN start with a fresh adapter name when a
// killed core left a registration that cannot be opened. It edits exactly one
// field and preserves every other key.
func SetAdapterName(raw []byte, name string) ([]byte, error) {
	if err := validateAdapterName(name); err != nil {
		return nil, err
	}
	obj, err := decodeObject(raw)
	if err != nil {
		return nil, err
	}
	list, err := decodeInbounds(obj)
	if err != nil {
		return nil, err
	}
	renamed := false
	for i, in := range list {
		if inboundType(in) != "tun" {
			continue
		}
		var entry map[string]json.RawMessage
		if err := json.Unmarshal(in, &entry); err != nil {
			return nil, fmt.Errorf("%w: tun inbound is not an object", ErrInvalidConfig)
		}
		entry["interface_name"], _ = json.Marshal(strings.TrimSpace(name))
		list[i], err = json.Marshal(entry)
		if err != nil {
			return nil, fmt.Errorf("tunconfig: marshal tun inbound: %w", err)
		}
		renamed = true
		break
	}
	if !renamed {
		return nil, fmt.Errorf("%w: no tun inbound", ErrInvalidConfig)
	}
	obj["inbounds"], err = json.Marshal(list)
	if err != nil {
		return nil, fmt.Errorf("tunconfig: marshal inbounds: %w", err)
	}
	return json.Marshal(obj)
}

// AdapterName returns the interface_name of the tun inbound, or "" if none.
//
// The first tun inbound wins, which matches Inject's "replace in place"
// behaviour: whatever that returns is what the service will report back.
func AdapterName(raw []byte) (string, error) {
	obj, err := decodeObject(raw)
	if err != nil {
		return "", err
	}
	list, err := decodeInbounds(obj)
	if err != nil {
		return "", err
	}
	for _, in := range list {
		var view struct {
			Type          string `json:"type"`
			InterfaceName string `json:"interface_name"`
		}
		if err := json.Unmarshal(in, &view); err != nil {
			continue
		}
		if view.Type == "tun" {
			return view.InterfaceName, nil
		}
	}
	return "", nil
}

// Inject replaces any existing TUN inbounds with a single one and normalizes
// older DoH endpoints. The compiler derives interface detection from the TUN
// inbound. Route options in saved configurations are left intact.
func Inject(raw []byte, opts Options) ([]byte, error) {
	if err := Validate(opts); err != nil {
		return nil, err
	}
	obj, err := decodeObject(raw)
	if err != nil {
		return nil, err
	}
	list, err := decodeInbounds(obj)
	if err != nil {
		return nil, err
	}
	encodedInbound, err := json.Marshal(opts.inbound())
	if err != nil {
		return nil, fmt.Errorf("tunconfig: marshal tun inbound: %w", err)
	}

	// A fresh slice every time: appending to or overwriting the slice decoded
	// from raw would write into the caller's backing array.
	next := make([]json.RawMessage, 0, len(list)+1)
	replaced := false
	for _, in := range list {
		if inboundType(in) == "tun" {
			if !replaced {
				next = append(next, json.RawMessage(encodedInbound))
				replaced = true
			}
			// Any further tun inbound is dropped: two of them is a config the
			// core cannot use, and the caller's contract is "exactly one".
			continue
		}
		next = append(next, in)
	}
	if !replaced {
		next = append(next, json.RawMessage(encodedInbound))
	}
	encodedInbounds, err := json.Marshal(next)
	if err != nil {
		return nil, fmt.Errorf("tunconfig: marshal inbounds: %w", err)
	}
	obj["inbounds"] = encodedInbounds

	if raw, ok := obj["route"]; ok {
		var route map[string]json.RawMessage
		if err := json.Unmarshal(raw, &route); err != nil {
			return nil, fmt.Errorf("%w: route must be an object: %v", ErrInvalidConfig, err)
		}
	}
	repairDoHEndpoints(obj)

	return json.Marshal(obj)
}

// A saved DoH URL can include a custom port and path. Split them before
// passing the endpoint to the shared compiler.
func repairDoHEndpoints(obj map[string]json.RawMessage) {
	var dns map[string]json.RawMessage
	if json.Unmarshal(obj["dns"], &dns) != nil {
		return
	}
	var servers []json.RawMessage
	if json.Unmarshal(dns["servers"], &servers) != nil {
		return
	}
	changed := false
	for i, raw := range servers {
		var entry map[string]json.RawMessage
		if json.Unmarshal(raw, &entry) != nil {
			continue
		}
		var kind, address string
		if json.Unmarshal(entry["type"], &kind) != nil || kind != "https" ||
			json.Unmarshal(entry["server"], &address) != nil {
			continue
		}
		endpoint, err := url.Parse(address)
		if err != nil || endpoint.Scheme != "https" || endpoint.Hostname() == "" {
			continue
		}
		if port := endpoint.Port(); port != "" && entry["server_port"] == nil {
			value, err := strconv.ParseUint(port, 10, 16)
			if err != nil || value == 0 {
				continue
			}
			entry["server_port"], _ = json.Marshal(value)
		}
		if endpoint.Path != "" && entry["path"] == nil {
			entry["path"], _ = json.Marshal(endpoint.Path)
		}
		entry["server"], _ = json.Marshal(endpoint.Hostname())
		servers[i], _ = json.Marshal(entry)
		changed = true
	}
	if changed {
		dns["servers"], _ = json.Marshal(servers)
		obj["dns"], _ = json.Marshal(dns)
	}
}

func decodeObject(raw []byte) (map[string]json.RawMessage, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, fmt.Errorf("%w: document is empty", ErrInvalidConfig)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	// JSON "null" unmarshals into a nil map without error.
	if obj == nil {
		return nil, fmt.Errorf("%w: root must be a JSON object", ErrInvalidConfig)
	}
	return obj, nil
}

// decodeInbounds returns the raw inbounds array, or nil when the config has
// none. A null inbounds value is treated as "none" rather than as an error: it
// is what a hand-edited or generated config can contain.
func decodeInbounds(obj map[string]json.RawMessage) ([]json.RawMessage, error) {
	raw, ok := obj["inbounds"]
	if !ok || isNull(raw) {
		return nil, nil
	}
	var list []json.RawMessage
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("%w: inbounds must be an array: %v", ErrInvalidConfig, err)
	}
	return list, nil
}

func inboundType(raw json.RawMessage) string {
	var view struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(raw, &view); err != nil {
		return ""
	}
	return view.Type
}

// isNull reports whether a raw JSON value is the literal null.
func isNull(raw json.RawMessage) bool {
	return string(bytes.TrimSpace(raw)) == "null"
}
