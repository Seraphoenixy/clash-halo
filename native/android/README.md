# Android VPN

`HaloVpnService` 运行在独立的 `:vpn` 进程。Tauri 通过 Kotlin 插件 `VpnPlugin` 提交 Halo 配置。服务用 `VpnService.Builder`
建立系统隧道，JNI 向 `libmihomo.so` 传递配置、私有工作目录和文件描述符。
`native/android/core` 在配置解析成功后复制描述符，原件由服务关闭，
副本由 Mihomo 的 TUN 监听器关闭。内核通过套接字回调调用 `VpnService.protect`，
保护失败时中止该连接。启动完成前检查 TUN 状态和本地混合端口。

## 进程与配置

- 服务使用 `android:process=":vpn"` 和 `exported="false"`，启停请求按顺序处理。
- 配置经固定路径传递（两进程共享的 `getDir("halo")/config.json`），状态经同目录
  `vpn-state.json` 读取；通道与 Intent 不接受路径或命令行；`onRevoke` 置停并
  撤销 TUN，不假装仍在代理。
- 备份导出/恢复走 Storage Access Framework：`ACTION_CREATE_DOCUMENT` 让用户选择
  保存位置，`ACTION_OPEN_DOCUMENT` 选择恢复文件，内容经 `ContentResolver` 读写。
  不再写入不可访问的 `getDir("halo-data")` 私有目录；取消选择返回 null，不算失败。
  旧版本遗留的私有目录备份已一次性清理，当前版本不包含自动删除逻辑。
- `src-tauri/src/platform.rs` 发起 VPN 授权、启动和停止，检查状态时间戳及进程存活。Rust 读取原 `halo-data` 私有目录的 SQLite 数据。
- Android 测试使用独立的 TCP 测试或按节点串行切换 VPN，执行代理延迟、下载与 UDP 传输检查，结束后恢复先前节点。
- 界面使用 React、TypeScript 和 Vite。Android 应用模块位于 `src-tauri/gen/android`，JNI 服务模块位于 `native/android/vpn`。

## 状态契约

`vpn-state.json`（`getDir("halo", MODE_PRIVATE)`，仅本应用可读）：

| 字段 | 含义 |
| --- | --- |
| `state` | `Stopped` / `Starting` / `Started` / `Failed` |
| `message` | 给用户看的一句话；失败时是具体原因 |
| `pid` | 写状态的 `:vpn` 进程；`Starting`/`Started` 时用于确认它仍存活 |
| `updatedAt` | 写入时刻（毫秒）；UI 用它忽略上一次运行留下的旧状态 |

写入采用临时文件 + `rename` 原子替换。UI 通过 `ActivityManager` 查询本应用的
进程列表判断 pid 是否存活：`/proc/<pid>` 在不同 SELinux 域之间不可靠，
同 UID 也可能被 `hidepid` 挡住。`Failed` 记录保留到下一次启动或用户主动停止，
所以启动失败的原因在服务退出后仍能看到。


## 构建与验证

在仓库根目录运行下列命令。

```powershell
pwsh -NoProfile -File scripts/build-android.ps1
```

脚本从 `native/android/core/go.mod` 和 `go.sum` 解析锁定的 Mihomo v1.19.36，
使用 Go、NDK 28.2.13676358 和 `with_gvisor` 构建 arm64 的共享库。
`scripts/build-mihomo-android.ps1` 可单独构建原生库。JNI 入口由
`consumer-rules.pro` 保留。Android API 最低为 29。输出为
`build/android-arm64/app-release.apk` 及 SHA-256 文件，当前 Gradle 配置使用调试签名。

2026-12-26 已校验 APK 签名、ABI、Mihomo 共享库与 JNI 入口。未连接 Android
设备，VPN 授权、设备实际出站、停止后断开以及切换网络仍需真机验证。
