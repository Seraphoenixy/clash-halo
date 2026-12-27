package mihomo

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestRetiredHaloFieldsDoNotAffectCompiledConfig(t *testing.T) {
	var legacy object
	if err := json.Unmarshal([]byte(sample), &legacy); err != nil {
		t.Fatal(err)
	}
	api := obj(obj(legacy["experimental"])["clash_api"])
	api["default_mode"] = "rule"
	route := obj(legacy["route"])
	route["auto_detect_interface"] = true
	sniff := object{"action": "sniff", "timeout": "100ms"}
	ip := object{"ip_cidr": []string{"192.0.2.0/24"}, "outbound": "direct"}
	route["rules"] = []object{sniff, {"action": "resolve", "server": "local"}, ip}
	tls := obj(obj(list(legacy["outbounds"])[0])["tls"])
	tls["utls"] = object{"enabled": true, "fingerprint": "chrome"}
	dns := obj(legacy["dns"])
	dns["final"] = "remote"
	dns["rules"] = []object{{"ip_version": 6, "action": "predefined", "rcode": "NOERROR"}}
	before, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	delete(api, "default_mode")
	delete(route, "auto_detect_interface")
	delete(sniff, "timeout")
	route["rules"] = []object{sniff, ip}
	delete(obj(tls["utls"]), "enabled")
	delete(dns, "final")
	delete(obj(list(dns["servers"])[2]), "inet4_range")
	dns["rules"] = []object{{"ip_version": 6}}
	after, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	for _, fd := range []int{0, 37} {
		want := render(t, string(before), fd)
		got := render(t, string(after), fd)
		if !reflect.DeepEqual(got, want) || got["ipv6"] != false || obj(got["sniffer"])["enable"] != true ||
			list(got["rules"])[0] != "IP-CIDR,192.0.2.0/24,DIRECT" || obj(got["tun"])["auto-detect-interface"] != (fd == 0) {
			t.Fatalf("compiled config changed for fd=%d", fd)
		}
	}
}

const sample = `{
 "inbounds":[{"type":"mixed","listen_port":7890},{"type":"tun","interface_name":"halo","auto_route":true,"strict_route":true,"stack":"mixed","mtu":1500}],
 "outbounds":[{"type":"naive","tag":"proxy","server":"example.org","server_port":443,"username":"name","password":"pwd","quic":true,"udp_over_tcp":true,"tls":{"enabled":true,"server_name":"example.org","certificate":"-----BEGIN CERTIFICATE-----\nTEST"}},{"type":"direct","tag":"direct"}],
 "experimental":{"clash_api":{"external_controller":"127.0.0.1:9090","secret":"key"}},
 "dns":{"servers":[{"type":"https","tag":"local","server":"223.5.5.5","path":"/dns-query"},{"type":"https","tag":"remote","server":"1.1.1.1","path":"/dns-query","detour":"proxy"},{"type":"fakeip","inet4_range":"198.18.0.0/15"}]},
 "route":{"rule_set":[{"type":"inline","tag":"domains","rules":[{"domain_suffix":["example.org"]}]}],"rules":[{"rule_set":["domains"],"outbound":"direct"},{"port":[443],"outbound":"proxy"}],"final":"proxy"}
}`

func render(t *testing.T, input string, fd int) object {
	t.Helper()
	b, err := Compile([]byte(input), fd)
	if err != nil {
		t.Fatal(err)
	}
	var doc object
	if err = json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestProcessLookupForDesktopConnections(t *testing.T) {
	if got := render(t, sample, 0)["find-process-mode"]; got != "always" {
		t.Fatalf("desktop process lookup: %v", got)
	}
	if got := render(t, sample, 9)["find-process-mode"]; got != nil {
		t.Fatalf("unexpected Android process lookup: %v", got)
	}
	probe := strings.Replace(sample, "external_controller", "unused", 1)
	if got := render(t, probe, 0)["find-process-mode"]; got != nil {
		t.Fatalf("unexpected probe process lookup: %v", got)
	}
}

func TestNaiveTransportAndTUN(t *testing.T) {
	for _, fd := range []int{0, 37} {
		doc := render(t, sample, fd)
		node := obj(list(doc["proxies"])[0])
		if node["protocol"] != "quic" || node["udp-over-tcp"] != true || node["udp"] != true || node["sni"] != "example.org" || node["ca"] == nil || node["password"] != "pwd" {
			t.Fatal("Naive transport lost")
		}
		tun := obj(doc["tun"])
		if number(tun["file-descriptor"]) != fd || tun["auto-route"] != (fd == 0) || tun["auto-detect-interface"] != (fd == 0) || tun["enable"] != true {
			t.Fatal(tun)
		}
		if doc["secret"] != "key" || doc["external-controller"] != "127.0.0.1:9090" || doc["allow-lan"] != false {
			t.Fatal("controller changed")
		}
	}
	doc := render(t, strings.Replace(sample, `"quic":true`, `"quic":false`, 1), 0)
	if obj(list(doc["proxies"])[0])["protocol"] != "https" {
		t.Fatal("HTTP/2 changed")
	}
}
func TestRoutingAndResolvers(t *testing.T) {
	doc := render(t, sample, 0)
	rules := list(doc["rules"])
	if len(rules) != 3 || rules[0] != "RULE-SET,domains,DIRECT" || rules[1] != "DST-PORT,443,proxy" || rules[2] != "MATCH,proxy" {
		t.Fatal(rules)
	}
	provider := obj(obj(doc["rule-providers"])["domains"])
	if provider["type"] != "inline" || list(provider["payload"])[0] != "+.example.org" {
		t.Fatal(provider)
	}
	dns := obj(doc["dns"])
	if dns["fake-ip-range"] != "198.18.0.1/15" || dns["enhanced-mode"] != "fake-ip" || list(dns["nameserver"])[0] != "https://1.1.1.1/dns-query#proxy" || list(dns["proxy-server-nameserver"])[0] != "https://223.5.5.5/dns-query" {
		t.Fatal(dns)
	}
}
func TestInvalidDocumentRejected(t *testing.T) {
	for _, input := range []string{strings.Replace(sample, "127.0.0.1", "0.0.0.0", 1), strings.Replace(sample, "naive", "unknown", 1), strings.Replace(sample, "domain_suffix", "unknown", 1), strings.Replace(sample, `"final":"proxy"`, `"final":"missing"`, 1)} {
		if _, err := Compile([]byte(input), 0); err == nil {
			t.Fatal("invalid config accepted")
		}
	}
}
