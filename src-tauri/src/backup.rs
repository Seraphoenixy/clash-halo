use crate::{platform::Platform, storage::*};
use aes_gcm::{aead::Aead, Aes256Gcm, KeyInit};
use anyhow::{bail, ensure, Context, Result};
use base64::{engine::general_purpose::STANDARD, Engine};
use rand::{rngs::SysRng, TryRng};
use rusqlite::Connection;
use serde_json::{json, Value as V};

fn cipher(password: &str, salt: &[u8], rounds: u32) -> Aes256Gcm {
    let mut key = [0; 32];
    pbkdf2::pbkdf2_hmac::<sha2::Sha256>(password.as_bytes(), salt, rounds, &mut key);
    Aes256Gcm::new((&key).into())
}
fn portable(k: &str) -> bool {
    ![
        "system.proxy",
        "app.path",
        "native.",
        "ui.window",
        "routing.template",
    ]
    .iter()
    .any(|p| k.starts_with(p))
}
pub fn export(c: &Connection, password: &str) -> Result<String> {
    let tx = c.unchecked_transaction()?;
    let mut prefs = settings(&tx)?;
    prefs.as_object_mut().unwrap().retain(|k, _| portable(k));
    let payload = json!({"nodes":nodes(&tx)?,"subscriptions":profiles(&tx)?,"groups":groups(&tx)?,"settings":prefs,"exportedAtMs":now(),"appVersion":env!("CARGO_PKG_VERSION"),"platform":std::env::consts::OS});
    tx.commit()?;
    let mut doc = json!({"magic":"clash-halo-backup","formatVersion":1,"encrypted":!password.is_empty(),"exportedAtMs":now(),"appVersion":env!("CARGO_PKG_VERSION")});
    if password.is_empty() {
        doc["payload"] = payload;
    } else {
        let mut salt = [0; 16];
        let mut nonce = [0; 12];
        SysRng
            .try_fill_bytes(&mut salt)
            .map_err(|e| anyhow::anyhow!("生成随机数失败: {e}"))?;
        SysRng
            .try_fill_bytes(&mut nonce)
            .map_err(|e| anyhow::anyhow!("生成随机数失败: {e}"))?;
        let mut bytes = cipher(password, &salt, 100000)
            .encrypt(&nonce.into(), payload.to_string().as_bytes())
            .map_err(|_| anyhow::anyhow!("备份加密失败"))?;
        let tag = bytes.split_off(bytes.len() - 16);
        doc.as_object_mut().unwrap().extend(json!({"kdf":"pbkdf2-hmac-sha256","iterations":100000,"cipher":"aes-256-gcm","salt":STANDARD.encode(salt),"nonce":STANDARD.encode(nonce),"tag":STANDARD.encode(tag),"ciphertext":STANDARD.encode(bytes)}).as_object().unwrap().clone())
    }
    Ok(doc.to_string())
}
fn unpack(raw: &str, password: &str) -> Result<V> {
    let doc: V = serde_json::from_str(raw)?;
    ensure!(
        doc["magic"] == "clash-halo-backup" && doc["formatVersion"] == 1,
        "备份格式不匹配"
    );
    if doc["encrypted"] == false {
        return Ok(doc["payload"].clone());
    }
    ensure!(
        doc["encrypted"] == true
            && doc["iterations"] == 100000
            && doc["kdf"] == "pbkdf2-hmac-sha256"
            && doc["cipher"] == "aes-256-gcm",
        "不支持的备份加密参数"
    );
    let b = |k: &str| STANDARD.decode(s(&doc[k]));
    let (salt, nonce, tag, mut data) = (b("salt")?, b("nonce")?, b("tag")?, b("ciphertext")?);
    ensure!(
        nonce.len() == 12 && salt.len() == 16 && tag.len() == 16,
        "备份内容不完整"
    );
    let nonce: [u8; 12] = nonce
        .as_slice()
        .try_into()
        .map_err(|_| anyhow::anyhow!("备份内容不完整"))?;
    data.extend(tag);
    let bytes = cipher(password, &salt, 100000)
        .decrypt(&nonce.into(), data.as_slice())
        .map_err(|_| anyhow::anyhow!("备份密码不正确或文件已损坏"))?;
    Ok(serde_json::from_slice(&bytes)?)
}
pub fn restore(c: &Connection, raw: &str, pw: &str) -> Result<V> {
    let data = unpack(raw, pw)?;
    let list = data["nodes"].as_array().context("缺少节点列表")?;
    let profiles = data["subscriptions"].as_array().context("缺少订阅列表")?;
    let prefs = data["settings"].as_object().context("缺少设置")?;
    let tx = c.unchecked_transaction()?;
    tx.execute_batch("DELETE FROM nodes;DELETE FROM subscriptions WHERE id!='local';DELETE FROM subscription_groups;")?;
    if let Some(g) = data["groups"].as_array() {
        for row in g {
            store_group(&tx, row)?
        }
    }
    for p in profiles {
        store_profile(&tx, p)?;
    }
    for (i, n) in list.iter().enumerate() {
        let n = if n["id"].is_string() && n["fingerprint"].is_string() {
            n.clone()
        } else {
            crate::import::identify(n.clone())?
        };
        ensure!(
            insert(
                &tx,
                &n,
                n["profileId"].as_str().unwrap_or("local"),
                i as i64
            )? == 1,
            "备份中存在重复节点"
        )
    }
    for (key, v) in prefs {
        if portable(key) {
            set(&tx, key, v.as_str().context("无效的设置值")?)?
        }
    }
    crate::config::validate(&crate::config::routing(&settings(&tx)?))?;
    recount(&tx)?;
    tx.commit()?;
    Ok(json!({"imported":list.len()}))
}
pub fn file(app: &Platform, c: &Connection, save: bool, pw: &str) -> Result<V> {
    #[cfg(windows)]
    {
        let _ = app;
        let dialog = rfd::FileDialog::new().add_filter("Clash Halo", &["chb", "json"]);
        if save {
            let file = dialog
                .set_file_name(format!("halo-backup-{}.chb", now()))
                .save_file()
                .context("已取消导出")?;
            std::fs::write(file, export(c, pw)?)?;
            return Ok(json!({"saved":true}));
        }
        let file = dialog.pick_file().context("已取消导入")?;
        if file.metadata()?.len() > 64 * 1024 * 1024 {
            bail!("备份超过 64 MB")
        }
        restore(c, &std::fs::read_to_string(file)?, pw)
    }
    #[cfg(target_os = "android")]
    {
        if save {
            return app.mobile("backup", json!({"content":export(c,pw)?}));
        }
        let reply = app.mobile("backup", json!({}))?;
        let raw = s(&reply["content"]);
        if raw.len() > 64 * 1024 * 1024 {
            bail!("备份超过 64 MB")
        }
        restore(c, raw, pw)
    }
}
