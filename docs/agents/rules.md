# 分流规则与内置规则集

规则页的分流来自 Clash Verge Rev 的实测配置（18 个规则集）与本项目维护的
「中国大陆服务」集：共 19 个规则集、38,053 条条目，按 `rule_set` 引用后交给
Mihomo 匹配。

## 数据从哪来

`src-tauri/src/rules.json` 是**生成文件**，不要手改：

```powershell
python tools/gen_builtin_rulesets.py
```

脚本读 `%APPDATA%\io.github.clash-verge-rev.clash-verge-rev\clash-verge.yaml` 的
`rule-providers` 段，把每个 provider 转成 Halo 内联规则集。参考配置变了
就重跑一次，diff 会直接显示哪些条目增减。

`geosite-cn` 不在参考配置里，由 `tools/data/cn_services.txt` 维护：每行一个域名
后缀，生成器统一转成 `domain_suffix` 并与 Verge 的 18 个集合一起写入同一个文件。
清单按服务归组（腾讯、阿里、字节、百度、京东、网易、美团等），`cn` 顶级域也在
其中，覆盖所有 `.cn` 站点。国际版站点（`tiktok.com`、`bilibili.tv`、`trip.com`）
不收录，它们仍走代理。

## Fake-IP 与 geoip-cn 的关系

Halo 文档使用 `sniff` 标记前置直连规则的结束位置。之后的用户 IP 规则
和 GeoIP 规则集允许 Mihomo 按需解析。前置 DNS 地址、内网和私网网段
使用 `no-resolve`。Fake IP 使用 `198.18.0.1/15`，本机与私有域名
通过 `fake-ip-filter-mode: rule` 排除。

`geosite-cn` 不是这个匹配问题的替代修法，它补的是 IP 表的两个缺口：

1. 国内服务的地址不一定落在中国大陆 IP 表内（海外 CDN、anycast、云厂商多地域）。
   按 IP 判定会把这类连接送进代理；按域名判定不受落地地址影响。
2. IP 规则可能触发解析，域名集合可以直接匹配。

代价是白名单只覆盖列出的服务，长尾仍由 `geoip-cn` 兜底。两者是互补关系，不是
二选一。`geosite-cn` 放在目录首位，先于 YouTube、Bilibili、Apple 等按服务划分的
集合：`apple.com.cn`、`icloud.cn`、`bilibili.com` 命中中国集合走直连，而不是被
后面的代理集合捕获。`geosite-bilibili` 的默认动作也改为直连，使规则行与实际结果
一致。

### DNS 规则里的本地名称

开启 Fake-IP 时，DNS 规则在 `query_type: A → fakeip` 之前先放两条：

- `rule_set: geosite-private → local`：私网域名、`localhost`、`*.local` 与路由器
  名称按真实结果返回；合成地址会让客户端连到隧道而不是本机。
- `domain_regex: ^localhost\. → local`：客户端用 `localhost.<域名>` 访问本机端口，
  例如微信的 `localhost.weixin.qq.com:13017`。`geosite-private` 只列了其中两个，
  未列出的名字此前被解析成 `198.18.x.x`，日志表现为 `actively refused`。

`local` 解析器的地址是纯 IPv4 时会被升级为同一地址的 DoH（`https://<ip>/dns-query`）。
明文 UDP 在 TUN 的 `strict_route` 下最容易在网卡重连后被丢弃，日志表现为
`exchange4: context deadline exceeded` 而代理仍可用。

## 规则生效的前提

内置规则只在「规则」模式下参与匹配，全局模式的 `route.final` 是代理。路由重应用
不带 `nodeId` 时必须保留快照里的 `activeNodeId`。清空它会让下一次模式切换跳过
`reapplyRoutingIfPossible`，界面显示规则模式而运行配置仍停留在旧模式。

## Mihomo 内联规则

`native/mihomo/routing.go` 将 Halo 文档的 `route.rule_set` 转为
`rule-providers`，类型为 `inline`。域名和 IP 分别使用 `domain` 与
`ipcidr`，域名后缀转为 `+.example.org`。构建时不依赖远端规则下载。

## 验证方式

```powershell
pwsh -NoProfile -File scripts/test.ps1 -Suite config
.tools/go/bin/go.exe -C native/mihomo test ./...
```

手动验证可调用 `native/mihomo/cmd/render`，再用 `mihomo -t` 校验实际文档。

## 规则数量与体积的关系

| 集合 | 条目 | 内联体积 |
| --- | --- | --- |
| 中国大陆服务 | 225 | 4 KB |
| Netflix | 24 | 0.5 KB |
| Telegram | 21 | 0.4 KB |
| AI 服务 | 179 | 3.5 KB |
| Google | 898 | 15.8 KB |
| 中国大陆 IP | 9,651 | 169 KB |
| 地理定位/广告 | 22,891 | 369 KB |

规则集下拉里直接显示条目数，因为 24 与 22,891 是"几乎免费"和"配置明显变大"的
区别，用户在选择时就应该看得到。

## 初始规则

Rust 在没有 `routing.rules` 设置时使用 19 条默认规则。已保存的空列表保持为空。
`geosite-cn`、`geosite-bilibili`、`geosite-private`、`geoip-private` 和 `geoip-cn` 默认直连，其余默认经代理。修改后通过 `routing` 调用应用并持久化。
