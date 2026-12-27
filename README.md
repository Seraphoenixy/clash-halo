# Clash Halo

Windows 和 Android 共用 React、TypeScript、Vite 与 Tauri 2 界面。Rust 管理 SQLite、节点导入、订阅、分流配置和备份。两端使用 Mihomo 1.19.36。

## 需求与设计

[软件需求规格说明](docs/requirements/requirements.md) · [软件设计说明](docs/design/design.md) · [架构决策](docs/decisions/ADR-001.md)

在仓库根目录运行 `npm run review:impact -- --id REQ-004` 查看覆盖安装的设计、实现和用例。执行 `npm run check:consistency` 核对资料、源码和用例关联，并渲染图表。依赖见[工程检查](docs/design/01-架构设计/1.3-工程结构与部署.md#工程检查)。

| 阅读目的 | 文档 |
| --- | --- |
| 核对平台能力、用户操作、异常处理和验收条件 | [产品需求](docs/requirements/requirements.md) |
| 了解进程分工、数据归属、代理状态和故障恢复 | [架构与详细设计](docs/design/01-架构设计/1.1-系统架构.md) |
| 核对桌面与移动布局、组件、快捷键和批量操作 | [界面设计规范](docs/design/03-专项设计/3.4-界面设计.md) · [活动连接页](docs/design/02-详细设计/2.8-连接与流量管理.md) |
| 联调界面、Rust、Windows 宿主和 Android VPN | [通信契约](docs/design/03-专项设计/3.1-接口设计.md) · [Android 模块](native/android/README.md) |
| 排查 Windows TUN、出口探测与节点测量 | [TUN 服务设计](docs/design/03-专项设计/3.5-TUN与VPN设计.md) · [测量隔离](docs/tun-measurement-bypass.md) |

## 进程和数据

| 目录 | 职责 |
| --- | --- |
| `src` | 总览、订阅、节点、规则、站点测试、连接、日志和设置 |
| `src-tauri/src` | Tauri 命令、Rust 业务逻辑和 halo-cli |
| `native/windows` | Go 宿主、命名管道、托盘、系统代理、TUN 服务、测速与流量会话 |
| `native/mihomo` | 将两端的 Halo 配置编译成 Mihomo 文档 |
| `native/android/core` | Android arm64 原生库和 JNI 入口 |
| `native/android/vpn` | 独立 :vpn 进程、VpnService、状态文件 |
| `src-tauri/gen/android` | Android 应用工程、VpnPlugin 和系统授权接口 |

Windows 默认使用 `%LOCALAPPDATA%\clash-halo`，支持 `HALO_DATA_DIR` 和便携目录的 `portable.flag`。关闭窗口后后台继续转发流量。退出后台会停止代理并按当前系统设置决定是否还原之前的值。首次启用或更新 TUN 服务需要 Windows 管理员授权。

Android 复用应用 ID `com.clashhalo.halo` 和私有目录 `halo-data`。应用升级需满足 Android 的签名及版本要求。当前 APK 以调试密钥签名。

## 节点页快捷键

单击节点行选中该节点，双击启用。勾选复选框可以逐个增减选择。

| 快捷键 | 操作 |
| --- | --- |
| Ctrl + 单击 | 添加或取消单个节点 |
| Shift + 单击 | 按当前排序连续选择 |
| Ctrl + Shift + 单击 | 在已有选择上追加一个范围 |
| ↑ / ↓、Shift + ↑ / ↓ | 节点行获得焦点后移动选择或调整连续范围 |
| Ctrl + A | 全选当前筛选结果，包括尚未滚动到的节点 |
| Esc | 取消选择或关闭弹窗 |
| Delete | 打开删除确认框，测速期间禁用 |
| Ctrl + Z | 撤销本次会话中最近一次删除或清理 |

## 构建

使用 PowerShell 7、Node.js 24、Rust stable、Go 1.27.3。Windows 需要 MSVC、Windows SDK 和 WebView2。Android 需要 JDK 17、Android SDK 36、NDK 28.2.13676358 和 Rust 目标 `aarch64-linux-android`。

```powershell
npm ci
pwsh -NoProfile -File scripts/fetch-mihomo.ps1
pwsh -NoProfile -File scripts/test.ps1 -Suite all
# 构建 Windows 版本前，先在托盘退出后台。
pwsh -NoProfile -File scripts/build-installer.ps1
pwsh -NoProfile -File scripts/build-android.ps1
```

| 产物 | 路径 |
| --- | --- |
| Windows 运行目录 | `build/windows-x64` |
| Windows 安装程序 | `build/release/clash-halo-0.2.0-setup.exe` |
| Android arm64 APK | `build/android-arm64/app-release.apk` |

[构建与 CI](docs/agents/build.md) · [架构](docs/design/01-架构设计/1.1-系统架构.md) · [CLI](docs/agents/cli.md) · [验证记录](docs/验证记录.md)

## 许可证

项目使用 [GPL-3.0-or-later](LICENSE)。[Mihomo 源码](https://github.com/MetaCubeX/mihomo/tree/v1.19.36)与第三方组件保留各自的许可证。图标源自 clash-verge-rev 的猫头图案。发行时需同时提供对应源代码。
