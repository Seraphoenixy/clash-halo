use crate::storage::{decode, num, s, yes};
use anyhow::{bail, ensure, Context, Result};
use base64::{engine::general_purpose::STANDARD, Engine};
use percent_encoding::{percent_decode_str, utf8_percent_encode, NON_ALPHANUMERIC};
use serde_json::{json, Value as V};
use url::Url;

fn pct(v: &str) -> String {
    percent_decode_str(v).decode_utf8_lossy().into_owned()
}
fn encode(v: &str) -> String {
    utf8_percent_encode(v, NON_ALPHANUMERIC).to_string()
}
fn un64(raw: &str) -> Result<String> {
    let mut b = raw
        .split_whitespace()
        .collect::<String>()
        .replace('-', "+")
        .replace('_', "/");
    while b.len() % 4 != 0 {
        b.push('=')
    }
    Ok(String::from_utf8(STANDARD.decode(b)?)?)
}
fn text(v: &V) -> String {
    if v.is_number() {
        v.to_string()
    } else {
        s(v).into()
    }
}
fn pick(v: &V, keys: &[&str]) -> String {
    keys.iter()
        .map(|k| text(&v[k]))
        .find(|s| !s.is_empty())
        .unwrap_or_default()
}
fn add(obj: &mut V, key: &str, val: String) {
    if !val.is_empty() {
        obj[key] = json!(val)
    }
}
fn object(v: &V) -> V {
    if v.is_string() {
        decode(s(v))
    } else {
        v.clone()
    }
}
pub fn quic(n: &V) -> bool {
    yes(&n["extras"]["naiveQuic"]) || yes(&n["extras"]["v2rayn"]["naiveQuic"])
}
pub fn fingerprint(n: &V) -> String {
    let sec = &n["secrets"];
    let tr = &n["transport"];
    let tls = &n["tls"];
    let parts = [
        "uuid", "password", "method", "username", "alterId", "flow", "security",
    ]
    .map(|k| text(&sec[k]))
    .join("\x01");
    let alpn = tls["alpn"]
        .as_array()
        .map(|a| a.iter().map(s).collect::<Vec<_>>().join(","))
        .unwrap_or_default();
    let headers = tr["headers"]
        .as_object()
        .map(|m| {
            m.iter()
                .map(|(k, v)| format!("{k}={}", s(v)))
                .collect::<Vec<_>>()
                .join("&")
        })
        .unwrap_or_default();
    let secure = [
        s(&tls["kind"]),
        s(&tls["serverName"]),
        if yes(&tls["insecure"]) { "1" } else { "0" },
        &alpn,
        s(&tls["fingerprint"]),
        s(&tls["realityPublicKey"]),
        s(&tls["certificatePem"]),
        s(&tls["realityShortId"]),
    ]
    .join("\x01");
    let identity = [
        s(&n["protocol"]),
        &s(&n["server"]).trim().to_lowercase(),
        &text(&n["port"]),
        &parts,
        s(&tr["kind"]),
        s(&tr["path"]),
        s(&tr["host"]),
        s(&tr["serviceName"]),
        &headers,
        &text(&tr["earlyData"]),
        &secure,
        if quic(n) { "quic" } else { "" },
    ]
    .join("\x02");
    let (mut hi, mut lo, mut small) = (0xcbf29ce4u32, 0x84222325u32, 0x811c9dc5u32);
    for u in identity.encode_utf16() {
        let x = ((lo ^ (u as u32)) as u64) * 435;
        lo = x as u32;
        hi = hi
            .wrapping_mul(435)
            .wrapping_add((x >> 32) as u32)
            .wrapping_add(lo.rotate_left(8));
        small = (small ^ u as u32).wrapping_mul(16777619)
    }
    format!("{}_{}", (((hi as u64) << 32) | lo as u64) as i64, small)
}

pub fn identify(mut n: V) -> Result<V> {
    let kind = s(&n["protocol"]);
    let host = s(&n["server"]);
    ensure!(
        !host.trim().is_empty()
            && !host.contains(char::is_whitespace)
            && (1..=65535).contains(&num(&n["port"])),
        "服务器或端口无效"
    );
    let need: &[&str] = match kind {
        "vmess" | "vless" => &["uuid"],
        "tuic" => &["uuid", "password"],
        "shadowsocks" => &["method", "password"],
        "http" | "socks" => &[],
        "trojan" | "hysteria2" | "naive" | "anytls" => &["password"],
        _ => bail!("不支持的节点类型"),
    };
    for k in need {
        ensure!(!s(&n["secrets"][*k]).is_empty(), "节点缺少 {k}")
    }
    if s(&n["name"]).trim().is_empty() {
        n["name"] = json!(format!("{host}:{}", num(&n["port"])))
    }
    let fp = fingerprint(&n);
    n["id"] = json!(format!("n_{fp}"));
    n["fingerprint"] = json!(fp);
    Ok(n)
}

fn normalize(x: &V) -> Result<V> {
    if x["secrets"].is_object() {
        return identify(x.clone());
    }
    let mut proto = pick(x, &["type", "scheme", "protocol"]);
    let v2 = x["ConfigType"].is_number() || x["ConfigType"].is_string();
    if v2 {
        proto = match num(&x["ConfigType"]) {
            1 => "vmess",
            3 => "ss",
            4 => "socks",
            5 => "vless",
            6 => "trojan",
            7 => "hysteria2",
            8 => "tuic",
            10 => "http",
            11 => "anytls",
            12 => "naive",
            _ => "",
        }
        .to_string()
    }
    let protocol = match proto.as_str() {
        "ss" => "shadowsocks",
        "hy2" => "hysteria2",
        "socks5" => "socks",
        "https" => "http",
        "naive+https" | "naive+quic" => "naive",
        other => other,
    };
    let host = pick(x, &["server", "Address", "add"]);
    let port = num(&x["port"])
        .max(num(&x["server_port"]))
        .max(num(&x["Port"]));
    let mut sec = json!({});
    for (key, keys) in [
        ("username", vec!["username", "Username", "user"]),
        ("password", vec!["password", "Password", "auth"]),
        ("uuid", vec!["uuid", "id", "Id"]),
        ("method", vec!["method", "cipher", "Security"]),
        ("flow", vec!["flow", "Flow"]),
        ("security", vec!["scy"]),
    ] {
        add(&mut sec, key, pick(x, &keys))
    }
    if matches!(protocol, "vmess" | "vless") {
        if sec["uuid"].is_null() {
            sec["uuid"] = sec["password"].clone()
        }
        sec.as_object_mut().unwrap().remove("password");
        if protocol == "vmess" && x["cipher"].is_string() {
            sec["security"] = x["cipher"].clone()
        }
    }
    for k in ["alterId", "alter_id", "aid", "AlterId"] {
        if !x[k].is_null() {
            sec["alterId"] = json!(num(&x[k]));
            break;
        }
    }
    let tran = &x["transport"];
    let ext = object(&x["TransportExtra"]);
    let pe = object(&x["ProtoExtra"]);
    let mut nt = pick(x, &["network", "Network", "net"]);
    if tran["type"].is_string() {
        nt = text(&tran["type"])
    }
    if x["ws-opts"]["v2ray-http-upgrade"] == true {
        nt = "httpupgrade".into()
    }
    if nt.is_empty() || nt == "raw" || nt == "h2" {
        nt = if nt == "h2" { "http" } else { "tcp" }.into()
    }
    ensure!(
        matches!(nt.as_str(), "tcp" | "ws" | "grpc" | "http" | "httpupgrade"),
        "不支持的传输"
    );
    let mut tr = json!({"kind":nt});
    let first = |list: Vec<String>| list.into_iter().find(|s| !s.is_empty()).unwrap_or_default();
    let path = first(vec![
        pick(x, &["Path", "path"]),
        text(&x["ws-opts"]["path"]),
        text(&x["http-opts"]["path"][0]),
        text(&tran["path"]),
        pick(&ext, &["Path", "path"]),
    ]);
    let h = first(vec![
        pick(x, &["RequestHost", "host"]),
        text(&x["ws-opts"]["headers"]["Host"]),
        text(&x["http-opts"]["headers"]["Host"][0]),
        text(&tran["headers"]["Host"]),
        text(&tran["host"][0]),
        text(&tran["host"]),
        pick(&ext, &["Host", "host", "RequestHost"]),
    ]);
    add(&mut tr, "path", path.clone());
    add(&mut tr, "host", h);
    let service = first(vec![
        pick(x, &["serviceName", "service_name"]),
        text(&x["grpc-opts"]["grpc-service-name"]),
        text(&tran["service_name"]),
        if nt == "grpc" || v2 {
            path
        } else {
            String::new()
        },
    ]);
    add(&mut tr, "serviceName", service);
    let tls = &x["tls"];
    let real = first(vec![
        text(&x["reality-opts"]["public-key"]),
        text(&tls["reality"]["public_key"]),
        pick(x, &["pbk", "PublicKey"]),
    ]);
    let secure = yes(tls)
        || tls["enabled"] == true
        || x["security"] == "tls"
        || x["StreamSecurity"] == "tls"
        || tls == "tls"
        || proto == "https"
        || matches!(
            protocol,
            "trojan" | "naive" | "tuic" | "anytls" | "hysteria2"
        );
    let mut t = json!({"kind":if !real.is_empty(){"reality"}else if secure{"tls"}else{"none"},"insecure":yes(&x["skip-cert-verify"])||yes(&x["AllowInsecure"])||yes(&x["insecure"])||yes(&x["allowInsecure"])||yes(&tls["insecure"])});
    add(
        &mut t,
        "serverName",
        first(vec![
            pick(x, &["sni", "servername", "Sni", "peer"]),
            text(&tls["server_name"]),
            if v2 { host.clone() } else { String::new() },
        ]),
    );
    add(
        &mut t,
        "certificatePem",
        first(vec![pick(x, &["ca", "Cert"]), text(&tls["certificate"])]),
    );
    add(
        &mut t,
        "fingerprint",
        first(vec![
            pick(x, &["fp", "client-fingerprint", "Fingerprint"]),
            text(&tls["utls"]["fingerprint"]),
        ]),
    );
    add(&mut t, "realityPublicKey", real);
    add(
        &mut t,
        "realityShortId",
        first(vec![
            pick(x, &["sid", "ShortId"]),
            text(&x["reality-opts"]["short-id"]),
            text(&tls["reality"]["short_id"]),
        ]),
    );
    for a in [&x["alpn"], &x["Alpn"], &tls["alpn"]] {
        if a.is_array() {
            t["alpn"] = a.clone();
            break;
        }
        if !s(a).is_empty() {
            t["alpn"] = json!(s(a).split(',').collect::<Vec<_>>());
            break;
        }
    }
    let mut extras = json!({});
    if proto == "naive+quic" || x["protocol"] == "quic" || yes(&x["quic"]) || yes(&pe["NaiveQuic"])
    {
        extras["v2rayn"] = json!({"naiveQuic":true})
    }
    if protocol == "hysteria2" {
        add(
            &mut extras,
            "obfs",
            first(vec![text(&x["obfs"]), text(&x["obfs"]["type"])]),
        );
        add(
            &mut extras,
            "obfsPassword",
            first(vec![
                text(&x["obfs-password"]),
                text(&x["obfs"]["password"]),
            ]),
        )
    }
    identify(
        json!({"name":pick(x,&["name","ps","tag","Remarks"]),"server":host,"port":port,"protocol":protocol,"secrets":sec,"tls":t,"transport":tr,"extras":extras}),
    )
}

fn link(line: &str) -> Result<V> {
    let (scheme, body) = line.split_once("://").context("分享链接无效")?;
    if scheme == "vmess" && !body.contains('@') {
        let mut v: V = serde_json::from_str(&un64(body.split('#').next().unwrap())?)?;
        v["type"] = json!("vmess");
        return normalize(&v);
    }
    let mut raw = line.replace("&amp;", "&");
    if scheme == "ss" && !body.contains('@') {
        let (p, tag) = body.split_once('#').unwrap_or((body, ""));
        raw = format!("ss://{}#{}", un64(p)?, tag)
    }
    let u = Url::parse(&raw)?;
    let mut o = json!({"server":u.host_str().unwrap_or("").trim_matches(['[',']']),"port":u.port_or_known_default().unwrap_or(443),"name":pct(u.fragment().unwrap_or(""))});
    for (k, v) in u.query_pairs() {
        o[k.as_ref()] = json!(v)
    }
    if o["type"].is_string() {
        o["network"] = o["type"].take();
    }
    o["type"] = json!(scheme);
    let user = pct(u.username());
    let pass = u.password().map(pct).unwrap_or_default();
    match scheme {
        "vmess" | "vless" => o["uuid"] = json!(user),
        "ss" => {
            let combo = if pass.is_empty() {
                un64(&user)?
            } else {
                format!("{user}:{pass}")
            };
            let (m, p) = combo.split_once(':').context("SS 凭据无效")?;
            o["method"] = json!(m);
            o["password"] = json!(p)
        }
        "trojan" | "hy2" | "hysteria2" | "anytls" => {
            o["password"] = json!(if pass.is_empty() {
                user
            } else {
                format!("{user}:{pass}")
            })
        }
        "tuic" => {
            o["uuid"] = json!(user);
            o["password"] = json!(pass)
        }
        _ => {
            o["username"] = json!(user);
            o["password"] = json!(pass)
        }
    }
    normalize(&o)
}
pub fn parse(data: &str) -> Result<(Vec<V>, usize)> {
    let input = data.trim_matches(|c: char| c.is_whitespace() || c == '\u{feff}');
    let decoded = if !input.contains("://") && !input.starts_with(['{', '[']) {
        un64(input).ok()
    } else {
        None
    };
    let raw = decoded.as_deref().unwrap_or(input).trim();
    let mut rows = vec![];
    if raw.starts_with(['[', '{']) || raw.contains("proxies:") {
        let v: V = if raw.starts_with(['[', '{']) {
            serde_json::from_str(raw)?
        } else {
            serde_saphyr::from_str(raw)?
        };
        let items = v.as_array().or_else(|| {
            [
                "proxies",
                "outbounds",
                "Profiles",
                "profiles",
                "nodes",
                "Servers",
                "servers",
            ]
            .iter()
            .find_map(|k| v[k].as_array())
        });
        if let Some(arr) = items {
            for item in arr {
                if !matches!(
                    s(&item["type"]),
                    "direct" | "block" | "dns" | "selector" | "urltest"
                ) {
                    rows.push(normalize(item))
                }
            }
        } else {
            rows.push(normalize(&v))
        }
    } else {
        for line in raw
            .lines()
            .map(str::trim)
            .filter(|l| !l.is_empty() && !l.starts_with('#'))
        {
            rows.push(link(line))
        }
    }
    let total = rows.len();
    let valid: Vec<_> = rows.into_iter().filter_map(Result::ok).collect();
    let bad = total - valid.len();
    Ok((valid, bad))
}

pub fn share(n: &V) -> Result<String> {
    let proto = s(&n["protocol"]);
    let sec = &n["secrets"];
    let tls = &n["tls"];
    let tr = &n["transport"];
    let host = s(&n["server"]);
    let port = num(&n["port"]);
    let name = s(&n["name"]);
    if proto == "vmess" {
        let x = json!({"v":"2","ps":name,"add":host,"port":port,"id":sec["uuid"],"aid":num(&sec["alterId"]),"net":tr["kind"],"path":tr["path"],"host":tr["host"],"tls":tls["kind"],"sni":tls["serverName"],"fp":tls["fingerprint"]});
        return Ok(format!("vmess://{}", STANDARD.encode(x.to_string())));
    }
    if proto == "naive" && tls["certificatePem"].is_string() {
        return Ok(n.to_string());
    }
    let scheme = match proto {
        "shadowsocks" => "ss",
        "naive" if quic(n) => "naive+quic",
        "naive" => "naive+https",
        "http" if tls["kind"] == "tls" => "https",
        p => p,
    };
    let mut u = Url::parse(&format!(
        "{scheme}://{}:{port}",
        if host.contains(':') {
            format!("[{host}]")
        } else {
            host.into()
        }
    ))?;
    let a = match proto {
        "shadowsocks" => STANDARD.encode(format!("{}:{}", s(&sec["method"]), s(&sec["password"]))),
        "vless" | "tuic" => text(&sec["uuid"]),
        "http" | "socks" | "naive" => text(&sec["username"]),
        _ => text(&sec["password"]),
    };
    let auth = if matches!(proto, "http" | "socks" | "naive" | "tuic")
        && !s(&sec["password"]).is_empty()
    {
        format!("{}:{}", encode(&a), encode(s(&sec["password"])))
    } else {
        encode(&a)
    };
    for (k, v) in [
        ("type", &tr["kind"]),
        ("path", &tr["path"]),
        ("host", &tr["host"]),
        ("serviceName", &tr["serviceName"]),
        ("security", &tls["kind"]),
        ("sni", &tls["serverName"]),
        ("fp", &tls["fingerprint"]),
        ("pbk", &tls["realityPublicKey"]),
        ("sid", &tls["realityShortId"]),
        ("flow", &sec["flow"]),
    ] {
        if !s(v).is_empty() {
            u.query_pairs_mut().append_pair(k, s(v));
        }
    }
    if yes(&tls["insecure"]) {
        u.query_pairs_mut().append_pair("insecure", "1");
    }
    u.set_fragment(Some(name));
    let raw = u.to_string();
    Ok(if auth.is_empty() {
        raw
    } else {
        raw.replacen("://", &format!("://{auth}@"), 1)
    })
}
