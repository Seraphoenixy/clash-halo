use super::params::DISNEY_AUTH;
use anyhow::Result;
use reqwest::{header, redirect::Policy, Client, Proxy};
use serde_json::Value;
use std::{future::Future, time::Duration};

const UA:&str="Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/122.0.0.0 Safari/537.36";
const WINDOWS_UA:&str="Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/122.0.0.0 Safari/537.36";
const MAX_BODY: usize = 4 << 20;

pub(super) struct Response {
    pub code: u16,
    pub url: String,
    pub location: Option<String>,
    pub body: String,
}
impl Response {
    pub fn ok(&self) -> bool {
        (200..300).contains(&self.code)
    }
}
pub(super) enum Request<'a> {
    Get,
    NoRedirect,
    Bahamut,
    DisneyJson(Value),
    DisneyExchange(&'a str),
}

pub(super) trait Http: Sync {
    fn send(&self, url: &str, kind: Request<'_>) -> impl Future<Output = Result<Response>> + Send;
}

pub(super) struct Transport {
    standard: Client,
    no_redirect: Client,
}
impl Transport {
    pub fn new(port: u16) -> Result<Self> {
        anyhow::ensure!(port > 0, "代理端口无效");
        let build = |policy| {
            Client::builder()
                .no_proxy()
                .proxy(Proxy::all(format!("http://127.0.0.1:{port}"))?)
                .user_agent(UA)
                .timeout(Duration::from_secs(20))
                .redirect(policy)
                .build()
        };
        Ok(Self {
            standard: build(Policy::limited(8))?,
            no_redirect: build(Policy::none())?,
        })
    }
}
impl Http for Transport {
    async fn send(&self, url: &str, kind: Request<'_>) -> Result<Response> {
        use Request::*;
        // Do not forward device credentials or session data on redirects.
        let req = match kind {
            Get => self.standard.get(url),
            NoRedirect => self.no_redirect.get(url),
            Bahamut => self
                .standard
                .get(url)
                .header(header::USER_AGENT, WINDOWS_UA),
            DisneyJson(value) => self
                .no_redirect
                .post(url)
                .header(header::AUTHORIZATION, DISNEY_AUTH)
                .json(&value),
            DisneyExchange(assertion) => self
                .no_redirect
                .post(url)
                .header(header::AUTHORIZATION, DISNEY_AUTH)
                .form(&[
                    (
                        "grant_type",
                        "urn:ietf:params:oauth:grant-type:token-exchange",
                    ),
                    ("latitude", "0"),
                    ("longitude", "0"),
                    ("platform", "browser"),
                    ("subject_token", assertion),
                    (
                        "subject_token_type",
                        "urn:bamtech:params:oauth:token-type:device",
                    ),
                ]),
        };
        let mut res = req.send().await.map_err(reqwest::Error::without_url)?;
        let mut buf = Vec::new();
        while let Some(chunk) = res.chunk().await.map_err(reqwest::Error::without_url)? {
            buf.extend_from_slice(&chunk[..chunk.len().min(MAX_BODY - buf.len())]);
            if buf.len() == MAX_BODY {
                break;
            }
        }
        Ok(Response {
            code: res.status().as_u16(),
            url: res.url().to_string(),
            location: res
                .headers()
                .get(header::LOCATION)
                .and_then(|v| v.to_str().ok())
                .map(String::from),
            body: String::from_utf8_lossy(&buf).into_owned(),
        })
    }
}
