use crate::storage::*;
use anyhow::{bail, ensure, Context, Result};
use serde_json::{json, Value as V};
use std::sync::LazyLock;

pub static RULESETS: LazyLock<Vec<V>> =
    LazyLock::new(|| serde_json::from_str(include_str!("rules.json")).expect("内置规则集格式无效"));
pub fn catalog() -> Vec<V> {
    RULESETS
        .iter()
        .map(|r| json!({"tag":r["tag"],"label":r["label"],"count":r["count"]}))
        .collect()
}
fn default_rules() -> V {
    V::Array(RULESETS.iter().map(|r|{
 let tag=s(&r["tag"]);let direct=matches!(tag,"geosite-cn"|"geosite-bilibili"|"geosite-private"|"geoip-private"|"geoip-cn");
 json!({"id":tag,"kind":"rule_set","value":tag,"action":if direct{"direct"}else{"proxy"},"enabled":true})
}).collect())
}
pub fn routing(map: &V) -> V {
    let get = |k: &str, d: &str| map[format!("routing.{k}")].as_str().unwrap_or(d).to_owned();
    let port = |k: &str, d: u16| get(k, "").parse::<u16>().unwrap_or(d);
    let rules = decode(&get("rules", ""));
    let lan = decode(&get("lanCidrs.v1", "[]"));
    json!({"mode":get("mode","rule"),"mixedPort":port("mixedPort",7890),"clashApiPort":port("clashApiPort",9090),"clashApiEnabled":get("clashApiEnabled","1")!="0","dnsEnabled":get("dnsEnabled","1")!="0","dnsServer":get("dnsServer","https://223.5.5.5/dns-query"),"directDns":get("directDns","223.5.5.5"),"ipv6":get("ipv6","0")=="1","fakeIp":get("fakeIp.v1","1")=="1","logLevel":get("logLevel","warn"),"rules":if rules.is_array(){rules}else{default_rules()},"lanCidrs":lan})
}
pub fn save_routing(c: &rusqlite::Connection, r: &V) -> Result<()> {
    validate(r)?;
    let tx = c.unchecked_transaction()?;
    for key in [
        "mode",
        "mixedPort",
        "clashApiEnabled",
        "clashApiPort",
        "dnsEnabled",
        "dnsServer",
        "directDns",
        "fakeIp",
        "ipv6",
        "logLevel",
        "lanCidrs",
        "rules",
    ] {
        let db_key = match key {
            "fakeIp" => "fakeIp.v1",
            "lanCidrs" => "lanCidrs.v1",
            x => x,
        };
        let val = match &r[key] {
            V::String(t) => t.clone(),
            V::Bool(b) => (*b as i32).to_string(),
            V::Null => continue,
            x => x.to_string(),
        };
        set(&tx, &format!("routing.{db_key}"), &val)?
    }
    tx.commit()?;
    Ok(())
}
fn cidr(raw: &str) -> bool {
    raw.split_once('/')
        .and_then(|(addr, p)| {
            Some((
                addr.parse::<std::net::IpAddr>().ok()?,
                p.parse::<u8>().ok()?,
            ))
        })
        .is_some_and(|(ip, len)| len <= if ip.is_ipv4() { 32 } else { 128 })
}
pub fn validate(r: &V) -> Result<()> {
    ensure!(
        matches!(s(&r["mode"]), "rule" | "global" | "direct"),
        "路由模式无效"
    );
    let mixed = num(&r["mixedPort"]);
    let api = num(&r["clashApiPort"]);
    ensure!(
        (1..=65535).contains(&mixed)
            && (!yes(&r["clashApiEnabled"]) || ((1..=65535).contains(&api) && mixed != api)),
        "端口无效或冲突"
    );
    for item in r["lanCidrs"].as_array().context("局域网网段格式无效")? {
        ensure!(cidr(s(item)), "无效的局域网网段")
    }
    for rule in r["rules"].as_array().context("分流规则格式无效")? {
        let value = s(&rule["value"]).trim();
        ensure!(
            !value.is_empty()
                && !value.contains([',', '\n', '\r'])
                && matches!(s(&rule["action"]), "direct" | "proxy"),
            "分流规则值无效"
        );
        match s(&rule["kind"]) {
            "domain" | "domain_suffix" | "domain_keyword" | "process_name" | "process_path" => {}
            "port" => ensure!((1..=65535).contains(&num(&rule["value"])), "目标端口无效"),
            "ip_cidr" => ensure!(cidr(value), "无效的 IP 网段"),
            "rule_set" => ensure!(
                RULESETS.iter().any(|v| v["tag"] == value),
                "内置规则集不存在"
            ),
            _ => bail!("未知分流规则"),
        }
    }
    Ok(())
}
fn resolver(tag: &str, server: &str) -> V {
    let mut v = if let Some(u) = url::Url::parse(server).ok().filter(|v| v.has_host()) {
        json!({"tag":tag,"type":u.scheme(),"server":u.host_str(),"server_port":u.port(),"path":u.path()})
    } else if tag == "local" && server.parse::<std::net::Ipv4Addr>().is_ok() {
        json!({"tag":tag,"type":"https","server":server,"path":"/dns-query"})
    } else {
        json!({"tag":tag,"type":"udp","server":server})
    };
    if tag == "remote" {
        v["detour"] = json!("proxy")
    };
    v
}
pub fn outbound(n: &V) -> Result<V> {
    let proto = s(&n["protocol"]);
    let sec = &n["secrets"];
    let tls = &n["tls"];
    let tr = &n["transport"];
    let ext = &n["extras"];
    let mut p =
        json!({"type":proto,"tag":"proxy","server":n["server"],"server_port":num(&n["port"])});
    let keys: &[&str] = match proto {
        "shadowsocks" => &["password", "method"],
        "vmess" => &["uuid", "security"],
        "vless" => &["uuid", "flow"],
        "tuic" => &["uuid", "password"],
        "trojan" | "anytls" | "hysteria2" => &["password"],
        "naive" | "http" | "socks" => &["username", "password"],
        _ => bail!("不支持该节点协议"),
    };
    for k in keys {
        if !s(&sec[*k]).is_empty() {
            p[*k] = sec[*k].clone()
        }
    }
    if proto == "vmess" {
        p["alter_id"] = json!(num(&sec["alterId"]))
    }
    if proto == "hysteria2" && ext["obfs"].is_string() {
        p["obfs"] = json!({"type":ext["obfs"],"password":ext["obfsPassword"]})
    }
    if proto == "naive" {
        p["udp_over_tcp"] = json!(true);
        p["quic"] = json!(crate::import::quic(n))
    }
    if matches!(s(&tls["kind"]), "tls" | "reality") {
        let mut t = json!({"enabled":true,"server_name":tls["serverName"],"insecure":yes(&tls["insecure"]),"alpn":tls["alpn"],"certificate":tls["certificatePem"]});
        if tls["fingerprint"].is_string() {
            t["utls"] = json!({"fingerprint":tls["fingerprint"]})
        }
        if tls["kind"] == "reality" {
            t["reality"] = json!({"enabled":true,"public_key":tls["realityPublicKey"],"short_id":tls["realityShortId"]})
        }
        p["tls"] = t;
    }
    match s(&tr["kind"]) {
        "" | "tcp" => {}
        "ws" => {
            p["transport"] = json!({"type":"ws","path":tr["path"],"headers":{"Host":tr["host"]},"max_early_data":tr["earlyData"]})
        }
        "grpc" => p["transport"] = json!({"type":"grpc","service_name":tr["serviceName"]}),
        "http" => {
            p["transport"] =
                json!({"type":"http","path":tr["path"],"host":tr["host"].as_str().map(|v|vec![v])})
        }
        "httpupgrade" => {
            p["transport"] = json!({"type":"httpupgrade","path":tr["path"],"host":tr["host"]})
        }
        _ => bail!("节点传输方式不受支持"),
    }
    Ok(p)
}
pub fn build(n: &V, r: &V, tun: bool, probe: bool) -> Result<V> {
    validate(r)?;
    let mut inputs = vec![
        json!({"type":"mixed","tag":"mixed-in","listen":"127.0.0.1","listen_port":num(&r["mixedPort"])}),
    ];
    if tun {
        inputs.push(json!({"type":"tun","tag":"tun-in","interface_name":"clash-halo","address":["172.19.0.1/30","fdfe:dcba:9876::1/126"],"mtu":9000,"auto_route":true,"strict_route":true,"stack":"mixed"}))
    }
    let mode = if probe { "global" } else { s(&r["mode"]) };
    let mut rules = vec![];
    let mut sets = vec![];
    if !probe {
        let local = s(&r["directDns"]);
        let host = url::Url::parse(local)
            .ok()
            .and_then(|u| u.host_str().map(String::from))
            .unwrap_or_else(|| local.to_string());
        if host.parse::<std::net::Ipv4Addr>().is_ok() {
            rules.push(json!({"ip_cidr":[format!("{host}/32")],"outbound":"direct"}))
        }
        if r["lanCidrs"].as_array().is_some_and(|a| !a.is_empty()) {
            rules.push(json!({"ip_cidr":r["lanCidrs"],"outbound":"direct"}))
        }
        if mode == "rule" {
            rules.extend([
                json!({"ip_is_private":true,"outbound":"direct"}),
                json!({"protocol":"dns","outbound":"direct"}),
            ]);
        }
        rules.push(json!({"action":"sniff"}));
    }
    if mode == "rule" {
        let mut used = std::collections::HashSet::new();
        for item in r["rules"]
            .as_array()
            .unwrap()
            .iter()
            .filter(|v| v["enabled"] != false)
        {
            let kind = s(&item["kind"]);
            let value = s(&item["value"]).trim();
            if kind == "rule_set" && used.insert(value) {
                let rs = RULESETS
                    .iter()
                    .find(|x| x["tag"] == value)
                    .context("规则集不存在")?;
                sets.push(json!({"type":"inline","tag":value,"rules":rs["rules"]}));
            }
            let mut row = json!({"outbound":item["action"]});
            row[kind] = if kind == "port" {
                json!([num(&item["value"])])
            } else {
                json!([value])
            };
            rules.push(row)
        }
    }
    let final_tag = if mode == "direct" { "direct" } else { "proxy" };
    let mut doc = json!({"log":{"level":r["logLevel"]},"inbounds":inputs,"outbounds":[outbound(n)?,{"type":"direct","tag":"direct"},{"type":"block","tag":"block"}],"route":{"rules":rules,"rule_set":sets,"final":final_tag}});
    if yes(&r["dnsEnabled"]) && mode != "direct" {
        let mut servers = vec![
            resolver("local", s(&r["directDns"])),
            resolver("remote", s(&r["dnsServer"])),
        ];
        let mut dns_rules = vec![];
        if !yes(&r["ipv6"]) {
            dns_rules.push(json!({"ip_version":6}))
        }
        if yes(&r["fakeIp"]) && !probe {
            servers.push(json!({"type":"fakeip","tag":"fakeip"}))
        }
        doc["dns"] = json!({"servers":servers,"rules":dns_rules});
    }
    if yes(&r["clashApiEnabled"]) && !probe {
        doc["experimental"] = json!({"clash_api":{"external_controller":format!("127.0.0.1:{}",num(&r["clashApiPort"]))}})
    }
    Ok(doc)
}
