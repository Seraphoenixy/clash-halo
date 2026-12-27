use crate::{network, storage::*};
use anyhow::{bail, ensure, Context, Result};
use serde_json::{json, Value as V};
use std::path::PathBuf;

fn resolve(rows: &[V], key: &str) -> Result<V> {
    if let Some(x) = rows.iter().find(|v| v["id"] == key) {
        return Ok(x.clone());
    }
    let matches: Vec<_> = rows
        .iter()
        .filter(|v| s(&v["name"]).contains(key) || s(&v["url"]).contains(key))
        .collect();
    let exact: Vec<_> = matches.iter().filter(|v| v["name"] == key).collect();
    if exact.len() == 1 {
        return Ok((*exact[0]).clone());
    }
    ensure!(
        matches.len() == 1,
        "匹配 {} 项，请指定唯一名称或 ID",
        matches.len()
    );
    Ok(matches[0].clone())
}
fn opt(args: &mut Vec<String>, k: &str) -> Result<Option<String>> {
    let Some(i) = args.iter().position(|a| a == k) else {
        return Ok(None);
    };
    args.remove(i);
    ensure!(i < args.len(), "{k} 缺少参数");
    Ok(Some(args.remove(i)))
}
fn flag(args: &mut Vec<String>, k: &str) -> bool {
    if let Some(i) = args.iter().position(|a| a == k) {
        args.remove(i);
        true
    } else {
        false
    }
}

pub fn run() -> Result<()> {
    let mut args: Vec<_> = std::env::args().skip(1).collect();
    if args.is_empty() || flag(&mut args, "--help") {
        println!("halo-cli [--dir PATH | --db FILE] [--json]\n  import FILE | -\n  nodes list [--sub PROFILE]\n  sub list | add URL [--name NAME] [--no-fetch] | update PROFILE | update --all | remove PROFILE [--purge-nodes]\n  groups list | add NAME | rename GROUP NAME | assign PROFILE GROUP | remove GROUP");
        return Ok(());
    }
    if flag(&mut args, "--version") {
        println!("{}", env!("CARGO_PKG_VERSION"));
        return Ok(());
    }
    let dir = opt(&mut args, "--dir")?.map(PathBuf::from);
    let file = opt(&mut args, "--db")?.map(PathBuf::from);
    let name = opt(&mut args, "--name")?;
    let channel = opt(&mut args, "--proxy")?;
    let timeout = opt(&mut args, "--timeout")?
        .map(|v| v.parse::<u64>())
        .transpose()?
        .unwrap_or(30)
        .clamp(1, 300);
    let sub = opt(&mut args, "--sub")?;
    let via = flag(&mut args, "--via-proxy") || channel.is_some();
    let no_fetch = flag(&mut args, "--no-fetch");
    let purge = flag(&mut args, "--purge-nodes");
    let all = flag(&mut args, "--all");
    let as_json = flag(&mut args, "--json");
    let c = if let Some(path) = file {
        open_file(&path)?
    } else {
        let root = if let Some(d) = dir {
            d
        } else {
            #[cfg(windows)]
            {
                crate::platform::root()?
            }
            #[cfg(not(windows))]
            {
                bail!("需要数据目录")
            }
        };
        open(&root)?
    };
    recount(&c)?;
    let arg = |i: usize| args.get(i).map(String::as_str).context("缺少命令参数");
    let mut output = match (arg(0)?, arg(1).unwrap_or("")) {
        ("nodes", "list") => {
            let id = sub
                .map(|key| resolve(&profiles(&c)?, &key).map(|o| o["id"].clone()))
                .transpose()?;
            V::Array(nodes(&c)?.into_iter().filter(|v|id.as_ref().is_none_or(|k|v["profileId"]==*k)).map(|n|json!({"id":n["id"],"name":n["name"],"protocol":n["protocol"],"server":n["server"],"port":n["port"],"profileId":n["profileId"]})).collect())
        }
        ("sub", "list") => V::Array(profiles(&c)?),
        ("groups", "list") => V::Array(groups(&c)?),
        ("groups", "add") => {
            store_group(&c, &json!({"name":arg(2)?}))?;
            json!({"ok":true})
        }
        ("groups", "rename") => {
            let mut g = resolve(&groups(&c)?, arg(2)?)?;
            g["name"] = json!(arg(3)?);
            store_group(&c, &g)?;
            json!({"ok":true})
        }
        ("groups", "assign") => {
            let mut p = resolve(&profiles(&c)?, arg(2)?)?;
            p["groupId"] = if arg(3)? == "none" {
                V::Null
            } else {
                resolve(&groups(&c)?, arg(3)?)?["id"].clone()
            };
            store_profile(&c, &p)?;
            json!({"ok":true})
        }
        ("groups", "remove") => change(&c, "deleteGroup", &resolve(&groups(&c)?, arg(2)?)?)?,
        ("sub", "add") => {
            let url = url::Url::parse(arg(2)?)?;
            let id = store_profile(
                &c,
                &json!({"name":name.unwrap_or_else(||url.host_str().unwrap_or_default().into()),"url":url.as_str(),"enabled":true,"updateIntervalMinutes":1440,"useProxy":via.then_some(true),"proxyUrl":channel}),
            )?;
            if no_fetch {
                json!({"id":id})
            } else {
                network::refresh_with(&c, &id, None, timeout, None)?
            }
        }
        ("sub", "update") => {
            let rows = profiles(&c)?;
            let targets = if all {
                rows.into_iter()
                    .filter(|p| p["kind"] == "remote" && yes(&p["enabled"]))
                    .collect()
            } else {
                vec![resolve(&rows, arg(2)?)?]
            };
            let mut results = vec![];
            for p in targets {
                let id = s(&p["id"]);
                match network::refresh_with(
                    &c,
                    id,
                    via.then_some(true),
                    timeout,
                    channel.as_deref(),
                ) {
                    Ok(r) => results.push(json!({"id":id,"result":r})),
                    Err(e) => results.push(json!({"id":id,"error":e.to_string()})),
                }
            }
            V::Array(results)
        }
        ("sub", "remove") => {
            let p = resolve(&profiles(&c)?, arg(2)?)?;
            let id = s(&p["id"]);
            ensure!(id != "local", "不能删除本地订阅");
            if purge {
                change(&c, "deleteProfile", &p)?
            } else {
                let tx = c.unchecked_transaction()?;
                tx.execute(
                    "UPDATE nodes SET profile_id='local',source='manual' WHERE profile_id=?",
                    [id],
                )?;
                tx.execute("DELETE FROM subscriptions WHERE id=?", [id])?;
                recount(&tx)?;
                tx.commit()?;
                json!({"ok":true})
            }
        }
        ("import", _) | ("-", _) => {
            let input = if args[0] == "-" { "-" } else { arg(1)? };
            let raw = if input == "-" {
                std::io::read_to_string(std::io::stdin())?
            } else {
                std::fs::read_to_string(input)?
            };
            let profile = if let Some(key) = sub {
                s(&resolve(&profiles(&c)?, &key)?["id"]).to_owned()
            } else {
                "local".into()
            };
            import(&c, &raw, &profile, false)?
        }
        _ => bail!("未知命令，请使用 --help"),
    };
    if output.is_null() {
        output = json!({"ok":true})
    }
    if as_json || !output.is_array() {
        println!("{output}")
    } else {
        for row in output.as_array().unwrap() {
            if row["name"].is_string() {
                println!(
                    "{}\t{}\t{}",
                    s(&row["id"]),
                    s(&row["name"]),
                    s(&row["protocol"])
                )
            } else {
                println!("{row}")
            }
        }
    }
    if output
        .as_array()
        .is_some_and(|rows| rows.iter().any(|r| r["error"].is_string()))
    {
        bail!("部分操作未完成")
    }
    Ok(())
}
