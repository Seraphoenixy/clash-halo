use crate::{platform::Platform, storage::*};
use anyhow::{ensure, Result};
use rusqlite::Connection;
use serde_json::{json, Value as V};
use std::{collections::HashSet, sync::Mutex};

#[derive(Default)]
pub struct Undo(Mutex<Vec<V>>);

// Only a failed proxy round trip or an applicable port check is evidence.
// Any successful measurement overrides failures, including a successful download.
pub fn invalid(speed: &V) -> HashSet<&str> {
    let mut bad = HashSet::new();
    let mut good = HashSet::new();
    for item in speed["results"].as_array().into_iter().flatten() {
        let id = s(&item["nodeId"]);
        let metric = s(&item["metric"]);
        if id.is_empty() || !matches!(metric, "proxy_latency" | "tcp" | "udp" | "download") {
            continue;
        }
        if item["ok"] == true {
            good.insert(id);
            continue;
        }
        if item["ok"] != false || metric == "download" {
            continue;
        }
        if matches!(
            s(&item["errorCode"]),
            "canceled"
                | "cancelled"
                | "udp_unconfirmed"
                | "not_applicable"
                | "skipped"
                | "tun_bypass_disabled"
                | "probe_isolation"
                | "bad_request"
                | "probe_failed"
                | "setup_failed"
        ) {
            continue;
        }
        bad.insert(id);
    }
    bad.retain(|id| !good.contains(id));
    bad
}

fn remove(
    c: &Connection,
    ids: &[V],
    speed: &V,
    only_invalid: bool,
    forget: impl FnOnce() -> Result<()>,
) -> Result<Vec<V>> {
    ensure!(!yes(&speed["running"]), "测试中，请等待测试完成或取消任务");
    ensure!(!ids.is_empty(), "没有可移除的节点");
    if only_invalid {
        let allowed = invalid(speed);
        ensure!(
            ids.iter().all(|id| allowed.contains(s(id))),
            "检测结果已更新，请重新确认清理范围"
        );
    }
    let tx = c.unchecked_transaction()?;
    let mut saved = Vec::with_capacity(ids.len());
    for id in ids {
        let n = node(&tx, s(id))?;
        tx.execute("DELETE FROM nodes WHERE id=?", [s(id)])?;
        saved.push(n);
    }
    recount(&tx)?;
    forget()?;
    tx.commit()?;
    Ok(saved)
}
fn restore(c: &Connection, saved: &[V]) -> Result<()> {
    ensure!(!saved.is_empty(), "没有可撤销的删除记录");
    let tx = c.unchecked_transaction()?;
    for n in saved {
        let owner = s(&n["profileId"]);
        let exists: bool = tx.query_row(
            "SELECT EXISTS(SELECT 1 FROM subscriptions WHERE id=?)",
            [owner],
            |r| r.get(0),
        )?;
        ensure!(
            insert(
                &tx,
                n,
                if exists { owner } else { "local" },
                num(&n["sortIndex"])
            )? == 1,
            "节点已重新导入，撤销已取消"
        );
    }
    recount(&tx)?;
    tx.commit()?;
    Ok(())
}
impl Undo {
    pub fn count(&self) -> usize {
        self.0.lock().unwrap().len()
    }
    pub fn clear(&self) {
        self.0.lock().unwrap().clear()
    }
    pub fn apply(&self, app: &Platform, op: &str, p: &V) -> Result<V> {
        let mut saved = self.0.lock().unwrap();
        let c = open(&app.dir)?;
        let speed = app.call("session.get", json!({}))?["speed"].take();
        if op == "undoDelete" {
            ensure!(!yes(&speed["running"]), "测试中，请稍后撤销");
            restore(&c, &saved)?;
            saved.clear();
        } else {
            let ids = p["ids"]
                .as_array()
                .ok_or_else(|| anyhow::anyhow!("缺少节点 ID"))?;
            *saved = remove(&c, ids, &speed, op == "removeInvalid", || {
                app.call("speedtest.forget", json!({"nodeIds":ids}))?;
                Ok(())
            })?;
        }
        Ok(V::Null)
    }
}
#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn invalidity_requires_failure_and_no_success() {
        let speed = json!({"results":[
        {"nodeId":"a","metric":"tcp","ok":false,"errorCode":"timeout"},
        {"nodeId":"b","metric":"proxy_latency","ok":false},
        {"nodeId":"b","metric":"download","ok":true},
        {"nodeId":"c","metric":"download","ok":false},
        {"nodeId":"d","metric":"udp","ok":false,"errorCode":"udp_unconfirmed"},
        {"nodeId":"e","metric":"proxy_latency","ok":false,"errorCode":"canceled"},
        {"nodeId":"f","metric":"tcp","ok":false,"errorCode":"probe_isolation"},
        {"nodeId":"g","metric":"udp","ok":false},
        {"nodeId":"g","metric":"proxy_latency","ok":true},
        {"nodeId":"h","metric":"udp","ok":false,"errorCode":"not_applicable"},
        {"nodeId":"old-host","metric":"tcp","ok":false,"errorCode":"tun_bypass_disabled"},
        {"nodeId":"i","metric":"proxy_latency","ok":false,"errorCode":"reset"}
        ]});
        assert_eq!(invalid(&speed), HashSet::from(["a", "i"]));
    }
    #[test]
    fn cleanup_is_scoped_and_reversible() -> Result<()> {
        let c = Connection::open_in_memory()?;
        c.execute_batch(include_str!("schema.sql"))?;
        for id in ["shown", "hidden", "new"] {
            insert(
                &c,
                &json!({"id":id,"name":id,"server":"test.invalid","protocol":"socks","port":1,"fingerprint":id}),
                "local",
                2,
            )?;
        }
        let speed = json!({"results":[{"nodeId":"shown","metric":"tcp","ok":false},{"nodeId":"hidden","metric":"udp","ok":false}]});
        assert!(remove(&c, &[json!("new")], &speed, true, || Ok(())).is_err());
        assert!(
            remove(&c, &[json!("shown")], &speed, true, || anyhow::bail!(
                "host unavailable"
            ))
            .is_err()
        );
        assert_eq!(nodes(&c)?.len(), 3);
        let saved = remove(&c, &[json!("shown")], &speed, true, || Ok(()))?;
        assert!(node(&c, "hidden").is_ok());
        assert!(node(&c, "shown").is_err());
        restore(&c, &saved)?;
        assert_eq!(nodes(&c)?.len(), 3);
        assert_eq!(node(&c, "shown")?["profileId"], "local");
        Ok(())
    }
}
