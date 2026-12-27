# 测试

架构迁移运行全量回归。其他改动限定在受影响的模块，使用 PowerShell 7。

```powershell
pwsh -NoProfile -File scripts/test.ps1 -Suite all
pwsh -NoProfile -File scripts/test.ps1 -Suite ui
pwsh -NoProfile -File scripts/test.ps1 -Suite rust -Filter naive_h3
pwsh -NoProfile -File scripts/test.ps1 -Suite go -Target ./internal/app -Filter '^TestProbe'
```

现有数据库兼容测试需要显式指定只读数据库。测试使用内存副本。

```powershell
. ./scripts/toolchain.ps1
$env:HALO_TEST_DB="$env:LOCALAPPDATA\clash-halo\clash-halo.db"
cargo test --manifest-path src-tauri/Cargo.toml --lib -- --include-ignored
```

新增行为需要测试与反向验证。UI 发布前在真实窗口使用 `scripts/capture-window.ps1`，截图放入 `docs/images/`，保持 Git 忽略。Android 需分别核对 APK、VPN 授权和真机转发。

## 工程资料检查

从仓库根目录执行 `npm run review:impact` 核对当前差异。可追加 `-- --path 文件`、`-- --id REQ-004` 或 `-- --base HEAD`。完整检查运行 `npm run check:consistency`，与 CI 共用入口。`npm run check:docs` 单独核对资料并渲染 Mermaid 图，不运行产品测试。

`scripts/quality/trace.py` 从 Git 工作区枚举 Go 测试函数、Rust 测试属性、Vitest 声明和 Python 测试方法，再逐项读取 `cases.json` 的文件及用例名标注。参数化用例按声明登记。仅工程检查写明检查对象。新增测试注册形式时先扩展发现规则和反例。报告中的 `tests` 是声明数，`engineeringCases` 单列工程检查，`requirementsWithoutCases` 列出尚无用例关联的条款。关联只能定位已有断言，未执行、忽略或需真机的测试不能计入本次通过数。

## Windows 真实 TUN 回归

已安装 TUN 服务时，先运行待测宿主并启动普通内核，关闭 TUN，等待测速任务结束。
服务需要处于空闲状态且运行时版本满足当前宿主要求。以下命令在独立的 PowerShell 7 会话中运行。

```powershell
. ./scripts/toolchain.ps1
$env:HALO_MIHOMO = (Resolve-Path 'prototype/bin/mihomo.exe').Path
$env:HALO_TUN_E2E = '1'
$env:HALO_TUN_E2E_DIR = Join-Path $env:LOCALAPPDATA 'clash-halo'
$env:HALO_PROBE_EGRESS_NET = '1'
& $go -C native/windows test -count=1 -v -timeout 10m -run '^TestTunEndToEnd$' ./e2e
```

测试通过当前宿主开启严格路由，检查提权进程、网卡地址和默认路由。绑定网卡源地址的 HTTPS 请求应成功，网卡字节计数应增加。随后在同一会话验证 DNS 中继、物理出口、延迟、原始 TCP 和下载。任一子测试跳过均视为失败。

结束时核对网卡删除、提权进程退出、原节点和系统代理恢复。已有服务不会被卸载。未安装服务时，只有省略 `HALO_TUN_E2E_DIR` 才会使用测试目录安装临时服务，安装和卸载均需要 Windows 授权。
