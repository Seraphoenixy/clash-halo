use crate::storage::*;
use anyhow::{bail, ensure, Context, Result};
use serde_json::{json, Value as V};
use std::path::PathBuf;

#[cfg(windows)]
pub fn root() -> Result<PathBuf> {
    if let Some(p) = std::env::var_os("HALO_DATA_DIR") {
        return Ok(PathBuf::from(p));
    }
    if let Some(dir) = std::env::current_exe()?.parent() {
        if dir.join("portable.flag").is_file() {
            return Ok(dir.join("user-data"));
        }
    }
    Ok(
        PathBuf::from(std::env::var_os("LOCALAPPDATA").context("未找到本地数据目录")?)
            .join("clash-halo"),
    )
}
#[cfg(windows)]
pub fn pipe_name(dir: &std::path::Path) -> String {
    let key = dir
        .to_string_lossy()
        .replace('\\', "/")
        .trim_end_matches('/')
        .to_lowercase();
    let hash = key.bytes().fold(14695981039346656037u64, |a, b| {
        (a ^ b as u64).wrapping_mul(1099511628211)
    });
    format!(r"\\.\pipe\clash-halo-host-v1-{hash:x}")
}
#[cfg(windows)]
pub struct Platform {
    pub dir: PathBuf,
    conn: std::sync::Mutex<Option<std::io::BufReader<std::fs::File>>>,
}
#[cfg(windows)]
impl Platform {
    pub fn new() -> Result<Self> {
        Ok(Self {
            dir: root()?,
            conn: Default::default(),
        })
    }
    // A separate reader drains host events even while no page is polling.
    // Normal window closure drops both pipes without stopping the host.
    pub fn watch_exit(&self, handle: tauri::AppHandle) {
        use std::io::{BufRead, BufReader};
        let name = pipe_name(&self.dir);
        std::thread::spawn(move || loop {
            if let Ok(file) = std::fs::OpenOptions::new()
                .read(true)
                .write(true)
                .open(&name)
            {
                for line in BufReader::new(file).lines().map_while(Result::ok) {
                    if decode(&line)["event"] == "host.exiting" {
                        handle.exit(0);
                        return;
                    }
                }
            }
            std::thread::sleep(std::time::Duration::from_millis(650));
        });
    }
    fn connect(&self, launch: bool) -> Result<std::fs::File> {
        use std::{fs::OpenOptions, os::windows::process::CommandExt};
        let name = pipe_name(&self.dir);
        let open = || OpenOptions::new().read(true).write(true).open(&name);
        if let Ok(file) = open() {
            return Ok(file);
        }
        if launch {
            let bin = std::env::current_exe()?
                .parent()
                .context("程序目录无效")?
                .to_owned();
            let host = bin.join("halo-host.exe");
            ensure!(
                host.is_file() && bin.join("mihomo.exe").is_file(),
                "应用目录缺少 halo-host.exe 或 mihomo.exe"
            );
            std::process::Command::new(host)
                .arg("--from-ui")
                .arg("--dir")
                .arg(&self.dir)
                .current_dir(bin)
                .creation_flags(0x08000000)
                .spawn()?;
        }
        for _ in 0..if launch { 70 } else { 3 } {
            std::thread::sleep(std::time::Duration::from_millis(100));
            if let Ok(file) = open() {
                return Ok(file);
            }
        }
        bail!("无法连接后台服务")
    }
    pub fn call(&self, op: &str, p: V) -> Result<V> {
        use std::io::{BufRead, Write};
        let mut guard = self
            .conn
            .lock()
            .map_err(|_| anyhow::anyhow!("管道已关闭"))?;
        let mut stream = match guard.take() {
            Some(reader) => reader,
            None => {
                let mut file = self.connect(op == "boot")?;
                let subscription = json!({"v":1,"id":"requests","action":"event.subscribe","params":{"enabled":false}});
                writeln!(&mut file, "{subscription}")?;
                std::io::BufReader::new(file)
            }
        };
        let id = uuid::Uuid::new_v4().to_string();
        let action = if op == "boot" { "snapshot.get" } else { op };
        let mut data = serde_json::to_vec(&json!({"v":1,"id":id,"action":action,"params":p}))?;
        ensure!(
            data.len() < 8 * 1024 * 1024,
            "请求超出容量，请减少本批节点数"
        );
        data.push(b'\n');
        stream.get_mut().write_all(&data)?;
        loop {
            let mut line = String::new();
            ensure!(stream.read_line(&mut line)? > 0, "后台服务已断开");
            let reply: V = serde_json::from_str(&line)?;
            if reply["id"] != id {
                continue;
            }
            *guard = Some(stream);
            if !yes(&reply["ok"]) {
                bail!(
                    "{} {}",
                    s(&reply["error"]["message"]),
                    s(&reply["error"]["detail"])
                )
            }
            return Ok(reply["result"].clone());
        }
    }
    pub fn tray(&self, c: &rusqlite::Connection) -> Result<()> {
        let file = self.dir.join("tray-request.json");
        if file.is_file() {
            let data = decode(&std::fs::read_to_string(&file)?);
            std::fs::remove_file(file)?;
            if (now() - num(&data["requestedAtMs"])).abs() < 120000 {
                match s(&data["action"]) {
                    "selectNode" => {
                        self.apply(
                            c,
                            s(&data["nodeId"]),
                            &crate::config::routing(&settings(c)?),
                        )?;
                    }
                    "selectProfile" => {
                        let id: String = c.query_row(
                            "SELECT id FROM nodes WHERE profile_id=? ORDER BY sort_index LIMIT 1",
                            [s(&data["profileId"])],
                            |r| r.get(0),
                        )?;
                        self.apply(c, &id, &crate::config::routing(&settings(c)?))?;
                    }
                    "setMode" => {
                        let mut r = crate::config::routing(&settings(c)?);
                        r["mode"] = data["mode"].clone();
                        let active = self.call("snapshot.get", json!({}))?;
                        let id = s(&active["activeNodeId"]);
                        if !id.is_empty() {
                            self.apply(c, id, &r)?
                        }
                        crate::config::save_routing(c, &r)?;
                    }
                    _ => {}
                }
            }
        }
        Ok(())
    }
}
#[cfg(target_os = "android")]
pub struct Platform {
    pub dir: PathBuf,
    pub plugin: tauri::plugin::PluginHandle<tauri::Wry>,
    pub session: std::sync::Mutex<V>,
    pub cancel: std::sync::atomic::AtomicBool,
}
#[cfg(target_os = "android")]
impl Platform {
    pub fn mobile(&self, op: &str, p: V) -> Result<V> {
        self.plugin
            .run_mobile_plugin::<V>(op, p)
            .map_err(|e| anyhow::anyhow!("{e}"))
    }
    pub fn call(&self, op: &str, p: V) -> Result<V> {
        match op {
            "boot" | "snapshot.get" => {
                let status = self.mobile("status", json!({}))?;
                let running = status["state"] == "Started";
                let starting = status["state"] == "Starting";
                let c = open(&self.dir)?;
                let id = get(&c, "mobile.node", "")?;
                let name = node(&c, &id).ok().map(|n| n["name"].clone());
                Ok(
                    json!({"coreState":if running{"running"}else if starting{"starting"}else if status["state"]=="Failed"{"failed"}else{"stopped"},"tunState":if running{"enabled"}else{"disabled"},"tunSupported":true,"coreVersion":"1.19.36","mode":get(&c,"routing.mode","rule")?,"activeNodeId":id,"activeNodeName":name,"lastErrorMsg":if status["state"]=="Failed"{s(&status["message"])}else{""},"systemProxy":{"enabled":false}}),
                )
            }
            "session.get" => Ok(self.session.lock().unwrap().clone()),
            "speedtest.forget" => {
                let ids: std::collections::HashSet<_> = p["nodeIds"]
                    .as_array()
                    .into_iter()
                    .flatten()
                    .map(s)
                    .collect();
                let mut state = self.session.lock().unwrap();
                if let Some(list) = state["speed"]["results"].as_array_mut() {
                    list.retain(|v| !ids.contains(s(&v["nodeId"])) && v["nodeId"] != p["nodeId"]);
                }
                Ok(V::Null)
            }
            "task.cancel" => {
                self.cancel.store(true, std::sync::atomic::Ordering::SeqCst);
                Ok(V::Null)
            }
            "core.stop" | "host.shutdown" => self.mobile("stop", json!({})),
            "node.select" => {
                let result = self.mobile("start", json!({"config":p["config"]}))?;
                let time = num(&result["at"]);
                for _ in 0..140 {
                    std::thread::sleep(std::time::Duration::from_millis(150));
                    let status = self.mobile("status", json!({}))?;
                    if num(&status["updatedAt"]) >= time {
                        match s(&status["state"]) {
                            "Started" => return Ok(status),
                            "Failed" => bail!("{}", s(&status["message"])),
                            _ => {}
                        }
                    }
                }
                bail!("VPN 启动超时")
            }
            "connections.list" | "connections.close" => {
                let c = open(&self.dir)?;
                let port = get(&c, "routing.clashApiPort", "9090")?.parse::<u16>()?;
                let url = format!("http://127.0.0.1:{port}/connections");
                let client = reqwest::blocking::Client::builder()
                    .no_proxy()
                    .timeout(std::time::Duration::from_secs(3))
                    .build()?;
                if op == "connections.close" {
                    let id = s(&p["id"]);
                    ensure!(
                        id.chars().all(|c| c.is_ascii_alphanumeric() || c == '-'),
                        "连接 ID 无效"
                    );
                    client
                        .delete(if id.is_empty() {
                            url
                        } else {
                            format!("{url}/{id}")
                        })
                        .send()?
                        .error_for_status()?;
                    return Ok(V::Null);
                }
                let mut data: V = client.get(url).send()?.error_for_status()?.json()?;
                if let Some(items) = data["connections"].as_array_mut() {
                    for x in items {
                        let meta = x["metadata"].take();
                        for k in [
                            "host",
                            "network",
                            "type",
                            "process",
                            "processPath",
                            "destinationIP",
                            "sourceIP",
                        ] {
                            x[k] = meta[k].clone()
                        }
                        x["sourceIp"] = meta["sourceIP"].clone();
                        x["destinationIp"] = meta["destinationIP"].clone()
                    }
                }
                Ok(data)
            }
            "log.tail" => {
                let status = self.mobile("status", json!({}))?;
                Ok(json!({"lines":[{"atMs":status["updatedAt"],"text":status["message"]}]}))
            }
            _ => bail!("Android 不支持此操作"),
        }
    }
    pub fn tray(&self, _: &rusqlite::Connection) -> Result<()> {
        Ok(())
    }
}
impl Platform {
    pub fn apply(&self, c: &rusqlite::Connection, id: &str, r: &V) -> Result<()> {
        let n = node(c, id).context("当前节点不存在，请重新选择")?;
        let cfg = crate::config::build(&n, r, cfg!(target_os = "android"), false)?;
        let secrets = n["secrets"]
            .as_object()
            .into_iter()
            .flat_map(|m| m.values())
            .filter_map(V::as_str)
            .filter(|s| !s.is_empty())
            .collect::<Vec<_>>();
        self.call("node.select",json!({"nodeId":id,"nodeName":n["name"],"config":cfg.to_string(),"controller":s(&cfg["experimental"]["clash_api"]["external_controller"]),"mode":r["mode"],"secrets":secrets}))?;
        #[cfg(target_os = "android")]
        set(c, "mobile.node", id)?;
        Ok(())
    }
}
