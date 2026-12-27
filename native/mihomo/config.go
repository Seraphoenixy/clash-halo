// Package mihomo compiles the persisted Halo document for both platforms.
// Only fields explicitly mapped here reach the privileged Windows service.
package mihomo

import (
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"strings"
)

type object = map[string]any

func obj(v any) object { x, _ := v.(object); return x }
func list(v any) []any { x, _ := v.([]any); return x }
func str(v any) string { x, _ := v.(string); return x }
func flag(v any) bool  { x, _ := v.(bool); return x }
func number(v any) int { x, _ := v.(float64); return int(x) }
func put(dst object, key string, value any) {
	if value != nil && value != "" {
		dst[key] = value
	}
}

// Compile maps an Android VPN descriptor when fd > 0. The descriptor never
// comes from the document sent over IPC.
func Compile(raw []byte, fd int) ([]byte, error) {
	var doc object
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	out := object{"mode": "rule", "allow-lan": false, "log-level": "warning", "profile": object{"store-selected": false}}
	switch level := str(obj(doc["log"])["level"]); level {
	case "info", "debug", "error", "silent":
		out["log-level"] = level
	}
	api := obj(obj(doc["experimental"])["clash_api"])
	if addr := str(api["external_controller"]); addr != "" {
		h, p, e := net.SplitHostPort(addr)
		port, _ := strconv.Atoi(p)
		if e != nil || (h != "localhost" && !net.ParseIP(h).IsLoopback()) || port < 1 || port > 65535 {
			return nil, fmt.Errorf("控制接口地址无效")
		}
		out["external-controller"] = addr
		// Desktop connection metadata is needed even without process-based rules.
		if fd == 0 {
			out["find-process-mode"] = "always"
		}
		put(out, "secret", str(api["secret"]))
	}
	for _, v := range list(doc["inbounds"]) {
		in := obj(v)
		switch str(in["type"]) {
		case "tun":
			if in["inet4_address"] != nil || in["inet6_address"] != nil {
				return nil, fmt.Errorf("legacy tun address")
			}
			tun := object{"enable": true, "auto-route": fd == 0 && flag(in["auto_route"]), "auto-detect-interface": fd == 0, "strict-route": fd == 0 && flag(in["strict_route"]), "dns-hijack": []string{"any:53", "tcp://any:53"}}
			put(tun, "stack", str(in["stack"]))
			if mtu := number(in["mtu"]); mtu > 0 {
				tun["mtu"] = mtu
			}
			if fd > 0 {
				tun["file-descriptor"] = fd
			} else {
				put(tun, "device", str(in["interface_name"]))
			}
			for _, a := range list(in["address"]) {
				if strings.Contains(str(a), ":") {
					tun["inet6-address"] = []string{str(a)}
				}
			}
			out["tun"] = tun
		case "mixed", "http", "socks":
			port := number(in["listen_port"])
			if port < 1 || port > 65535 {
				return nil, fmt.Errorf("入站端口无效")
			}
			key := map[string]string{"mixed": "mixed-port", "http": "port", "socks": "socks-port"}[str(in["type"])]
			if out[key] != nil {
				return nil, fmt.Errorf("重复入站 %s", key)
			}
			out[key] = port
			var users []string
			for _, u := range list(in["users"]) {
				users = append(users, str(obj(u)["username"])+":"+str(obj(u)["password"]))
			}
			if len(users) > 0 {
				out["authentication"] = users
			}
		default:
			return nil, fmt.Errorf("不支持的入站类型 %q", str(in["type"]))
		}
	}
	if fd > 0 && out["tun"] == nil {
		return nil, fmt.Errorf("缺少 VPN 入站")
	}
	var proxies []object
	tags := map[string]string{"direct": "DIRECT", "block": "REJECT"}
	first := ""
	for _, v := range list(doc["outbounds"]) {
		node := obj(v)
		tag := str(node["tag"])
		if tag == "" || strings.ContainsAny(tag, ",\n\r") {
			return nil, fmt.Errorf("出站名称无效")
		}
		if first == "" {
			first = tag
		}
		if nic := str(node["bind_interface"]); nic != "" {
			out["interface-name"] = nic
		}
		switch str(node["type"]) {
		case "direct":
			tags[tag] = "DIRECT"
		case "block":
			tags[tag] = "REJECT"
		default:
			p, err := proxy(node)
			if err != nil {
				return nil, err
			}
			proxies = append(proxies, p)
			tags[tag] = tag
		}
	}
	if first == "" {
		return nil, fmt.Errorf("配置缺少出站")
	}
	if len(proxies) > 0 {
		out["proxies"] = proxies
	}
	route := obj(doc["route"])
	if err := routing(out, route, tags, first); err != nil {
		return nil, err
	}
	if err := dnsConfig(out, obj(doc["dns"]), tags); err != nil {
		return nil, err
	}
	return json.Marshal(out)
}

func proxy(n object) (object, error) {
	kind := str(n["type"])
	p := object{"name": str(n["tag"]), "type": kind, "server": str(n["server"]), "port": number(n["server_port"]), "udp": true}
	if p["server"] == "" || p["port"] == 0 {
		return nil, fmt.Errorf("节点缺少服务器或端口")
	}
	for _, key := range []string{"username", "password", "uuid", "flow"} {
		put(p, key, str(n[key]))
	}
	tls := obj(n["tls"])
	sni := str(tls["server_name"])
	switch kind {
	case "naive":
		p["protocol"] = "https"
		if flag(n["quic"]) {
			p["protocol"] = "quic"
		}
		p["udp"] = flag(n["udp_over_tcp"])
		p["udp-over-tcp"] = p["udp"]
		p["udp-over-tcp-version"] = 2
		if ca := str(tls["certificate"]); ca != "" {
			if !strings.HasPrefix(strings.TrimSpace(ca), "-----BEGIN CERTIFICATE-----") {
				return nil, fmt.Errorf("Naive CA 必须是 PEM 证书")
			}
			p["ca"] = ca
		}
	case "socks":
		p["type"] = "socks5"
	case "http":
		delete(p, "udp")
	case "shadowsocks":
		p["type"] = "ss"
		p["cipher"] = str(n["method"])
	case "vmess":
		p["alterId"] = number(n["alter_id"])
		p["cipher"] = "auto"
		put(p, "cipher", str(n["security"]))
	case "vless", "anytls", "trojan", "tuic":
	case "hysteria2":
		obfs := obj(n["obfs"])
		put(p, "obfs", str(obfs["type"]))
		put(p, "obfs-password", str(obfs["password"]))
	default:
		return nil, fmt.Errorf("不支持的出站类型 %q", kind)
	}
	if kind == "vmess" || kind == "vless" {
		put(p, "servername", sni)
	} else {
		put(p, "sni", sni)
	}
	if flag(tls["enabled"]) {
		p["tls"] = true
	}
	if flag(tls["insecure"]) {
		p["skip-cert-verify"] = true
	}
	if alpn := list(tls["alpn"]); len(alpn) > 0 {
		p["alpn"] = alpn
	}
	put(p, "client-fingerprint", str(obj(tls["utls"])["fingerprint"]))
	if r := obj(tls["reality"]); flag(r["enabled"]) {
		p["reality-opts"] = object{"public-key": str(r["public_key"]), "short-id": str(r["short_id"])}
		if p["client-fingerprint"] == nil {
			p["client-fingerprint"] = "chrome"
		}
	}
	tr := obj(n["transport"])
	switch network := str(tr["type"]); network {
	case "", "tcp":
	case "ws", "httpupgrade":
		opts := object{}
		put(opts, "path", str(tr["path"]))
		host := str(obj(tr["headers"])["Host"])
		if network == "httpupgrade" {
			opts["v2ray-http-upgrade"] = true
			host = str(tr["host"])
		}
		if host != "" {
			opts["headers"] = object{"Host": host}
		}
		if ed := number(tr["max_early_data"]); ed > 0 {
			opts["max-early-data"] = ed
		}
		p["network"] = "ws"
		p["ws-opts"] = opts
	case "grpc":
		p["network"] = "grpc"
		p["grpc-opts"] = object{"grpc-service-name": str(tr["service_name"])}
	case "http":
		opts := object{}
		if path := str(tr["path"]); path != "" {
			opts["path"] = []string{path}
		}
		if hosts := list(tr["host"]); len(hosts) > 0 {
			opts["headers"] = object{"Host": hosts}
		}
		p["network"] = "http"
		p["http-opts"] = opts
	default:
		return nil, fmt.Errorf("不支持的传输类型 %q", network)
	}
	return p, nil
}
