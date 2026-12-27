use super::http::{Request, Response};
use super::*;
use anyhow::bail;
use std::{
    future::Future,
    sync::{
        atomic::{AtomicUsize, Ordering},
        Arc,
    },
};

fn run<T>(future: impl Future<Output = T>) -> T {
    tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .build()
        .unwrap()
        .block_on(future)
}
struct Fake(Vec<(&'static str, u16, &'static str, &'static str)>);
impl Http for Fake {
    async fn send(&self, url: &str, kind: Request<'_>) -> Result<Response> {
        let Some(&(_, code, body, location)) =
            self.0.iter().find(|(pattern, ..)| url.contains(pattern))
        else {
            bail!("no fixture")
        };
        if url.contains("netflix.com/title/") {
            assert!(matches!(kind, Request::NoRedirect))
        }
        if url.contains("bamgrid.com/token") {
            assert!(matches!(kind, Request::DisneyExchange("A")))
        }
        if url.contains("graphql") {
            assert!(
                matches!(&kind,Request::DisneyJson(v) if v["variables"]["input"]["refreshToken"]=="R")
            )
        }
        if url.contains("token.php") {
            assert!(url.contains("device=d1"))
        }
        Ok(Response {
            code,
            url: if location.is_empty() {
                url.into()
            } else {
                location.into()
            },
            body: body.into(),
            location: (!location.is_empty()).then(|| location.into()),
        })
    }
}
fn expect(id: &str, http: Fake, status: &str, country: Option<&str>) {
    let v = run(checks::run(&http, id)).unwrap();
    assert_eq!(v.status, status, "{id}");
    assert_eq!(
        v.region.as_deref().map(normalize).as_deref(),
        country,
        "{id}"
    );
}
fn one(code: u16, body: &'static str) -> Fake {
    Fake(vec![("", code, body, "")])
}
#[test]
fn netflix_uses_cdn_catalogue_and_redirect() {
    expect("netflix", one(403, ""), "No (IP Banned By Netflix)", None);
    expect(
        "netflix",
        one(200, r#"{"targets":[{"location":{"country":"sg"}}]}"#),
        "Yes",
        Some("SG"),
    );
    for (a, b, status, country) in [
        (404, 404, "Originals Only", None),
        (403, 404, "No", None),
        (301, 404, "Yes", Some("TW")),
    ] {
        expect(
            "netflix",
            Fake(vec![
                ("api.fast.com", 500, "", ""),
                ("81280792", a, "", ""),
                ("70143836", b, "", ""),
                (
                    "80018499",
                    301,
                    "",
                    "https://www.netflix.com/tw/title/80018499",
                ),
            ]),
            status,
            country,
        )
    }
}
fn disney(body: &'static str) -> Fake {
    Fake(vec![
        ("bamgrid.com/devices", 200, r#"{"assertion":"A"}"#, ""),
        ("bamgrid.com/token", 200, r#"{"refresh_token":"R"}"#, ""),
        ("graphql", 200, body, ""),
        ("disneyplus.com", 200, "", "https://www.disneyplus.com/"),
    ])
}
#[test]
fn disney_exchanges_device_and_refresh_tokens() {
    expect(
        "disney_plus",
        disney(
            r#"{"data":{"refreshToken":{"activeSession":{"countryCode":"NL","inSupportedLocation":true}}}}"#,
        ),
        "Yes",
        Some("NL"),
    );
    expect(
        "disney_plus",
        disney(r#"{"data":[{"countryCode":"PL","inSupportedLocation":false}]}"#),
        "Soon",
        Some("PL"),
    );
    expect(
        "disney_plus",
        disney(r#"{"data":[{"countryCode":"JP","inSupportedLocation":false}]}"#),
        "Yes",
        Some("JP"),
    );
    expect(
        "disney_plus",
        one(403, ""),
        "No (IP Banned By Disney+)",
        None,
    );
    let mut h = disney("");
    h.0[2].1 = 403;
    expect("disney_plus", h, "Failed (GraphQL: 403)", None);
    let mut fallback = disney("bad json");
    fallback.0[3].2 = r#"{"region":"ALISG"}"#;
    expect("disney_plus", fallback, "Yes", Some("ALISG"));
}
#[test]
fn youtube_and_prime_require_page_markers() {
    expect(
        "youtube_premium",
        one(200, r#""GL":"DE" Premium is not available in your country"#),
        "No",
        Some("DE"),
    );
    expect(
        "youtube_premium",
        one(
            200,
            r#"<span id="country-code">GB</span> Ad-Free YouTube Premium"#,
        ),
        "Yes",
        Some("GB"),
    );
    expect(
        "youtube_premium",
        one(200, "<html>consent</html>"),
        "Failed",
        None,
    );
    expect(
        "prime_video",
        one(200, "var isServiceRestricted = true;"),
        "No (Service Not Available)",
        None,
    );
    expect(
        "prime_video",
        one(
            200,
            r#"{"currentTerritory":"US","isServiceRestricted":false}"#,
        ),
        "Yes",
        Some("US"),
    );
    expect("prime_video", one(200, ""), "Failed (PAGE ERROR)", None);
}
#[test]
fn ai_region_and_risk() {
    expect(
        "chatgpt",
        Fake(vec![
            ("trace", 200, "loc=HK\n", ""),
            (
                "cookie_requirements",
                403,
                r#"{"unsupported_country":true}"#,
                "",
            ),
        ]),
        "Unsupported Country/Region",
        Some("HK"),
    );
    expect("claude", one(200, "loc=CN\n"), "No", Some("CN"));
    expect("claude", one(200, "ip=1.2.3.4\nloc=JP"), "Yes", Some("JP"));
    expect("gemini", one(200, r#",2,1,200,"KOR""#), "Yes", Some("KR"));
    expect("gemini", one(200, r#"x,2,1,200,\"HKG\""#), "No", Some("HK"));
    expect("gemini", one(200, "consent"), "Failed", None);
    expect(
        "muse_ai",
        Fake(vec![
            ("trace", 200, "loc=US", ""),
            ("muse.ai", 200, "", "https://auth.muse.ai/login"),
        ]),
        "Risky",
        Some("US"),
    );
    expect(
        "muse_ai",
        Fake(vec![("trace", 200, "loc=TW", "")]),
        "Failed (Network Connection)",
        Some("TW"),
    );
}
#[test]
fn spotify_and_tiktok_denials_and_fallbacks() {
    expect("spotify", one(403, ""), "No", None);
    expect(
        "spotify",
        one(200, r#"{"countryCode":"gb"}"#),
        "Yes",
        Some("GB"),
    );
    expect(
        "spotify",
        Fake(vec![("", 200, "", "https://www.spotify.com/fr-fr/")]),
        "Yes",
        Some("FR"),
    );
    expect(
        "tiktok",
        one(200, r#""region":"US-CA" access denied"#),
        "No",
        Some("US"),
    );
    expect(
        "tiktok",
        Fake(vec![
            ("trace", 500, "", ""),
            ("tiktok.com/", 200, r#""region":"JP-13""#, ""),
        ]),
        "Yes",
        Some("JP"),
    );
    expect(
        "tiktok",
        Fake(vec![
            ("trace", 451, "", ""),
            ("tiktok.com/", 200, r#""region":"JP-13""#, ""),
        ]),
        "No",
        Some("JP"),
    );
}
#[test]
fn distinct_bilibili_titles_and_bahamut_playback() {
    for (id, title) in [
        ("bilibili_cn", "ep_id=307247"),
        ("bilibili_hk", "ep_id=183799"),
    ] {
        for (body, status) in [
            (r#"{"code":0}"#, "Yes"),
            (r#"{"code":-10403}"#, "No"),
            (r#"{"code":-412}"#, "Failed"),
            ("invalid", "Failed"),
        ] {
            expect(id, Fake(vec![(title, 200, body, "")]), status, None)
        }
    }
    for (token, status, region) in [
        (r#"{"animeSn":37783}"#, "Yes", Some("TW")),
        (r#"{"error":"region"}"#, "No", None),
    ] {
        expect(
            "bahamut",
            Fake(vec![
                ("getdeviceid", 200, r#"{"deviceid":"d1"}"#, ""),
                ("token.php", 200, token, ""),
                ("gamer.com.tw/", 200, r#"<body data-geo="TW">"#, ""),
            ]),
            status,
            region,
        )
    }
}
fn snapshot() -> V {
    json!({"coreState":"running","activeNodeId":"a","mode":"rule","corePid":1})
}
fn db() -> Connection {
    let c = Connection::open_in_memory().unwrap();
    c.execute_batch(include_str!("../schema.sql")).unwrap();
    c
}
#[test]
fn refuses_missing_core_or_invalid_port() {
    assert!(Source::from_snapshot(&json!({"coreState":"stopped"}), "7890").is_err());
    assert!(Source::from_snapshot(&snapshot(), "0").is_err());
    assert!(Source::from_snapshot(&snapshot(), "65536").is_err());
}
#[test]
fn restores_legacy_sweeps_and_persists_progress_on_cancel() -> Result<()> {
    let c = db();
    set(
        &c,
        KEY,
        r#"[{"id":"claude","status":"No","region":"CN"},{"id":"old","status":"Yes"}]"#,
    )?;
    let saved = read_snapshot(&c)?;
    assert_eq!(saved["items"][4]["region"], "CN");
    assert_eq!(saved["items"].as_array().unwrap().len(), 13);
    let source = Source::from_snapshot(&snapshot(), "7890")?;
    let job = Batch::new(source.clone(), "first".into(), saved, None)?;
    let id = job.id;
    let cancel = job.cancel.clone();
    let mut state = State {
        job: Some(job),
        error: None,
    };
    state.record(
        &c,
        id,
        Some(&source),
        1,
        checks::verdict("Yes", Some("KOR")),
    )?;
    assert_eq!(state.view(&c)?["pending"].as_array().unwrap().len(), 12);
    state.finish(&c)?;
    assert!(cancel.is_cancelled());
    state.record(&c, id, Some(&source), 0, checks::verdict("Yes", None))?;
    let saved = read_snapshot(&c)?;
    assert_eq!(saved["nodeId"], "a");
    assert_eq!(saved["items"][0]["status"], "Pending");
    assert_eq!(saved["items"][1]["region"], "KR");
    let mut single = Batch::new(source.clone(), "first".into(), saved, Some("netflix"))?;
    single.record(0, checks::verdict("Originals Only", None));
    single.save(&c)?;
    let again = read_snapshot(&c)?;
    assert_eq!(again["items"][1]["region"], "KR");
    assert_eq!(again["items"][0]["status"], "Originals Only");
    let mut different = source.clone();
    different.node = "b".into();
    let next = Batch::new(different, "second".into(), again, Some("prime_video"))?;
    assert_eq!(next.snapshot["items"][0]["status"], "Pending");
    let id = next.id;
    state.job = Some(next);
    state.record(&c, id, Some(&source), 8, checks::verdict("Yes", None))?;
    assert!(state.job.is_none());
    assert!(state.error.is_some());
    assert_eq!(read_snapshot(&c)?["nodeId"], "a");
    Ok(())
}
struct Slow(Arc<AtomicUsize>);
impl Http for Slow {
    async fn send(&self, _: &str, _: Request<'_>) -> Result<Response> {
        self.0.fetch_add(1, Ordering::SeqCst);
        std::future::pending().await
    }
}
#[test]
fn limits_concurrency_and_aborts_active_requests() {
    run(async {
        let count = Arc::new(AtomicUsize::new(0));
        let mut stream = sweep(Slow(count.clone()), (0..13).collect(), TIMEOUT);
        let token = CancellationToken::new();
        let stop = token.clone();
        tokio::spawn(async move {
            tokio::time::sleep(Duration::from_millis(20)).await;
            stop.cancel()
        });
        assert!(token.run_until_cancelled(stream.next()).await.is_none());
        assert_eq!(count.load(Ordering::SeqCst), 4);
        let all: Vec<_> = sweep(Slow(count), vec![2, 4], Duration::from_millis(3))
            .collect()
            .await;
        assert_eq!(all.len(), 2);
        assert!(all.iter().all(|(_, v)| v.status == "Failed"));
    })
}
#[test]
fn requires_the_assigned_proxy() -> Result<()> {
    use std::io::{Read, Write};
    use std::net::TcpListener;
    let proxy = TcpListener::bind("127.0.0.1:0")?;
    let port = proxy.local_addr()?.port();
    let origin = TcpListener::bind("127.0.0.1:0")?;
    let url = format!("http://{}/test", origin.local_addr()?);
    let server = std::thread::spawn(move || {
        let (mut stream, _) = proxy.accept().unwrap();
        let mut buf = [0; 1024];
        let n = stream.read(&mut buf).unwrap();
        assert!(String::from_utf8_lossy(&buf[..n]).starts_with("GET http://127.0.0.1:"));
        stream
            .write_all(b"HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok")
            .unwrap();
    });
    run(async {
        let h = Transport::new(port)?;
        assert_eq!(h.send(&url, Request::Get).await?.body, "ok");
        server.join().unwrap();
        assert!(h.send(&url, Request::Get).await.is_err());
        Ok::<_, anyhow::Error>(())
    })?;
    origin.set_nonblocking(true)?;
    assert!(origin.accept().is_err());
    Ok(())
}
#[test]
#[ignore = "通过本机运行中的代理检测真实站点，不写入数据库"]
fn live_unlock() {
    run(async {
        let port = std::env::var("HALO_UNLOCK_PROXY_PORT")
            .unwrap()
            .parse()
            .unwrap();
        let mut tasks = sweep(
            Transport::new(port).unwrap(),
            (0..SERVICES.len()).collect(),
            TIMEOUT,
        );
        let mut checked = 0;
        while let Some((i, v)) = tasks.next().await {
            println!(
                "{}: {} {}",
                SERVICES[i].0,
                v.status,
                v.region.as_deref().map(normalize).unwrap_or_default()
            );
            checked += 1;
        }
        assert_eq!(checked, 13);
    })
}

#[test]
fn device_denial_is_not_a_playback_verdict() {
    expect(
        "bahamut",
        one(403, "<html>error</html>"),
        "Failed (Device: HTTP 403)",
        None,
    );
}

#[test]
fn canceled_refresh_keeps_previous_results_for_the_same_node() -> Result<()> {
    let c = db();
    let source = Source::from_snapshot(&snapshot(), "7890")?;
    let mut job = Batch::new(
        source.clone(),
        "first".into(),
        read_snapshot(&c)?,
        Some("claude"),
    )?;
    job.record(4, checks::verdict("Yes", Some("HK")));
    job.save(&c)?;
    let mut refresh = Batch::new(source, "first".into(), read_snapshot(&c)?, None)?;
    refresh.record(0, checks::verdict("Yes", Some("SG")));
    refresh.save(&c)?;
    let view = read_snapshot(&c)?;
    assert_eq!(view["items"][4]["region"], "HK");
    assert_eq!(view["items"][0]["region"], "SG");
    Ok(())
}
