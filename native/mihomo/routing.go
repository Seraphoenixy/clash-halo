package mihomo

import (
	"fmt"
	"net"
	"strconv"
	"strings"
)

// Mihomo derives its Windows TUN IPv4 address from the fake-IP base,
// including the default base when fake IP is disabled.
const FakeIPBase = "198.18.0.1"

var matchers = []struct{ key, kind string }{
	{"domain", "DOMAIN"}, {"domain_suffix", "DOMAIN-SUFFIX"}, {"domain_keyword", "DOMAIN-KEYWORD"},
	{"ip_cidr", "IP-CIDR"}, {"process_name", "PROCESS-NAME"}, {"process_path", "PROCESS-PATH"}, {"port", "DST-PORT"}, {"rule_set", "RULE-SET"},
}

func routing(out, route object, tags map[string]string, first string) error {
	providers := object{}
	for _, entry := range list(route["rule_set"]) {
		set := obj(entry)
		tag := str(set["tag"])
		var payload []string
		behavior := ""
		for _, raw := range list(set["rules"]) {
			for key, values := range obj(raw) {
				kind := "domain"
				switch key {
				case "ip_cidr":
					kind = "ipcidr"
				case "domain", "domain_suffix":
				default:
					return fmt.Errorf("规则集 %s 不支持 %s", tag, key)
				}
				if behavior != "" && behavior != kind {
					return fmt.Errorf("规则集 %s 类型不一致", tag)
				}
				behavior = kind
				for _, v := range list(values) {
					item := str(v)
					if key == "domain_suffix" {
						item = "+." + strings.TrimPrefix(item, ".")
					}
					payload = append(payload, item)
				}
			}
		}
		if tag == "" || len(payload) == 0 {
			return fmt.Errorf("规则集 %q 为空", tag)
		}
		providers[tag] = object{"type": "inline", "behavior": behavior, "payload": payload}
	}
	if len(providers) > 0 {
		out["rule-providers"] = providers
	}
	var rules []string
	beforeSniff := true
	for _, item := range list(route["rules"]) {
		r := obj(item)
		switch str(r["action"]) {
		case "sniff":
			beforeSniff = false
			out["sniffer"] = object{"enable": true, "sniff": object{"HTTP": object{"ports": []int{80, 8080}}, "TLS": object{"ports": []int{443, 8443}}, "QUIC": object{"ports": []int{443, 8443}}}}
			continue
		case "resolve":
			beforeSniff = false
			continue
		case "hijack-dns":
			continue
		}
		if r["clash_mode"] != nil {
			continue
		}
		action := tags[str(r["outbound"])]
		if r["action"] == "reject" {
			action = "REJECT"
		}
		if action == "" {
			return fmt.Errorf("规则引用未知出站 %q", str(r["outbound"]))
		}
		if flag(r["ip_is_private"]) {
			for _, cidr := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "127.0.0.0/8", "169.254.0.0/16", "::1/128", "fc00::/7", "fe80::/10"} {
				rules = append(rules, "IP-CIDR,"+cidr+","+action+",no-resolve")
			}
			continue
		}
		if r["protocol"] == "dns" {
			rules = append(rules, "DST-PORT,53,"+action)
			continue
		}
		before := len(rules)
		for _, f := range matchers {
			values := list(r[f.key])
			if len(values) == 0 && r[f.key] != nil {
				values = []any{r[f.key]}
			}
			for _, v := range values {
				value := fmt.Sprint(v)
				if value == "" || strings.ContainsAny(value, ",\r\n") {
					return fmt.Errorf("规则值无效 %s", f.key)
				}
				rule := f.kind + "," + value + "," + action
				if f.key == "ip_cidr" && beforeSniff {
					rule += ",no-resolve"
				}
				rules = append(rules, rule)
			}
		}
		if len(rules) == before {
			return fmt.Errorf("无法识别分流规则")
		}
	}
	final := str(route["final"])
	if final == "" {
		final = first
	}
	if tags[final] == "" {
		return fmt.Errorf("默认出站 %q 不存在", final)
	}
	out["rules"] = append(rules, "MATCH,"+tags[final])
	return nil
}

func dnsConfig(out, dns object, tags map[string]string) error {
	local, remote := "", ""
	settings := object{"enable": true, "enhanced-mode": "redir-host"}
	ipv6 := true
	for _, raw := range list(dns["servers"]) {
		s := obj(raw)
		kind := str(s["type"])
		host := str(s["server"])
		if kind == "fakeip" {
			settings["enhanced-mode"] = "fake-ip"
			// Mihomo uses the first address as the interface address, not the network prefix.
			settings["fake-ip-range"] = FakeIPBase + "/15"
			continue
		}
		if port := number(s["server_port"]); port != 0 {
			host = net.JoinHostPort(host, strconv.Itoa(port))
		}
		if kind == "local" {
			host = "system"
		} else if !strings.Contains(host, "://") && kind != "udp" {
			host = kind + "://" + host + str(s["path"])
		}
		if host == "" {
			return fmt.Errorf("DNS 服务器为空")
		}
		if s["tag"] == "remote" {
			remote = host
			if tag := tags[str(s["detour"])]; tag != "" {
				remote += "#" + tag
			}
		} else {
			local = host
		}
	}
	for _, v := range list(dns["rules"]) {
		if number(obj(v)["ip_version"]) == 6 {
			ipv6 = false
		}
	}
	if local == "" {
		local = "https://223.5.5.5/dns-query"
	}
	if remote == "" {
		remote = local
	}
	if dns == nil && out["tun"] == nil {
		return nil
	}
	settings["ipv6"] = ipv6
	settings["nameserver"] = []string{remote}
	settings["proxy-server-nameserver"] = []string{local}
	settings["direct-nameserver"] = []string{local}
	if settings["enhanced-mode"] == "fake-ip" {
		filters := []string{"DOMAIN-SUFFIX,localhost,real-ip", "DOMAIN-SUFFIX,local,real-ip", "DOMAIN-REGEX,^localhost[.],real-ip"}
		if obj(out["rule-providers"])["geosite-private"] != nil {
			filters = append(filters, "RULE-SET,geosite-private,real-ip")
		}
		settings["fake-ip-filter-mode"] = "rule"
		settings["fake-ip-filter"] = append(filters, "MATCH,fake-ip")
	}
	out["ipv6"] = ipv6
	out["dns"] = settings
	return nil
}
