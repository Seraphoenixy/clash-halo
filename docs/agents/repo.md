# 仓库约定

## 换行符

`.gitattributes` 是唯一规则来源，`core.autocrlf` 已设为 `false`。

| 类型 | 规则 |
| --- | --- |
| 源码、文档 | LF |
| `*.ps1` `*.bat` `*.cmd` | CRLF（PowerShell 解析纯 LF 脚本会出错） |
| 图片、二进制 | `binary`，不转换 |

若 `git add` 出现 `LF will be replaced by CRLF` 之类警告，说明工作区与规则不一致。
应规范化文件，而不是改配置。

规范化某个文件：

```powershell
python -c "p='path'; b=open(p,'rb').read(); open(p,'wb').write(b.replace(b'\r\n', b'\n'))"
```

然后 `git add -A` 复查警告数应为 0。

## 根目录禁止出现 `nul`

`nul` 是 Windows 保留设备名。在 bash 里写 `>nul` 会生成一个真实文件，而 Git
无法索引它：

```text
error: short read while indexing nul
error: unable to index file 'nul'
fatal: adding files failed
```

后果是**整个 `git add -A` 失败**，一个文件都进不了索引。症状：暂存区始终为空，
所有文件都显示 untracked，`git log` 显示零提交。

这不是"没人提交"，而是提交根本不可能成功。

## 日志与本地数据不进仓库

```
*.log
**/halo-core.log
**/core-output.log
**/tun-core.log
**/host.log
*.db
*.db-wal
*.db-shm
```

内核日志按**当前工作目录**写盘，所以 `halo-core.log` 会出现在仓库任意子目录，
跑一次测试就生成一个。`.gitignore` 必须用 `**/` 规则，只匹配根目录会漏。

**`.gitignore` 只对未跟踪文件生效。** 已进索引的日志需先 `git rm --cached <file>`
才会被忽略，否则规则看起来写了却没起作用。

## 界面截图不进仓库

```text
docs/images/
```

`docs/images/` 整体忽略，包括 `ui-*.png`、`ui-capture.png`、`review/**` 和
`brand-cat*.png`。截图记录的是"本机某一刻的样子"——窗口尺寸、200% 缩放、当时
的节点与订阅全在像素里，入库的代价是：每次核对界面都改一堆二进制（diff 看不出
改了什么）、文档很快挂着旧界面、几 MB 历史永久留存。

需要时现生成（脚本会自建目录，clone 后目录不存在是正常的）：

```powershell
pwsh -NoProfile -File scripts/capture-window.ps1 -Out docs/images/ui-overview.png
py -3 tools/build-icons.py        # 顺带产出 docs/images/brand-cat*.png
```

文档里可以写 `![...](images/xxx.png)`，但**必须同时说明这张图不入库**，
否则读者会以为链接坏了。`docs/设计规范.md` 开头就是这么标的。

**UI 改动的验收标准不变**：仍然要至少一次真实窗口截图确认，只是截图不再进
仓库——存到 `docs/images/`（已被忽略）即可。

## 数据位置

```text
%LOCALAPPDATA%\clash-halo\        ← Local，不是 Roaming
  clash-halo.db                   ← SQLite
  configs\active.json             ← 正在运行的内核配置
  logs\host.log                   ← 宿主日志
  runtime.json
```

表：`meta` / `subscriptions` / `subscription_groups` / `nodes` / `settings` /
`applied_config` / `import_log`。

schema v6 起 `subscriptions` 多了 `kind`（`remote` / `local`）、`group_id`、
`use_proxy`、`proxy_url` 四列，并有 `subscription_groups` 表。**「本地」是一个
真实的订阅行**（`id = 'local'`，`kind = 'local'`），因此 `nodes.profile_id IS NULL`
不再是合法状态：任何写节点的路径都会把它归到 `local`（见
`NodeRepository.insertAll`）。旧的 `profile_id IS NULL` 行由 v6 迁移一次性收养，
迁移可重复执行。

schema v8 起**节点身份是全局的**：`nodes` 的唯一索引只有 `(fingerprint)`，
一个连接全库只存一行，归属首次导入它的订阅。此前索引按
`(fingerprint, profile_id)` 隔离，重叠的聚合订阅各存一份同名不同名的副本，
手工删除会被下次刷新复活。订阅刷新（`replaceProfileNodes`）与导入
（`insertAll`）遇到指纹已归属其他订阅的节点会**跳过并报告**（跨订阅重复），
不再写第二份；订阅行的 `node_count` 是刷新后实际归属的行数，不是来源列表
长度。v8 迁移把存量重复合并为一行（保留最早 `created_at` 的行），删除数记录
在 meta `db.mergedDuplicateNodes`。同 server:port 但 SNI/uTLS/ws path 不同的
节点是指纹意义上的不同连接，**不合并**。

`nodes.port` 在版本 8 表结构中为 INTEGER，查询时显式转换为整数。

## 导入和订阅

`src-tauri/src/import.rs` 解析节点和分享内容，使用旧版连接指纹。数据库迁移测试会比对现有节点 ID 与指纹。下载逻辑在 `network.rs`，按单次覆盖、订阅偏好和来源默认值选择代理通道。无有效数据时保留原订阅内容。
