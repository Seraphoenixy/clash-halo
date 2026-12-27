# 命令行导入与分组

`src-tauri/src/cli.rs` 与界面共用 Rust 节点解析、数据库和网络模块。使用 `scripts/build-windows.ps1` 生成 `halo-cli.exe`。

## 数据目录

命令行先检查显式数据库文件和目录参数，均未指定时使用应用默认路径。

| 优先 | 来源 |
| --- | --- |
| 1 | `--db <文件>`（直接指定数据库） |
| 2 | `--dir <目录>` |
| 3 | 环境变量 `HALO_DATA_DIR` |
| 4 | 可执行文件旁的 `portable.flag` → `<exe 目录>/user-data` |
| 5 | `%LOCALAPPDATA%\clash-halo` |

仅在程序目录存在 `portable.flag` 时使用便携目录。

## 命令

```powershell
# 列出订阅与节点
halo-cli sub list
halo-cli nodes list
halo-cli nodes list --sub 机场A --json

# 添加订阅：默认立即下载并写入节点
halo-cli sub add "https://example.com/sub" --name 机场A
halo-cli sub add "https://example.com/sub" --no-fetch   # 只加条目

# 更新（失败时保留旧节点，只在订阅行上记错误）
halo-cli sub update 机场A
halo-cli sub update --all

# 经本机内核的代理端口下载：直连下不动的订阅源用这个
halo-cli sub add "https://example.com/sub" --name 机场A --proxy 127.0.0.1:7890
halo-cli sub update 机场A --via-proxy     # 本次强制走代理，不改偏好
halo-cli sub update --all --via-proxy

# 删除（默认把节点归入「本地」订阅，避免代理突然断掉）
halo-cli sub remove 机场A
halo-cli sub remove 机场A --purge-nodes

# 订阅集合（单层分组）
halo-cli groups list
halo-cli groups add 工作
halo-cli groups rename 工作 公司      # 改名，成员与订阅都不变
halo-cli groups assign 机场A 工作
halo-cli groups assign 机场A none      # 移回未分组
halo-cli groups remove 工作            # 只删分组，订阅保留

# 从本地文件导入节点（Clash YAML / sing-box / v2rayN / Base64 / 分享链接）
halo-cli import .\nodes.txt
```

选择器可以是订阅 **id**、**完整名称**，或唯一的名称/URL 片段；命中多条时报错并列出
候选，不猜。

其他选项：`--proxy <地址>`、`--via-proxy`、`--timeout <秒>`（默认 30 秒）、`--json`、`--help`、`--version`。
