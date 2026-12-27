use super::{
    http::{Http, Request::*, Response},
    params::FAST_URL,
};
use crate::storage::{decode, s};
use anyhow::{Context, Result};
use serde_json::{json, Value as V};
use url::Url;

pub const SERVICES: [(&str, &str); 13] = [
    ("netflix", "Netflix"),
    ("disney_plus", "Disney+"),
    ("youtube_premium", "YouTube Premium"),
    ("chatgpt", "ChatGPT Web"),
    ("claude", "Claude"),
    ("gemini", "Gemini"),
    ("spotify", "Spotify"),
    ("tiktok", "TikTok"),
    ("prime_video", "Prime Video"),
    ("bilibili_cn", "哔哩哔哩大陆"),
    ("bilibili_hk", "哔哩哔哩港澳台"),
    ("bahamut", "Bahamut Anime"),
    ("muse_ai", "Muse AI"),
];
pub const FAILED: &str = "Failed";
const YES: &str = "Yes";
const NO: &str = "No";
const RISKY: &str = "Risky";
const DISNEY_BLOCKED: &str = "No (IP Banned By Disney+)";

#[derive(Debug, PartialEq)]
pub struct Verdict {
    pub status: String,
    pub region: Option<String>,
}
pub fn verdict(status: &str, region: Option<&str>) -> Verdict {
    Verdict {
        status: status.into(),
        region: region
            .map(str::trim)
            .filter(|v| !v.is_empty())
            .map(str::to_ascii_uppercase),
    }
}
fn plain(status: &str) -> Verdict {
    verdict(status, None)
}
fn region(code: &str) -> Verdict {
    verdict(YES, Some(code))
}
fn restricted(r: &Response) -> Option<&'static str> {
    match r.code {
        403 | 451 => Some(NO),
        200..=299 => None,
        _ => Some(FAILED),
    }
}
fn quoted<'a>(body: &'a str, key: &str) -> Option<&'a str> {
    let marker = format!("\"{key}\"");
    body.match_indices(&marker).find_map(|(i, _)| {
        let v = body[i + marker.len()..]
            .trim_start()
            .strip_prefix(':')?
            .trim_start()
            .strip_prefix('"')?;
        v.split_once('"').map(|(v, _)| v).filter(|v| !v.is_empty())
    })
}
fn find<'a>(v: &'a V, k: &str) -> Option<&'a V> {
    match v {
        V::Array(a) => a.iter().find_map(|x| find(x, k)),
        V::Object(o) => o
            .get(k)
            .filter(|x| !x.is_null())
            .or_else(|| o.values().find_map(|x| find(x, k))),
        _ => None,
    }
}
fn location(body: &str) -> Option<&str> {
    body.lines().find_map(|line| {
        line.strip_prefix("loc=")
            .map(str::trim)
            .filter(|v| !v.is_empty())
    })
}
async fn trace(http: &impl Http, url: &str) -> Option<String> {
    let r = http.send(url, Get).await.ok()?;
    location(&r.body).map(str::to_ascii_uppercase)
}
fn path_country(raw: &str) -> Option<String> {
    let url = Url::parse("https://www.netflix.com/")
        .ok()?
        .join(raw)
        .ok()?;
    let code = url
        .path_segments()?
        .find(|v| !v.is_empty())?
        .split('-')
        .next()?;
    (code.len() == 2 && code.bytes().all(|b| b.is_ascii_alphabetic()))
        .then(|| code.to_ascii_uppercase())
}

async fn netflix(h: &impl Http) -> Result<Verdict> {
    if let Ok(r) = h.send(FAST_URL, Get).await {
        if r.code == 403 {
            return Ok(plain("No (IP Banned By Netflix)"));
        }
        let body = decode(&r.body);
        let country = s(&body["targets"][0]["location"]["country"]);
        if r.ok() && !country.is_empty() {
            return Ok(region(country));
        }
    }
    let (a, b) = futures_util::future::join(
        h.send("https://www.netflix.com/title/81280792", NoRedirect),
        h.send("https://www.netflix.com/title/70143836", NoRedirect),
    )
    .await;
    let (a, b) = (a?.code, b?.code);
    if a == 404 && b == 404 {
        return Ok(plain("Originals Only"));
    }
    if [a, b].iter().any(|c| matches!(c, 403 | 451)) {
        return Ok(plain(NO));
    }
    if ![a, b].iter().any(|c| matches!(c, 200 | 301)) {
        return Ok(plain(&format!("Failed (状态码: {a}_{b})")));
    }
    let Ok(r) = h
        .send("https://www.netflix.com/title/80018499", NoRedirect)
        .await
    else {
        return Ok(plain("Yes (但无法获取区域)"));
    };
    let code = r.location.as_deref().and_then(path_country);
    Ok(if let Some(code) = code {
        region(&code)
    } else if r.ok() || r.location.as_deref().is_some_and(|l| l.contains("/title/")) {
        region("US")
    } else {
        plain("Yes (但无法获取区域)")
    })
}
async fn disney_fallback(h: &impl Http, reason: &str) -> Verdict {
    if let Ok(r) = h.send("https://www.disneyplus.com/", Get).await {
        if r.ok() && !unavailable(&r.url) {
            if let Some(code) = quoted(&r.body, "region") {
                return region(code);
            }
        }
    }
    plain(reason)
}
fn unavailable(url: &str) -> bool {
    url.contains("preview") || url.contains("unavailable")
}
async fn disney(h: &impl Http) -> Result<Verdict> {
    let parameters = json!({
        "deviceFamily":"browser",
        "applicationRuntime":"chrome",
        "deviceProfile":"windows",
        "attributes":{}
    });
    let device = h
        .send(
            "https://disney.api.edge.bamgrid.com/devices",
            DisneyJson(parameters),
        )
        .await?;
    if device.code == 403 {
        return Ok(plain(DISNEY_BLOCKED));
    }
    let data = decode(&device.body);
    let Some(assertion) = data["assertion"].as_str().filter(|v| !v.is_empty()) else {
        return Ok(plain("Failed (Cannot extract assertion)"));
    };
    let exchange = h
        .send(
            "https://disney.api.edge.bamgrid.com/token",
            DisneyExchange(assertion),
        )
        .await?;
    if exchange.code == 403
        || exchange.body.contains("forbidden-location")
        || exchange.body.contains("403 ERROR")
    {
        return Ok(plain(DISNEY_BLOCKED));
    }
    let token = decode(&exchange.body);
    let Some(refresh) = token["refresh_token"].as_str().filter(|v| !v.is_empty()) else {
        return Ok(plain(&format!(
            "Failed (Cannot extract refresh token: {})",
            exchange.code
        )));
    };
    let landing = h.send("https://disneyplus.com", Get).await;
    let mutation = json!({
        "query":"mutation refreshToken($input: RefreshTokenInput!) { refreshToken(refreshToken: $input) { activeSession { sessionId } } }",
        "variables":{"input":{"refreshToken":refresh}}
    });
    let response = h
        .send(
            "https://disney.api.edge.bamgrid.com/graph/v1/device/graphql",
            DisneyJson(mutation),
        )
        .await?;
    if !response.ok() || response.body.is_empty() {
        return Ok(disney_fallback(h, &format!("Failed (GraphQL: {})", response.code)).await);
    }
    let Ok(graph) = serde_json::from_str::<V>(&response.body) else {
        return Ok(disney_fallback(h, "Failed (Invalid GraphQL Response)").await);
    };
    let Some(code) = find(&graph, "countryCode")
        .and_then(V::as_str)
        .filter(|c| !c.is_empty())
    else {
        return Ok(disney_fallback(h, NO).await);
    };
    if code.eq_ignore_ascii_case("JP") {
        return Ok(region(code));
    }
    if landing.as_ref().is_ok_and(|r| unavailable(&r.url)) {
        return Ok(verdict(NO, Some(code)));
    }
    Ok(
        match find(&graph, "inSupportedLocation").and_then(V::as_bool) {
            Some(true) => region(code),
            Some(false) => verdict("Soon", Some(code)),
            None => verdict(
                &format!("Failed (Unknown region status for {code})"),
                Some(code),
            ),
        },
    )
}
fn youtube(r: &Response) -> Verdict {
    let body = &r.body;
    let code = ["GL", "countryCode", "country_code"]
        .iter()
        .find_map(|k| quoted(body, k))
        .or_else(|| {
            let (_, tail) = body
                .split_once("id=\"country-code\"")
                .or_else(|| body.split_once("id='country-code'"))?;
            Some(tail.split_once('>')?.1.split('<').next()?.trim())
        });
    let lower = body.to_ascii_lowercase();
    let status = if lower.contains("premium is not available in your country")
        || lower.contains("premium is not available in your region")
    {
        NO
    } else if r.ok()
        && ["youtube premium", "ad-free", "\"browseid\":\"spunlimited\""]
            .iter()
            .any(|x| lower.contains(x))
    {
        YES
    } else {
        FAILED
    };
    verdict(status, code)
}
async fn chatgpt(h: &impl Http) -> Verdict {
    let code = trace(h, "https://chat.openai.com/cdn-cgi/trace").await;
    let status = match h
        .send("https://api.openai.com/compliance/cookie_requirements", Get)
        .await
    {
        Ok(r) if r.body.to_ascii_lowercase().contains("unsupported_country") => {
            "Unsupported Country/Region"
        }
        Ok(r) if r.ok() => YES,
        _ => FAILED,
    };
    verdict(status, code.as_deref())
}
fn gemini(r: &Response) -> Verdict {
    let code = r.body.split(",2,1,200,").skip(1).find_map(|tail| {
        let country = tail.trim_start_matches(['\\', '"']).get(..3)?;
        country
            .bytes()
            .all(|b| b.is_ascii_uppercase())
            .then_some(country)
    });
    match code {
        Some(c) => verdict(
            if matches!(
                c,
                "CHN" | "RUS" | "BLR" | "CUB" | "IRN" | "PRK" | "SYR" | "HKG" | "MAC"
            ) {
                NO
            } else {
                YES
            },
            Some(c),
        ),
        None => plain(FAILED),
    }
}
fn spotify(r: &Response) -> Verdict {
    let code = path_country(&r.url);
    let region = code.as_deref().or_else(|| quoted(&r.body, "countryCode"));
    let status = restricted(r).unwrap_or_else(|| {
        if r.body
            .to_ascii_lowercase()
            .contains("not available in your country")
        {
            NO
        } else {
            YES
        }
    });
    verdict(status, region)
}
async fn tiktok(h: &impl Http) -> Verdict {
    let mut result = plain(FAILED);
    for address in [
        "https://www.tiktok.com/cdn-cgi/trace",
        "https://www.tiktok.com/",
    ] {
        let Ok(r) = h.send(address, Get).await else {
            continue;
        };
        let lower = r.body.to_ascii_lowercase();
        let blocked = [
            "access denied",
            "not available in your region",
            "tiktok is not available",
        ]
        .iter()
        .any(|m| lower.contains(m));
        let code = quoted(&r.body, "region")
            .and_then(|v| v.split('-').next())
            .or_else(|| location(&r.body));
        let status = restricted(&r).unwrap_or(if blocked { NO } else { YES });
        if result.status != NO {
            result.status = status.into()
        }
        if result.region.is_none() {
            result.region = code.map(str::to_ascii_uppercase)
        }
        if result.region.is_some() && result.status != FAILED {
            break;
        }
    }
    result
}
fn prime_video(r: &Response) -> Verdict {
    let code = quoted(&r.body, "currentTerritory");
    let marker = r
        .body
        .split_once("isServiceRestricted")
        .map(|(_, v)| v.trim_start_matches(['"', '\'', ' ', ':', '=']));
    if marker.is_some_and(|v| !v.starts_with("false")) {
        return verdict("No (Service Not Available)", code);
    }
    if !r.ok() {
        return verdict(restricted(r).unwrap_or(FAILED), code);
    }
    code.map(region)
        .unwrap_or_else(|| plain("Failed (PAGE ERROR)"))
}
async fn bilibili(h: &impl Http, mainland: bool) -> Result<Verdict> {
    let url = if mainland {
        "https://api.bilibili.com/pgc/player/web/playurl?avid=82846771&qn=0&type=&otype=json&ep_id=307247&fourk=1&fnver=0&fnval=16&module=bangumi"
    } else {
        "https://api.bilibili.com/pgc/player/web/playurl?avid=18281381&cid=29892777&qn=0&type=&otype=json&ep_id=183799&fourk=1&fnver=0&fnval=16&module=bangumi"
    };
    let r = h.send(url, Get).await?;
    Ok(plain(match decode(&r.body)["code"].as_i64() {
        Some(0) if r.ok() => YES,
        Some(-10403) => NO,
        _ => FAILED,
    }))
}
async fn bahamut(h: &impl Http) -> Result<Verdict> {
    let r = h
        .send("https://ani.gamer.com.tw/ajax/getdeviceid.php", Bahamut)
        .await?;
    if !r.ok() {
        return Ok(plain(&format!("Failed (Device: HTTP {})", r.code)));
    }
    let device = quoted(&r.body, "deviceid").context("缺少设备标识")?;
    let mut url = Url::parse("https://ani.gamer.com.tw/ajax/token.php?adID=89422&sn=37783")?;
    url.query_pairs_mut().append_pair("device", device);
    let token = h.send(url.as_str(), Bahamut).await?;
    if !token.ok() {
        return Ok(plain(&format!("Failed (Token: HTTP {})", token.code)));
    }
    if !token.body.contains("animeSn") {
        return Ok(plain(NO));
    }
    let page = h.send("https://ani.gamer.com.tw/", Bahamut).await.ok();
    let code = page
        .as_ref()
        .and_then(|p| p.body.split_once("data-geo=\"")?.1.split('"').next());
    Ok(verdict(YES, code))
}
async fn muse(h: &impl Http) -> Verdict {
    let code = trace(h, "https://www.cloudflare.com/cdn-cgi/trace").await;
    let status = match h.send("https://muse.ai", Get).await {
        Err(_) => "Failed (Network Connection)",
        Ok(r)
            if r.url.starts_with("https://auth.muse.ai/")
                || r.body.contains("Sorry, something went wrong")
                || r.body.contains("static.facebook.com/images/logos") =>
        {
            RISKY
        }
        Ok(r) => restricted(&r).unwrap_or(YES),
    };
    verdict(status, code.as_deref())
}
pub async fn run(h: &impl Http, id: &str) -> Result<Verdict> {
    Ok(match id {
        "netflix" => netflix(h).await?,
        "disney_plus" => disney(h).await?,
        "youtube_premium" => youtube(&h.send("https://www.youtube.com/premium?hl=en", Get).await?),
        "chatgpt" => chatgpt(h).await,
        "claude" => {
            let c = trace(h, "https://claude.ai/cdn-cgi/trace")
                .await
                .context("缺少地区")?;
            let status = if matches!(
                c.as_str(),
                "AF" | "BY" | "CN" | "CU" | "HK" | "IR" | "KP" | "MO" | "RU" | "SY"
            ) {
                NO
            } else {
                YES
            };
            verdict(status, Some(&c))
        }
        "gemini" => gemini(&h.send("https://gemini.google.com", Get).await?),
        "spotify" => spotify(
            &h.send(
                "https://www.spotify.com/api/content/v1/country-selector?platform=web&format=json",
                Get,
            )
            .await?,
        ),
        "tiktok" => tiktok(h).await,
        "prime_video" => prime_video(&h.send("https://www.primevideo.com", Get).await?),
        "bilibili_cn" | "bilibili_hk" => bilibili(h, id == "bilibili_cn").await?,
        "bahamut" => bahamut(h).await?,
        "muse_ai" => muse(h).await,
        _ => anyhow::bail!("未知检测项"),
    })
}
