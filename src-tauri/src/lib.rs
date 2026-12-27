mod backup;
mod cleanup;
mod config;
mod import;
mod network;
mod platform;
mod storage;
mod unlock;
use anyhow::{bail, ensure, Context, Result};
use platform::Platform;
use serde_json::{json, Value as V};
use storage::*;
use tauri::Manager;

fn library(app: &Platform, c: &rusqlite::Connection) -> Result<V> {
    let prefs = settings(c)?;
    let mut items = nodes(c)?;
    let subscriptions = profiles(c)?;
    for n in &mut items {
        let h3 = import::quic(n);
        let variant = if n["protocol"] == "naive" {
            if h3 {
                "H3"
            } else {
                "H2"
            }
        } else {
            ""
        };
        let udp = network::udp_transport(n);
        *n = json!({"id":n["id"],"name":n["name"],"server":n["server"],"port":n["port"],"protocol":n["protocol"],"profileId":n["profileId"],"variant":variant,"udp":udp,"transport":n["transport"]["kind"],"tls":n["tls"]["kind"]});
    }
    #[cfg(windows)]
    {
        let names: std::collections::HashMap<_, _> = subscriptions
            .iter()
            .map(|p| (s(&p["id"]), s(&p["name"])))
            .collect();
        let tray: Vec<_> = items
            .iter()
            .take(60)
            .map(|n| json!({"id":n["id"],"name":n["name"],"group":names.get(s(&n["profileId"]))}))
            .collect();
        let groups: Vec<_> = subscriptions
            .iter()
            .map(|p| json!({"id":p["id"],"name":p["name"]}))
            .collect();
        let _ = app.call("tray.publish", json!({"nodes":tray,"profiles":groups}));
    }
    Ok(
        json!({"nodes":items,"profiles":subscriptions,"groups":groups(c)?,"routing":config::routing(&prefs),"catalog":config::catalog(),"theme":get(c,"theme.mode","system")?,"concurrency":get(c,"speed.concurrency","8")?,"dataDir":app.dir.display().to_string(),"android":cfg!(target_os="android"),"version":env!("CARGO_PKG_VERSION")}),
    )
}

fn dispatch(app: &Platform, op: &str, p: V) -> Result<V> {
    match op {
        "connections.list"
        | "connections.close"
        | "log.tail"
        | "core.stop"
        | "autoLaunch.set"
        | "coreResume.set"
        | "host.shutdown"
        | "task.cancel"
        | "tun.serviceInstall"
        | "tun.serviceUninstall" => return app.call(op, p),
        "systemProxy.set" | "tun.setEnabled" => {
            return app.call(op, json!({"enabled":yes(&p["enabled"])}))
        }
        "poll" => {
            if app.dir.join("tray-request.json").is_file() {
                app.tray(&open(&app.dir)?)?
            }
            let snapshot = app.call("snapshot.get", json!({}))?;
            let mut session = app.call("session.get", json!({}))?;
            session["invalidIds"] = json!(cleanup::invalid(&session["speed"]));
            return Ok(json!({"snapshot":snapshot,"session":session}));
        }
        _ => {}
    }
    let c = open(&app.dir)?;
    let id = s(&p["id"]);
    match op {
        "boot" => {
            let _ = app.call("boot", json!({}))?;
            // Older databases can contain stale counts. Repair once at launch.
            recount(&c)?;
            app.tray(&c)?;
            library(app, &c)
        }
        "library" => library(app, &c),
        "select" => {
            let r = config::routing(&settings(&c)?);
            app.apply(&c, id, &r)?;
            Ok(V::Null)
        }
        "routing" => {
            let mut r = config::routing(&settings(&c)?);
            for (key, val) in p.as_object().context("路由参数无效")? {
                r[key] = val.clone()
            }
            config::validate(&r)?;
            let snap = app.call("snapshot.get", json!({}))?;
            let active = s(&snap["activeNodeId"]);
            if !active.is_empty() && snap["coreState"] == "running" {
                app.apply(&c, active, &r)?
            }
            config::save_routing(&c, &r)?;
            Ok(r)
        }
        "preferences" => {
            if let Some(t) = p["theme"].as_str() {
                ensure!(matches!(t, "system" | "light" | "dark"), "主题无效");
                set(&c, "theme.mode", t)?
            }
            if !p["concurrency"].is_null() {
                set(
                    &c,
                    "speed.concurrency",
                    &num(&p["concurrency"]).clamp(1, 32).to_string(),
                )?
            }
            Ok(V::Null)
        }
        "defaults" => Ok(config::routing(&json!({}))),
        "share" => Ok(json!(import::share(&node(&c, id)?)?)),
        "editNode" => node(&c, id),
        "saveNode" => {
            let mut entry = import::identify(p["node"].clone())?;
            let tx = c.unchecked_transaction()?;
            let mut profile = String::from("local");
            if !id.is_empty() {
                let old = node(&tx, id)?;
                profile = s(&old["profileId"]).into();
                entry["id"] = json!(id);
                tx.execute("DELETE FROM nodes WHERE id=?", [id])?;
            }
            ensure!(
                insert(&tx, &entry, &profile, num(&entry["sortIndex"]))? == 1,
                "已存在相同节点"
            );
            if id.is_empty() {
                refresh_counts(&tx, Some(&profile))?;
            }
            tx.commit()?;
            Ok(entry["id"].clone())
        }
        "import" => storage::import(
            &c,
            s(&p["text"]),
            p["profileId"].as_str().unwrap_or("local"),
            false,
        ),
        "refresh" => network::refresh(&c, id, p["viaProxy"].as_bool()),
        "speed" => network::speed(app, &c, &p),
        "exportBackup" | "importBackup" => {
            backup::file(app, &c, op == "exportBackup", s(&p["password"]))
        }
        "saveProfile" | "saveGroup" | "deleteGroup" | "deleteProfile" | "moveNodes" => {
            change(&c, op, &p)
        }
        _ => bail!("不支持的操作"),
    }
}

#[tauri::command]
async fn action(handle: tauri::AppHandle, op: String, params: V) -> std::result::Result<V, String> {
    tauri::async_runtime::spawn_blocking(move || {
        let state = handle.state::<Platform>();
        let undo = handle.state::<cleanup::Undo>();
        let result = if matches!(op.as_str(), "deleteNodes" | "removeInvalid" | "undoDelete") {
            undo.apply(&state, &op, &params)
        } else if op.starts_with("unlock.") {
            unlock::command(&handle, &state, &op, params)
        } else {
            dispatch(&state, &op, params)
        };
        result
            .map(|mut data| {
                if op == "importBackup" {
                    undo.clear()
                }
                if op == "poll" {
                    data["session"]["undoCount"] = json!(undo.count());
                }
                data
            })
            .map_err(|e| format!("{e:#}"))
    })
    .await
    .map_err(|e| e.to_string())?
}
#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    let builder = tauri::Builder::default()
        .manage(unlock::Controller::default())
        .manage(cleanup::Undo::default());
    #[cfg(windows)]
    let builder = builder
        .plugin(tauri_plugin_single_instance::init(|app, _, _| {
            if let Some(window) = app.get_webview_window("main") {
                let _ = window.unminimize();
                let _ = window.show();
                let _ = window.set_focus();
            }
        }))
        .setup(|app| {
            let platform = Platform::new()?;
            platform.watch_exit(app.handle().clone());
            app.manage(platform);
            Ok(())
        });
    #[cfg(target_os = "android")]
    let builder = builder.plugin(
        tauri::plugin::Builder::<tauri::Wry>::new("vpn")
            .setup(|app, api| {
                let plugin = api.register_android_plugin("com.clashhalo.halo", "VpnPlugin")?;
                let dir: V = plugin.run_mobile_plugin("directory", json!({}))?;
                let path = std::path::PathBuf::from(s(&dir["path"]));
                if !path.is_absolute() {
                    return Err("应用数据目录无效".into());
                }
                app.manage(Platform {
                    dir: path,
                    plugin,
                    session: std::sync::Mutex::new(json!({"speed":{"results":[]}})),
                    cancel: std::sync::atomic::AtomicBool::new(false),
                });
                Ok(())
            })
            .build(),
    );
    builder
        .invoke_handler(tauri::generate_handler![action])
        .run(tauri::generate_context!())
        .expect("Clash Halo 启动失败");
}

mod cli;
pub use cli::run as cli;

#[cfg(test)]
mod tests;
