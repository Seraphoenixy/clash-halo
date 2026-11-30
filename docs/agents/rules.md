# 分流规则与内置规则集

规则页的分流来自 Clash Verge Rev 的实测配置（18 个规则集）与本项目维护的
「中国大陆服务」集：共 19 个规则集、38,053 条条目，按 `rule_set` 引用后交给
sing-box 匹配。

## 数据从哪来

`packages/config/lib/src/builtin_rulesets.dart` 是**生成文件**，不要手改：

```powershell
python tools/gen_builtin_rulesets.py
```

脚本读 `%APPDATA%\io.github.clash-verge-rev.clash-verge-rev\clash-verge.yaml` 的
`rule-providers` 段，把每个 provider 转成 sing-box `inline` 规则集。参考配置变了
就重跑一次，diff 会直接显示哪些条目增减。

`geosite-cn` 不在参考配置里，由 `tools/data/cn_services.txt` 维护：每行一个域名
后缀，生成器统一转成 `domain_suffix` 并与 Verge 的 18 个集合一起写入同一个文件。
清单按服务归组（腾讯、阿里、字节、百度、京东、网易、美团等），`cn` 顶级域也在
其中，覆盖所有 `.cn` 站点。国际版站点（`tiktok.com`、`bilibili.tv`、`trip.com`）
不收录，它们仍走代理。

## Fake-IP 与 geoip-cn 的关系

默认开启 Fake-IP：A/AAAA 查询返回 `198.18.0.0/15` 内的合成地址。这不影响
`geoip-cn` 匹配域名流量：生成器在每一条 `geoip-*` 规则和用户 `ip_cidr` 规则前
插入 `{"action":"resolve"}`，路由阶段先把域名解析成真实地址，再执行 IP 规则。

实测（2026-11-28）：向内核 DNS 查询 `www.csdn.net` 得到 `198.18.0.2`，以该合成
地址发起 HTTPS，连接页显示 `host=www.csdn.net`、
`rule_set=geoip-cn => route(direct)`、链路 `direct`。
`packages/config/test/rules_test.dart` 的
`fake-IP resolves only before rules that need a destination IP` 固定了这条顺序。

`resolve` 必须显式指定 `server: local`。不指定时它按 DNS 路由规则选择解析器，
而 Fake-IP 规则匹配所有 A 查询，于是 `resolve` 拿到的是合成地址，
`geoip-*` 规则用 `198.18.x.x` 去比对中国大陆表，永远不命中。实测
`trae-api-cn.mchost.guru`：不指定时连接落到 `route.final`（代理），指定后
`router: match[27] rule_set=geoip-cn => route(direct)`。

`geosite-cn` 不是这个匹配问题的替代修法，它补的是 IP 表的两个缺口：

1. 国内服务的地址不一定落在中国大陆 IP 表内（海外 CDN、anycast、云厂商多地域）。
   按 IP 判定会把这类连接送进代理；按域名判定不受落地地址影响。
2. IP 规则先要 `resolve`，域名集合直接命中，少一次解析。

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

## 为什么是 inline，不是 local 或远程

| 方案 | 结论 |
| --- | --- |
| `type: inline` | **采用**。规则集随 `active.json` 一起下发，宿主零改动。 |
| `type: local` | 需要把规则集文件一起落地，但宿主只拷贝单个 `active.json`（`app.go` 的 `promoteConfig`）。要改 Go 与契约。 |
| 远程 provider | 让分流依赖一次网络请求：拉取失败就会退化成"全部走代理"，比固定快照更糟。这个客户端也没有 provider 拉取器。 |

代价是体积：19 个集合内联约 **648 KB**。实测（`sing-box 1.14.4`）加载 695 KB
配置约 **686 ms** 启动，可以接受。生成器**只内联被规则引用的集合**，所以只加
「AI 服务」时文档只多 3.5 KB，不是 641 KB。

## sing-box 与 mihomo 的差异（实测）

照抄 Verge 的 provider 格式会直接失败：

```text
decode config: route.rule_set[0].behavior: json: unknown field "behavior"
```

`behavior` 是 mihomo 的概念。sing-box 的规则集靠 `rules` 里的匹配键区分域名与
IP，所以生成器把 `+.suffix` / `*.suffix` 归到 `domain_suffix`、其余归到
`domain`、ipcidr 归到 `ip_cidr`。

## 验证方式

不是"JSON 看起来对"，而是让内核真的跑：

```powershell
cd packages\config
..\..\.tools\flutter\bin\dart.bat test test\ruleset_test.dart
```

- 用 `sing-box check` 校验全量内联文档（>500 KB）
- 反向验证：把 payload 换成一个 `bogus_matcher` 键，两条内核校验用例必须失败
- 端到端：起内核、把「AI 服务」指向一个死端口，`claude.ai` 得到 502 而
  `example.com` 正常 200 —— 证明规则集真的参与匹配，而不只是被解析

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

## 默认全部启用

首次启动会把 **19 个规则集各生成一条规则并全部启用**，与参考客户端的意图一致：
私网与 CN 走直连，其余走代理（本项目 `route.final` 本来就是 `proxy`，所以真正改变
行为的只有直连那几条）。

走向按 **tag** 决定，不按位置：

| 直连 | 代理 |
| --- | --- |
| `geosite-cn`、`geosite-bilibili`、`geosite-private`、`geoip-private`、`geoip-cn` | 其余 14 个 |

按 tag 而不是按列表下标，是因为目录重新生成后顺序可能变化，按下标会让私网流量
突然走代理。

### 既有安装的升级边界

新增集合不能靠「每次启动补充缺失项」下发：那等于让用户删除的规则重新出现。
`upgradeSeededRules` 只认一种情况——数据库里的列表与上一版内置的 18 条默认规则
逐项相同（id、类型、值、动作、启用状态、备注都一致）。满足时才整体替换为新的
19 条并标记需要应用；只要用户删过、改过、排序过或禁用过任何一条，就原样保留。
空数组同样保持为空。`apps/flutter/test/routing_settings_test.dart` 覆盖这三种状态。

### 三个必须守住的边界

1. **"从未设置" 与 "用户删光了" 不能混为一谈。** 只有前者种入默认值。把后者也
   种入，用户就永远删不掉规则——每次启动都会复活。测试 `a user who deleted every
   rule does not get them back` 钉住这条，反向验证：改成"空也种"后该用例立即失败。
2. **种入必须被应用一次。** 规则只写进数据库、不进内核时，界面显示 18 条已启用而
   内核只有 4 条内置规则，差异直到有人发现"规则不生效"才会暴露。`_applySeededRules`
   在连接建立、快照到达后执行一次（一次性标记，重连不会重复写配置）。
   触发点不能放在 `ensureCoreRunningForLaunch` 里：内核已在运行时它提前 return，
   而那正是热启动的常态。
3. **悬空的 `activeNodeId` 要修。** 宿主的快照里可能留着一个本机数据库已不存在的
   节点 id（节点被删或重新导入后 id 变了），`reapplyRoutingIfPossible` 会因此
   静默返回 false。现在发现失效就改选第一个可用节点。

验证方式是看内核而不是看数据库：

```powershell
curl -sS http://127.0.0.1:9090/rules
```

19 条规则集 + 4 条内置 = 23 条，`active.json` 里能看到 19 个 `rule_set`。

## 交互上的两个决定

- **票选而不是手填**：`geosite-category-ai` 这种 tag 不该让人凭记忆输入，所以
  「内置规则集」类型把输入框换成下拉。
- **切换类型清空值**：从规则集切回域名时清空，否则域名规则里会残留
  `geosite-youtube`，校验才报错，而用户已经选完了。
- 规则行显示「AI 服务 · 179 条（geosite-category-ai）」而不是裸 tag；tag 已不存在
  时显示「（已不存在）」，让人还能删掉它。
