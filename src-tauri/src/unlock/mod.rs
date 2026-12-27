mod checks;
mod http;
mod params;
#[cfg(test)]
mod tests;

use crate::{
    platform::Platform,
    storage::{decode, get, now, num, open, s, set},
};
use anyhow::{ensure, Context, Result};
use checks::{Verdict, FAILED, SERVICES};
use futures_util::{stream, StreamExt};
use http::{Http, Transport};
use rusqlite::Connection;
use serde_json::{json, Value as V};
use std::{
    sync::{LazyLock, Mutex},
    time::Duration,
};
use tauri::{AppHandle, Manager};
use tokio_util::sync::CancellationToken;

const KEY: &str = "unlock.results";
const MAX_CHECKS: usize = 4;
const TIMEOUT: Duration = Duration::from_secs(25);
static CODES: LazyLock<V> = LazyLock::new(|| {
    serde_json::from_str(include_str!("../../../src/regions.json")).expect("地区映射格式无效")
});

fn normalize(raw: &str) -> String {
    let upper = raw.trim().to_ascii_uppercase();
    CODES["alpha2"][&upper]
        .as_str()
        .unwrap_or(&upper)
        .to_owned()
}

#[derive(PartialEq, Clone, Debug)]
struct Source {
    node: String,
    mode: String,
    port: u16,
    core: i64,
    tun: i64,
    config: String,
}
impl Source {
    fn from_snapshot(snapshot: &V, port: &str) -> Result<Self> {
        ensure!(
            snapshot["coreState"] == "running",
            "内核未运行，请先启用节点"
        );
        let port = port
            .parse::<u16>()
            .ok()
            .filter(|v| *v > 0)
            .context("混合代理端口无效")?;
        Ok(Self {
            node: s(&snapshot["activeNodeId"]).into(),
            mode: s(&snapshot["mode"]).into(),
            port,
            core: num(&snapshot["corePid"]),
            tun: num(&snapshot["tunPid"]),
            config: s(&snapshot["configHash"]).into(),
        })
    }
    fn current(app: &Platform, c: &Connection) -> Result<(Self, String)> {
        #[cfg(target_os = "android")]
        ensure!(
            !crate::storage::yes(&app.session.lock().unwrap()["speed"]["running"]),
            "节点测速期间无法检测解锁状态"
        );
        let snap = app.call("snapshot.get", json!({}))?;
        let source = Self::from_snapshot(&snap, &get(c, "routing.mixedPort", "7890")?)?;
        let name = s(&snap["activeNodeName"]).to_string();
        Ok((source, name))
    }
}

fn read_snapshot(c: &Connection) -> Result<V> {
    let saved = decode(&get(c, KEY, "null")?);
    let fallback = decode(&get(c, "ui.checks", "{}")?);
    let entries = saved.as_array().or_else(|| saved["items"].as_array());
    let mut items = Vec::new();
    for (id, name) in SERVICES {
        let old = entries.and_then(|arr| arr.iter().find(|x| x["id"] == id));
        let item = match old {
            Some(v) if !s(&v["status"]).is_empty() => {
                json!({"id":id,"name":name,"status":v["status"],"checkedAtMs":num(&v["checkedAtMs"]),"region":v["region"]})
            }
            None if entries.is_none() && num(&fallback[name]["at"]) > 0 => {
                json!({"id":id,"name":name,"status":"Unknown","checkedAtMs":fallback[name]["at"],"region":fallback[name]["region"]})
            }
            _ => json!({"id":id,"name":name,"status":"Pending","checkedAtMs":0}),
        };
        items.push(item);
    }
    Ok(
        json!({"items":items,"nodeId":saved["nodeId"],"nodeName":saved["nodeName"],"mode":saved["mode"]}),
    )
}

struct Batch {
    id: uuid::Uuid,
    source: Source,
    cancel: CancellationToken,
    snapshot: V,
    pending: Vec<usize>,
    total: usize,
}
impl Batch {
    fn new(source: Source, name: String, mut snapshot: V, only: Option<&str>) -> Result<Self> {
        let pending = match only {
            Some(id) => vec![SERVICES
                .iter()
                .position(|x| x.0 == id)
                .context("未知的检测项目")?],
            None => (0..SERVICES.len()).collect(),
        };
        // A single recheck must never relabel results from a different exit.
        let same = snapshot["nodeId"] == source.node
            && (snapshot["mode"] == source.mode
                || snapshot["mode"].is_null() && source.mode != "direct");
        if !same {
            snapshot["items"]=V::Array(SERVICES.iter().map(|(id,name)|{
                json!({"id":id,"name":name,"status":"Pending","checkedAtMs":0})
            }).collect());
        }
        snapshot["nodeId"] = json!(source.node);
        snapshot["nodeName"] = json!(name);
        snapshot["mode"] = json!(source.mode);
        Ok(Self {
            id: uuid::Uuid::new_v4(),
            source,
            cancel: CancellationToken::new(),
            snapshot,
            total: pending.len(),
            pending,
        })
    }
    fn record(&mut self, index: usize, result: Verdict) {
        let Some(pos) = self.pending.iter().position(|&p| p == index) else {
            return;
        };
        self.pending.remove(pos);
        let (id, name) = SERVICES[index];
        self.snapshot["items"][index] = json!({
            "id":id,"name":name,"status":result.status,
            "region":result.region.as_deref().map(normalize),"checkedAtMs":now()
        });
    }
    fn save(self, c: &Connection) -> Result<()> {
        self.cancel.cancel();
        if self.pending.len() != self.total {
            set(c, KEY, &self.snapshot.to_string())?
        }
        Ok(())
    }
}

#[derive(Default)]
struct State {
    job: Option<Batch>,
    error: Option<String>,
}
impl State {
    fn view(&self, c: &Connection) -> Result<V> {
        let mut snapshot = if let Some(job) = &self.job {
            job.snapshot.clone()
        } else {
            read_snapshot(c)?
        };
        let pending: Vec<_> = self
            .job
            .iter()
            .flat_map(|j| j.pending.iter().map(|&i| SERVICES[i].0))
            .collect();
        snapshot["pending"] = json!(pending);
        snapshot["total"] = json!(self.job.as_ref().map(|job| job.total).unwrap_or_default());
        snapshot["error"] = json!(self.error);
        Ok(snapshot)
    }
    fn finish(&mut self, c: &Connection) -> Result<()> {
        if let Some(job) = self.job.take() {
            job.save(c)?
        }
        Ok(())
    }
    fn record(
        &mut self,
        c: &Connection,
        id: uuid::Uuid,
        source: Option<&Source>,
        index: usize,
        v: Verdict,
    ) -> Result<()> {
        let Some(job) = self.job.as_mut().filter(|job| job.id == id) else {
            return Ok(());
        };
        if Some(&job.source) != source {
            self.error = Some("节点、模式或内核已变化，检测已停止。".into());
            return self.finish(c);
        }
        job.record(index, v);
        if job.pending.is_empty() {
            self.finish(c)?
        }
        Ok(())
    }
}
#[derive(Default)]
pub struct Controller(Mutex<State>);

fn sweep(
    h: impl Http + Send + 'static,
    indices: Vec<usize>,
    limit: Duration,
) -> impl futures_util::Stream<Item = (usize, Verdict)> {
    let client = std::sync::Arc::new(h);
    stream::iter(indices)
        .map(move |index| {
            let http = client.clone();
            async move {
                let outcome =
                    tokio::time::timeout(limit, checks::run(http.as_ref(), SERVICES[index].0))
                        .await;
                let result = match outcome {
                    Ok(Ok(v)) => v,
                    _ => checks::verdict(FAILED, None),
                };
                (index, result)
            }
        })
        .buffer_unordered(MAX_CHECKS)
}

fn launch(handle: AppHandle, batch: &Batch, transport: Transport) {
    let cancel = batch.cancel.clone();
    let id = batch.id;
    let indices = batch.pending.clone();
    tauri::async_runtime::spawn(async move {
        let mut tasks = sweep(transport, indices, TIMEOUT);
        while let Some(Some((i, v))) = cancel.run_until_cancelled(tasks.next()).await {
            let handle = handle.clone();
            let _ = tauri::async_runtime::spawn_blocking(move || {
                let app = handle.state::<Platform>();
                let controller = handle.state::<Controller>();
                let result = (|| -> Result<()> {
                    let c = open(&app.dir)?;
                    let source = Source::current(&app, &c).ok();
                    controller
                        .0
                        .lock()
                        .unwrap()
                        .record(&c, id, source.as_ref().map(|x| &x.0), i, v)
                })();
                if let Err(e) = result {
                    let mut state = controller.0.lock().unwrap();
                    if state.job.as_ref().is_some_and(|j| j.id == id) {
                        if let Some(job) = state.job.take() {
                            job.cancel.cancel()
                        }
                        state.error = Some(e.to_string());
                    } else if state.job.is_none() {
                        state.error = Some(e.to_string())
                    }
                }
            })
            .await;
        }
    });
}

pub fn command(handle: &AppHandle, app: &Platform, op: &str, p: V) -> Result<V> {
    let controller = handle.state::<Controller>();
    let c = open(&app.dir)?;
    let mut state = controller.0.lock().unwrap();
    match op {
        "unlock.start" => {
            ensure!(state.job.is_none(), "已有解锁检测正在运行");
            let (source, name) = Source::current(app, &c)?;
            let http = Transport::new(source.port)?;
            let job = Batch::new(source, name, read_snapshot(&c)?, p["id"].as_str())?;
            state.error = None;
            launch(handle.clone(), &job, http);
            state.job = Some(job);
        }
        "unlock.stop" => state.finish(&c)?,
        "unlock.status" => {}
        _ => anyhow::bail!("未知操作"),
    }
    state.view(&c)
}
