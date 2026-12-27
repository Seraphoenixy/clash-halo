use crate::{config, platform::Platform, storage::*};
use anyhow::{ensure, Context, Result};
use reqwest::blocking::Client;
use rusqlite::Connection;
use serde_json::{json, Value as V};
use std::{io::Read, time::Duration};

fn client(proxy: Option<&str>, timeout: u64) -> Result<Client> {
    let mut b = Client::builder()
        .no_proxy()
        .timeout(Duration::from_secs(timeout))
        .user_agent(concat!("Clash-Halo/", env!("CARGO_PKG_VERSION")));
    if let Some(endpoint) = proxy {
        b = b.proxy(reqwest::Proxy::all(endpoint)?)
    }
    Ok(b.build()?)
}
pub fn refresh(c: &Connection, id: &str, via: Option<bool>) -> Result<V> {
    refresh_with(c, id, via, 30, None)
}
pub fn refresh_with(
    c: &Connection,
    id: &str,
    via: Option<bool>,
    timeout: u64,
    override_url: Option<&str>,
) -> Result<V> {
    let p = profiles(c)?
        .into_iter()
        .find(|p| p["id"] == id && p["kind"] == "remote")
        .context("远程订阅不存在")?;
    let url = url::Url::parse(s(&p["url"]))?;
    ensure!(matches!(url.scheme(), "http" | "https"), "不支持的订阅链接");
    let host = url.host_str().unwrap_or("");
    let use_proxy = via.or(p["useProxy"].as_bool()).unwrap_or_else(|| {
        ["github.com", "githubusercontent.com", "github.io"]
            .iter()
            .any(|d| host == *d || host.ends_with(&format!(".{d}")))
    });
    let local = format!("http://127.0.0.1:{}", get(c, "routing.mixedPort", "7890")?);
    let proxy = override_url
        .or(p["proxyUrl"].as_str())
        .filter(|v| !v.is_empty())
        .unwrap_or(&local);
    let proxy = if proxy.contains("://") {
        proxy.to_owned()
    } else {
        format!("http://{proxy}")
    };
    let work = || -> Result<V> {
        let response = client(use_proxy.then_some(proxy.as_str()), timeout)?
            .get(url)
            .send()
            .map_err(reqwest::Error::without_url)?
            .error_for_status()
            .map_err(reqwest::Error::without_url)?;
        let mut content = String::new();
        response
            .take(16 * 1024 * 1024 + 1)
            .read_to_string(&mut content)?;
        ensure!(content.len() <= 16 * 1024 * 1024, "订阅超过 16 MB");
        let mut result = import(c, &content, id, true)?;
        result["channel"] = json!(if use_proxy { "代理" } else { "直连" });
        Ok(result)
    };
    let result = work();
    if let Err(e) = &result {
        c.execute(
            "UPDATE subscriptions SET last_error=? WHERE id=?",
            rusqlite::params![e.to_string(), id],
        )?;
    }
    result
}
pub fn udp_transport(n: &V) -> bool {
    crate::import::quic(n)
        || matches!(s(&n["protocol"]), "tuic" | "hysteria2")
        || matches!(
            s(&n["extras"]["network"]).to_ascii_lowercase().as_str(),
            "udp" | "quic" | "kcp"
        )
}

pub fn speed(app: &Platform, c: &Connection, p: &V) -> Result<V> {
    let ids = p["ids"].as_array().context("请选择测试节点")?;
    ensure!(!ids.is_empty(), "请选择测试节点");
    let metric = s(&p["metric"]);
    ensure!(
        matches!(
            metric,
            "tcp" | "udp" | "reachability" | "proxy_latency" | "download"
        ),
        "未知测试类型"
    );
    let mut r = config::routing(&settings(c)?);
    r["mode"] = json!("global");
    r["clashApiEnabled"] = json!(false);
    let mut endpoints = vec![];
    let mut configs = vec![];
    for id in ids {
        let n = node(c, s(id))?;
        let server = s(&n["server"]);
        let port = num(&n["port"]);
        endpoints.push(if server.contains(':') {
            format!("[{server}]:{port}")
        } else {
            format!("{server}:{port}")
        });
        if metric == "reachability" && !udp_transport(&n) {
            configs.push(String::new());
        } else if metric != "tcp" {
            configs.push(config::build(&n, &r, cfg!(target_os = "android"), true)?.to_string())
        }
    }
    let task = uuid::Uuid::new_v4().to_string();
    #[cfg(windows)]
    {
        let concurrency = get(c, "speed.concurrency", "8")?
            .parse::<u8>()
            .unwrap_or(8)
            .clamp(1, 32);
        app.call("speedtest.start",json!({"nodeIds":ids,"endpoints":endpoints,"configs":configs,"metric":metric,"taskId":task,"concurrency":concurrency}))
    }
    #[cfg(target_os = "android")]
    {
        use std::net::{TcpStream, ToSocketAddrs};
        use std::sync::atomic::Ordering;
        use std::time::Instant;
        let old = app.call("snapshot.get", json!({}))?;
        let before = config::routing(&settings(c)?);
        {
            let mut state = app.session.lock().unwrap();
            ensure!(!yes(&state["speed"]["running"]), "已有测试任务");
            let mut results = state["speed"]["results"].take();
            if let Some(items) = results.as_array_mut() {
                let ids: std::collections::HashSet<_> = ids.iter().map(s).collect();
                items.retain(|r| {
                    !ids.contains(s(&r["nodeId"]))
                        || if metric == "reachability" {
                            !matches!(s(&r["metric"]), "tcp" | "udp")
                        } else {
                            r["metric"] != metric
                        }
                });
            }
            state["speed"] = json!({"running":true,"metric":metric,"taskId":task,"done":0,"total":ids.len(),"results":results.as_array().cloned().unwrap_or_default()});
        }
        app.cancel.store(false, Ordering::SeqCst);
        let mut switched = false;
        for (i, id) in ids.iter().enumerate() {
            let metric = if metric == "reachability" {
                if configs[i].is_empty() {
                    "tcp"
                } else {
                    "udp"
                }
            } else {
                metric
            };
            if app.cancel.load(Ordering::SeqCst) {
                break;
            }
            let mut probe = || -> Result<V> {
                if metric == "tcp" {
                    let addr = endpoints[i]
                        .to_socket_addrs()?
                        .next()
                        .context("无法解析地址")?;
                    let at = Instant::now();
                    let _socket = TcpStream::connect_timeout(&addr, Duration::from_secs(8))?;
                    return Ok(json!({"latencyMs":at.elapsed().as_millis()}));
                }
                switched = true;
                app.call("node.select", json!({"config":configs[i]}))?;
                let url = if metric == "download" {
                    "https://speed.cloudflare.com/__down?bytes=5000000"
                } else {
                    "https://www.gstatic.com/generate_204"
                };
                let http = client(
                    Some(&format!("http://127.0.0.1:{}", num(&r["mixedPort"]))),
                    if metric == "download" { 25 } else { 8 },
                )?;
                let at = Instant::now();
                let res = http.get(url).send()?.error_for_status()?;
                let latency = at.elapsed().as_millis();
                let mut out = json!({"latencyMs":latency});
                if metric == "download" {
                    let t = Instant::now();
                    let count = std::io::copy(&mut res.take(10 << 20), &mut std::io::sink())?;
                    ensure!(count > 0, "未收到下载数据");
                    out["downloadBps"] =
                        json!((count as f64 / t.elapsed().as_secs_f64().max(0.001)) as u64)
                }
                Ok(out)
            };
            let result = probe();
            if app.cancel.load(Ordering::SeqCst) {
                break;
            }
            let ok = result.is_ok();
            let mut item = result.unwrap_or_else(|e| json!({"errorMsg":e.to_string()}));
            item["nodeId"] = id.clone();
            item["metric"] = json!(metric);
            item["ok"] = json!(ok);
            let mut state = app.session.lock().unwrap();
            state["speed"]["done"] = json!(i + 1);
            let results = state["speed"]["results"].as_array_mut().unwrap();
            results.retain(|r| r["nodeId"] != *id || r["metric"] != metric);
            results.push(item);
        }
        let restore = if !switched {
            Ok(())
        } else if old["coreState"] == "running" {
            app.apply(c, s(&old["activeNodeId"]), &before)
        } else {
            app.call("core.stop", json!({})).map(|_| ())
        };
        app.session.lock().unwrap()["speed"]["running"] = json!(false);
        restore?;
        Ok(V::Null)
    }
}
