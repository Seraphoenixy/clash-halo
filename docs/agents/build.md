# 构建与部署

入口统一使用 PowerShell 7。依赖安装在仓库根目录执行 `npm ci`。锁文件为 `package-lock.json`、`src-tauri/Cargo.lock` 和各 Go 模块的 `go.sum`。

`scripts/toolchain.ps1` 优先使用 `.tools/go/bin/go.exe`、`.tools/cargo/bin`、`.tools/rustup`、`.tools/android/sdk` 和本地 JDK。缺少本地工具时使用系统工具。Windows 的 NDK 交叉编译设置 `CFLAGS_aarch64_linux_android=-save-temps=obj`。

## Windows

构建前从托盘退出 Clash Halo，或使用以下命令正常关闭宿主，确认进程全部退出。

```powershell
pwsh -NoProfile -File scripts/host-action.ps1 -Action host.shutdown
Get-Process -Name clash-halo,halo-host,mihomo -ErrorAction SilentlyContinue
pwsh -NoProfile -File scripts/fetch-mihomo.ps1
pwsh -NoProfile -File scripts/build-windows.ps1
pwsh -NoProfile -File scripts/build-installer.ps1 -SkipBuild
```

运行目录包含 Tauri 界面、Rust CLI、Go 宿主和服务、Mihomo 和许可证。Vite 打包的资源嵌在应用内。Windows 入口名 `clash-halo.exe` 应与 `tauri.conf.json` 和宿主托盘常量一致。安装器只清理旧程序资源，用户数据库与配置保留。应用依赖 WebView2 Runtime。

Mihomo 锁定为 v1.19.36，下载脚本验证压缩包和解压后的 SHA-256，支持 `-VerifyOnly`。TUN 服务在链接时写入内核摘要。更换版本时应同步更新 Android 模块和编译参数。修改应用版本时同步更新 package.json、Cargo.toml、锁文件、tauri.conf.json 以及 Android versionCode。

## Android

安装 JDK 17、SDK 36、NDK 28.2.13676358 与 `rustup target add aarch64-linux-android`。仓库已提交 Android 工程，不需要重新初始化。执行 `pwsh -NoProfile -File scripts/build-android.ps1`。脚本先构建 Go 原生库，再执行 Tauri Android 打包，检查 APK 中两份原生库并生成 SHA-256。当前使用调试签名。

## 持续集成

[build.yml](../../.github/workflows/build.yml) 在 Windows 完成 `npm ci` 后先执行 `npm run check:consistency`，再执行 TypeScript、Vitest、Rust 测试、Go vet 和 Go 测试。版本标签与手动触发会分别构建 Windows 安装包和 Android APK。标签发布使用草稿或更新已有发行版。

## 覆盖安装回归

运行中的旧版本应保留到安装器发出关闭请求。若构建前已退出程序，测试时先启动旧版并确认当前系统代理由它接管。安装器暂存的宿主在关闭旧版前通过管道记录状态，安装成功后新版首次启动核对并恢复。验证时只启动界面，不执行额外的开启代理命令。检查节点、配置摘要、混合端口、Windows 注册表与实际转发是否一致。
