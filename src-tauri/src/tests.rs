use super::*;
use crate::storage;
fn fresh() -> Result<rusqlite::Connection> {
    let c = rusqlite::Connection::open_in_memory()?;
    c.execute_batch("PRAGMA foreign_keys=ON;")?;
    c.execute_batch(include_str!("schema.sql"))?;
    Ok(c)
}

const EXAMPLE: &str = "naive+quic://abc:pass@edge.example:443#Test";

#[test]
fn generated_documents_omit_retired_fields() -> Result<()> {
    let (nodes, _) = import::parse(EXAMPLE)?;
    let mut r = config::routing(&json!({}));
    r["rules"] = json!([{"kind":"ip_cidr","value":"192.0.2.0/24","action":"direct"}]);
    for (tun, probe) in [(false, false), (true, false), (false, true)] {
        let doc = config::build(&nodes[0], &r, tun, probe)?;
        assert!(doc["experimental"]["clash_api"]
            .get("default_mode")
            .is_none());
        assert!(doc["route"].get("auto_detect_interface").is_none());
        let rules = doc["route"]["rules"].as_array().unwrap();
        assert!(!rules.iter().any(|v| v["action"] == "resolve"));
        if !probe {
            let sniff = rules.iter().find(|v| v["action"] == "sniff").unwrap();
            assert!(sniff.get("timeout").is_none());
            assert_eq!(rules.last().unwrap()["ip_cidr"][0], "192.0.2.0/24");
        }
        assert!(doc["dns"].get("final").is_none());
        assert_eq!(doc["dns"]["servers"][1]["detour"], "proxy");
        assert!(doc["dns"]["servers"]
            .as_array()
            .unwrap()
            .iter()
            .all(|v| v.get("inet4_range").is_none()));
    }
    assert!(change(&fresh()?, "rename", &json!({"id":"n","name":"new"})).is_err());
    Ok(())
}

#[test]
fn import_legacy_formats_and_reject_malformed_rows() -> Result<()> {
    for (data, valid, rejected) in [
        (
            include_str!("../../tests/fixtures/share_links/basic.txt"),
            5,
            0,
        ),
        (
            include_str!("../../tests/fixtures/share_links/base64.txt"),
            2,
            0,
        ),
        (
            include_str!("../../tests/fixtures/clash/yaml_basic.yaml"),
            2,
            0,
        ),
        (
            include_str!("../../tests/fixtures/clash/yaml_bad.yaml"),
            0,
            4,
        ),
        (
            include_str!("../../tests/fixtures/singbox/json_basic.json"),
            2,
            0,
        ),
        (
            include_str!("../../tests/fixtures/singbox/json_bad.json"),
            0,
            4,
        ),
    ] {
        let (nodes, failed) = import::parse(data)?;
        assert_eq!((nodes.len(), failed), (valid, rejected));
        for n in nodes {
            config::outbound(&n)?;
        }
    }
    let mixed = include_str!("../../tests/fixtures/share_links/bad_lines.txt");
    let (accepted, rejected) = import::parse(mixed)?;
    assert!(rejected > 0);
    assert_eq!(accepted.len() + rejected, mixed.lines().count());
    let c = fresh()?;
    for invalid in ["", "   \n\t", "invalid text without a scheme"] {
        assert!(storage::import(&c, invalid, "local", false).is_err());
    }
    Ok(())
}

#[test]
fn naive_h3_is_a_distinct_endpoint() -> Result<()> {
    let (nodes, failed) = import::parse(&format!(
        "{EXAMPLE}\n{}",
        EXAMPLE.replace("+quic", "+https")
    ))?;
    assert_eq!((nodes.len(), failed), (2, 0));
    assert_ne!(nodes[0]["fingerprint"], nodes[1]["fingerprint"]);
    let r = config::routing(&json!({}));
    let pc = config::build(&nodes[0], &r, false, false)?;
    assert_eq!(pc["outbounds"][0]["quic"], true);
    assert_eq!(pc["outbounds"][0]["udp_over_tcp"], true);
    assert_eq!(pc["route"]["rule_set"].as_array().unwrap().len(), 19);
    assert_eq!(pc["inbounds"].as_array().unwrap().len(), 1);
    let android = config::build(&nodes[0], &r, true, false)?;
    assert_eq!(android["inbounds"][1]["type"], "tun");
    let probe = config::build(&nodes[0], &r, false, true)?;
    assert!(probe["experimental"].is_null());
    assert_eq!(probe["route"]["rule_set"], json!([]));
    Ok(())
}

#[test]
fn subscription_counts_only_update_changed_owners() -> Result<()> {
    let c = fresh()?;
    let id = store_profile(
        &c,
        &json!({"name":"remote","url":"https://example.invalid"}),
    )?;
    c.execute_batch(
        "CREATE TEMP TABLE writes(id TEXT);
        CREATE TEMP TRIGGER watch_counts AFTER UPDATE OF node_count ON subscriptions
        BEGIN INSERT INTO writes VALUES (new.id); END;",
    )?;
    let writes = || c.query_row("SELECT count(*) FROM writes", [], |r| r.get::<_, i64>(0));
    let counts =
        || -> Result<Vec<i64>> { Ok(profiles(&c)?.iter().map(|p| num(&p["nodeCount"])).collect()) };
    storage::import(&c, EXAMPLE, &id, true)?;
    assert_eq!(counts()?, [0, 1]);
    assert_eq!(writes()?, 1);
    storage::import(&c, EXAMPLE, "local", false)?;
    change(&c, "saveGroup", &json!({"name":"test"}))?;
    assert_eq!(writes()?, 1);
    change(
        &c,
        "moveNodes",
        &json!({"ids":[nodes(&c)?[0]["id"]],"profileId":"local"}),
    )?;
    assert_eq!(counts()?, [1, 0]);
    assert_eq!(writes()?, 3);
    c.execute("UPDATE subscriptions SET node_count=7 WHERE id='local'", [])?;
    recount(&c)?;
    assert_eq!(counts()?, [1, 0]);
    assert_eq!(writes()?, 5);
    Ok(())
}

#[test]
fn invalid_refresh_does_not_erase_subscription() -> Result<()> {
    let c = fresh()?;
    let id = store_profile(
        &c,
        &json!({"name":"example","url":"https://example.invalid/sub","enabled":true}),
    )?;
    storage::import(&c, EXAMPLE, &id, true)?;
    assert!(storage::import(&c, "not a subscription", &id, true).is_err());
    assert_eq!(nodes(&c)?.len(), 1);
    assert_eq!(storage::import(&c, EXAMPLE, "local", false)?["skipped"], 1);
    Ok(())
}

#[test]
fn backup_preserves_tls_and_rejects_wrong_password() -> Result<()> {
    let c = fresh()?;
    storage::import(&c, EXAMPLE, "local", false)?;
    let original = nodes(&c)?;
    let content = backup::export(&c, "test passphrase")?;
    assert!(!content.contains("edge.example"));
    assert!(backup::restore(&c, &content, "wrong").is_err());
    assert_eq!(nodes(&c)?.len(), 1);
    c.execute("DELETE FROM nodes", [])?;
    backup::restore(&c, &content, "test passphrase")?;
    assert_eq!(nodes(&c)?[0]["id"], original[0]["id"]);
    Ok(())
}

#[test]
fn import_formats_and_rules() -> Result<()> {
    let (a,_)=import::parse("proxies:\n  - {type: ss, server: edge.example, port: 443, cipher: aes-256-gcm, password: pw, name: Example}")?;
    assert_eq!(a.len(), 1);
    let (b, _) = import::parse(&import::share(&a[0])?)?;
    assert_eq!(a[0]["id"], b[0]["id"]);
    let (v2, _) = import::parse(
        r#"[{"ConfigType":12,"Address":"test.invalid","Port":443,"Password":"pw","ProtoExtra":"{\"NaiveQuic\":true}","Cert":"PEM"}]"#,
    )?;
    assert_eq!(config::outbound(&v2[0])?["tls"]["certificate"], "PEM");
    assert!(import::quic(&v2[0]));
    let mut r = config::routing(&json!({"routing.rules":"[]"}));
    assert_eq!(r["rules"], json!([]));
    r["mixedPort"] = json!(9090);
    assert!(config::validate(&r).is_err());
    Ok(())
}

#[cfg(windows)]
#[test]
fn pipe_matches_host() {
    assert!(
        platform::pipe_name(std::path::Path::new(r"D:\project\clash-halo\.tmp\rt\data"))
            .ends_with("-a8b226546c3c1b3a")
    );
}

#[test]
#[ignore = "HALO_TEST_DB 指定只读数据库"]
fn existing_database() -> Result<()> {
    use rusqlite::{Connection, OpenFlags};
    let original = Connection::open_with_flags(
        std::env::var("HALO_TEST_DB")?,
        OpenFlags::SQLITE_OPEN_READ_ONLY,
    )?;
    let mut c = Connection::open_in_memory()?;
    rusqlite::backup::Backup::new(&original, &mut c)?.run_to_completion(
        128,
        std::time::Duration::from_millis(10),
        None,
    )?;
    c.execute_batch(include_str!("schema.sql"))?;
    recount(&c)?;
    let list = nodes(&c)?;
    for p in profiles(&c)? {
        let expected = list.iter().filter(|n| n["profileId"] == p["id"]).count();
        assert_eq!(num(&p["nodeCount"]), expected as i64);
    }
    let r = config::routing(&settings(&c)?);
    let mut matches = 0;
    for n in &list {
        if n["fingerprint"] == import::fingerprint(n) {
            matches += 1
        }
        let doc = config::build(n, &r, false, false)?;
        assert_eq!(doc["outbounds"][0]["type"], n["protocol"]);
        if import::quic(n) {
            assert_eq!(doc["outbounds"][0]["quic"], true);
            assert_eq!(
                doc["outbounds"][0]["tls"]["certificate"],
                n["tls"]["certificatePem"]
            );
        }
    }
    println!(
        "节点 {}，身份一致 {}，订阅 {}",
        list.len(),
        matches,
        profiles(&c)?.len()
    );
    assert_eq!(matches, list.len());
    Ok(())
}

#[test]
fn transport_specific_reachability() {
    for protocol in ["hysteria2", "tuic"] {
        assert!(network::udp_transport(&json!({"protocol":protocol})))
    }
    assert!(network::udp_transport(
        &json!({"protocol":"naive","extras":{"v2rayn":{"naiveQuic":true}}})
    ));
    assert!(!network::udp_transport(
        &json!({"protocol":"naive","extras":{"v2rayn":{"naiveQuic":false}}})
    ));
    assert!(!network::udp_transport(
        &json!({"protocol":"vmess","transport":{"kind":"ws"}})
    ));
}

#[test]
fn routing_storage_contract() -> Result<()> {
    let db = fresh()?;
    db.execute_batch(
        r#"INSERT INTO settings(key,value) VALUES
         ('routing.mixedPort','17890'),('routing.fakeIp.v1','0'),
         ('routing.lanCidrs.v1','["192.0.2.0/24"]'),('routing.rules','[]');"#,
    )?;
    let mut route = config::routing(&storage::settings(&db)?);
    assert_eq!(route["mixedPort"], 17890);
    assert_eq!(route["fakeIp"], false);
    assert_eq!(route["lanCidrs"], json!(["192.0.2.0/24"]));
    assert_eq!(route["rules"], json!([]));
    route["mixedPort"] = json!(27890);
    route["fakeIp"] = json!(true);
    route["lanCidrs"] = json!(["198.51.100.0/24"]);
    config::save_routing(&db, &route)?;
    for (key, expected) in [
        ("routing.mixedPort", "27890"),
        ("routing.fakeIp.v1", "1"),
        ("routing.lanCidrs.v1", r#"["198.51.100.0/24"]"#),
        ("routing.rules", "[]"),
    ] {
        let raw: String = db.query_row("SELECT value FROM settings WHERE key=?1", [key], |r| {
            r.get(0)
        })?;
        assert_eq!(raw, expected, "{key}");
    }
    route["mixedPort"] = route["clashApiPort"].clone();
    assert!(config::save_routing(&db, &route).is_err());
    assert_eq!(storage::get(&db, "routing.mixedPort", "")?, "27890");
    Ok(())
}
