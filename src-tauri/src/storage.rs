use anyhow::{bail, ensure, Result};
use rusqlite::{params, Connection, OptionalExtension, Row};
use serde_json::{json, Value as V};
use std::{
    path::Path,
    time::{Duration, SystemTime, UNIX_EPOCH},
};

pub fn now() -> i64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
        .as_millis() as i64
}
pub fn s(v: &V) -> &str {
    v.as_str().unwrap_or_default()
}
pub fn num(v: &V) -> i64 {
    v.as_i64().or_else(|| s(v).parse().ok()).unwrap_or(0)
}
pub fn yes(v: &V) -> bool {
    v == true || matches!(s(v), "true" | "1") || v == 1
}
pub fn decode(v: &str) -> V {
    serde_json::from_str(v).unwrap_or(V::Null)
}
pub fn open(dir: &Path) -> Result<Connection> {
    open_file(&dir.join("clash-halo.db"))
}
pub fn open_file(path: &Path) -> Result<Connection> {
    if let Some(parent) = path.parent() {
        std::fs::create_dir_all(parent)?
    }
    let c = Connection::open(path)?;
    c.busy_timeout(Duration::from_secs(5))?;
    c.execute_batch("PRAGMA foreign_keys=ON; PRAGMA journal_mode=WAL;")?;
    let tx = c.unchecked_transaction()?;
    tx.execute_batch(include_str!("schema.sql"))?;
    ensure!(
        setting_meta(&tx)? == "8",
        "数据库版本不兼容，请使用备份导入"
    );
    tx.commit()?;
    Ok(c)
}
fn setting_meta(c: &Connection) -> Result<String> {
    Ok(c.query_row(
        "SELECT value FROM meta WHERE key='schema_version'",
        [],
        |r| r.get(0),
    )?)
}
pub fn get(c: &Connection, k: &str, default: &str) -> Result<String> {
    Ok(
        c.query_row("SELECT value FROM settings WHERE key=?", [k], |r| r.get(0))
            .optional()?
            .unwrap_or_else(|| default.into()),
    )
}
pub fn set(c: &Connection, k: &str, v: &str) -> Result<()> {
    c.execute("INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value",[k,v])?;
    Ok(())
}
pub fn settings(c: &Connection) -> Result<V> {
    let mut map = json!({});
    let mut q = c.prepare("SELECT key,value FROM settings")?;
    let mut rows = q.query([])?;
    while let Some(r) = rows.next()? {
        let k: String = r.get(0)?;
        map[k] = V::String(r.get(1)?)
    }
    Ok(map)
}
pub fn parse_node(r: &Row) -> rusqlite::Result<V> {
    let text = |i: usize| r.get::<_, String>(i);
    Ok(
        json!({"id":text(0)?,"fingerprint":text(1)?,"name":text(2)?,"protocol":text(3)?,"server":text(4)?,"port":r.get::<_,i64>(5)?,
 "secrets":decode(&text(6)?),"transport":decode(&text(7)?),"tls":decode(&text(8)?),"source":text(9)?,"profileId":text(10)?,
 "sortIndex":r.get::<_,i64>(11)?,"createdAtMs":r.get::<_,i64>(12)?,"updatedAtMs":r.get::<_,i64>(13)?,"extras":decode(&text(14)?)}),
    )
}
const NODE:&str="SELECT id,fingerprint,name,protocol,server,CAST(port AS INTEGER),secrets,transport,tls,source,coalesce(profile_id,'local'),sort_index,created_at,updated_at,extras FROM nodes";
pub fn node(c: &Connection, id: &str) -> Result<V> {
    Ok(c.query_row(&format!("{NODE} WHERE id=?"), [id], parse_node)?)
}
pub fn nodes(c: &Connection) -> Result<Vec<V>> {
    let mut q = c.prepare(&format!("{NODE} ORDER BY sort_index,created_at,id"))?;
    let list = q
        .query_map([], parse_node)?
        .collect::<rusqlite::Result<_>>()?;
    Ok(list)
}
pub fn profiles(c: &Connection) -> Result<Vec<V>> {
    let mut q=c.prepare("SELECT id,name,url,enabled,auto_update,interval_min,last_updated,last_error,node_count,etag,created_at,sort_index,kind,group_id,use_proxy,proxy_url FROM subscriptions ORDER BY kind,sort_index,created_at")?;
    let rows=q.query_map([],|r| {
 let text=|i:usize|r.get::<_,Option<String>>(i);
 let int=|i:usize|r.get::<_,i64>(i);
 Ok(json!({"id":text(0)?,"name":text(1)?,"url":text(2)?,"enabled":int(3)?!=0,"autoUpdate":int(4)?!=0,"updateIntervalMinutes":int(5)?,"lastUpdatedAtMs":int(6)?,"lastError":text(7)?,"nodeCount":int(8)?,"etag":text(9)?,"createdAtMs":int(10)?,"sortIndex":int(11)?,"kind":text(12)?,"groupId":text(13)?,"useProxy":r.get::<_,Option<bool>>(14)?,"proxyUrl":text(15)?}))
 })?.collect::<rusqlite::Result<Vec<_>>>()?;
    Ok(rows)
}
pub fn groups(c: &Connection) -> Result<Vec<V>> {
    let mut q=c.prepare("SELECT id,name,sort_index,created_at FROM subscription_groups ORDER BY sort_index,created_at")?;
    let rows=q.query_map([],|r|Ok(json!({"id":r.get::<_,String>(0)?,"name":r.get::<_,String>(1)?,"sortIndex":r.get::<_,i64>(2)?,"createdAtMs":r.get::<_,i64>(3)?})))?.collect::<rusqlite::Result<Vec<_>>>()?;
    Ok(rows)
}
pub fn store_profile(c: &Connection, p: &V) -> Result<String> {
    let mut id = s(&p["id"]).to_string();
    if id.is_empty() {
        id = uuid::Uuid::new_v4().to_string()
    }
    ensure!(!s(&p["name"]).trim().is_empty(), "订阅名称不能为空");
    let kind = if id == "local" || p["kind"] == "local" {
        "local"
    } else {
        "remote"
    };
    if kind == "remote" {
        let url = url::Url::parse(s(&p["url"]))?;
        ensure!(
            matches!(url.scheme(), "https" | "http"),
            "订阅仅允许 HTTP 或 HTTPS"
        )
    }
    let created = num(&p["createdAtMs"]);
    c.execute("INSERT INTO subscriptions(id,name,url,enabled,auto_update,interval_min,last_updated,last_error,etag,created_at,sort_index,kind,group_id,use_proxy,proxy_url)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET name=excluded.name,url=excluded.url,enabled=excluded.enabled,auto_update=excluded.auto_update,interval_min=excluded.interval_min,group_id=excluded.group_id,use_proxy=excluded.use_proxy,proxy_url=excluded.proxy_url",params![id,s(&p["name"]).trim(),s(&p["url"]).trim(),p["enabled"]!=false,yes(&p["autoUpdate"]),num(&p["updateIntervalMinutes"]).max(1),num(&p["lastUpdatedAtMs"]),p["lastError"].as_str(),p["etag"].as_str(),if created==0{now()}else{created},num(&p["sortIndex"]),kind,p["groupId"].as_str(),p["useProxy"].as_bool(),p["proxyUrl"].as_str()])?;
    Ok(id)
}
pub fn store_group(c: &Connection, g: &V) -> Result<()> {
    let id = g["id"]
        .as_str()
        .map(String::from)
        .unwrap_or_else(|| uuid::Uuid::new_v4().to_string());
    ensure!(!s(&g["name"]).trim().is_empty(), "分组名称不能为空");
    ensure!(
        !c.query_row(
            "SELECT EXISTS(SELECT 1 FROM subscription_groups WHERE name=? AND id!=?)",
            params![s(&g["name"]).trim(), id],
            |r| r.get::<_, bool>(0)
        )?,
        "分组名称已存在"
    );
    c.execute("INSERT INTO subscription_groups(id,name,sort_index,created_at) VALUES(?,?,?,?) ON CONFLICT(id) DO UPDATE SET name=excluded.name,sort_index=excluded.sort_index",params![id,s(&g["name"]).trim(),num(&g["sortIndex"]),now()])?;
    Ok(())
}
pub fn insert(c: &Connection, n: &V, profile: &str, index: i64) -> Result<usize> {
    ensure!(
        !s(&n["id"]).is_empty()
            && !s(&n["fingerprint"]).is_empty()
            && !s(&n["server"]).is_empty()
            && (1..=65535).contains(&num(&n["port"])),
        "节点字段不完整"
    );
    let created = num(&n["createdAtMs"]);
    let field = |k: &str| {
        if n[k].is_object() {
            n[k].to_string()
        } else {
            "{}".to_string()
        }
    };
    Ok(c.execute("INSERT INTO nodes(id,fingerprint,name,protocol,server,port,secrets,transport,tls,source,profile_id,sort_index,created_at,updated_at,extras) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(fingerprint) DO NOTHING",
 params![s(&n["id"]),s(&n["fingerprint"]),s(&n["name"]),s(&n["protocol"]),s(&n["server"]),num(&n["port"]),field("secrets"),field("transport"),field("tls"),if profile=="local"{"manual"}else{"subscription"},profile,index,if created>0{created}else{now()},now(),field("extras")])?)
}
pub fn recount(c: &Connection) -> Result<()> {
    refresh_counts(c, None)
}
pub fn refresh_counts(c: &Connection, owner: Option<&str>) -> Result<()> {
    c.execute(
        "WITH counts AS MATERIALIZED (
            SELECT id AS owner_id, (SELECT count(*) FROM nodes WHERE profile_id=subscriptions.id) AS total
            FROM subscriptions WHERE ?1 IS NULL OR id=?1
         )
         UPDATE subscriptions SET node_count=counts.total FROM counts
         WHERE id=counts.owner_id AND node_count<>counts.total",
        [owner],
    )?;
    Ok(())
}
pub fn import(c: &Connection, data: &str, profile: &str, replace: bool) -> Result<V> {
    let (items, failed) = crate::import::parse(data)?;
    ensure!(!items.is_empty(), "未识别到可用节点，已保留原有数据");
    let tx = c.unchecked_transaction()?;
    if replace {
        ensure!(profile != "local", "不能覆盖本地节点");
        tx.execute("DELETE FROM nodes WHERE profile_id=?", [profile])?;
    }
    let mut count = 0;
    for (i, n) in items.iter().enumerate() {
        count += insert(&tx, n, profile, i as i64)?;
    }
    let dropped = items.len() - count;
    if replace {
        tx.execute(
            "UPDATE subscriptions SET last_updated=?,last_error=NULL WHERE id=?",
            params![now(), profile],
        )?;
    }
    refresh_counts(&tx, Some(profile))?;
    tx.execute("INSERT INTO import_log(at,source,format,imported,skipped,failed,detail) VALUES(?,?,'auto',?,?,?,?)",params![now(),profile,count as i64,dropped as i64,failed as i64,"{}"])?;
    tx.commit()?;
    Ok(json!({"imported":count,"skipped":dropped,"failed":failed}))
}
pub fn change(c: &Connection, op: &str, p: &V) -> Result<V> {
    let id = s(&p["id"]);
    let tx = c.unchecked_transaction()?;
    let mut result = V::Null;
    match op {
        "saveProfile" => result = json!(store_profile(&tx, p)?),
        "saveGroup" => store_group(&tx, p)?,
        "deleteGroup" => {
            tx.execute(
                "UPDATE subscriptions SET group_id=NULL WHERE group_id=?",
                [id],
            )?;
            tx.execute("DELETE FROM subscription_groups WHERE id=?", [id])?;
        }
        "deleteProfile" => {
            ensure!(id != "local", "不能删除本地订阅");
            tx.execute("DELETE FROM nodes WHERE profile_id=?", [id])?;
            tx.execute("DELETE FROM subscriptions WHERE id=?", [id])?;
        }
        "moveNodes" => {
            for entry in p["ids"]
                .as_array()
                .ok_or_else(|| anyhow::anyhow!("请选择节点"))?
            {
                tx.execute(
                    "UPDATE nodes SET profile_id=?,source=?,updated_at=? WHERE id=?",
                    params![
                        s(&p["profileId"]),
                        if p["profileId"] == "local" {
                            "manual"
                        } else {
                            "subscription"
                        },
                        now(),
                        s(entry)
                    ],
                )?;
            }
            recount(&tx)?;
        }
        _ => bail!("未知数据操作"),
    }
    tx.commit()?;
    Ok(result)
}
