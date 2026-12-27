# AGENTS.md

面向在本仓库工作的 AI 代理。**本文件只放必须每轮知道的事**；细节在
`docs/agents/`，按需读取，不要一次性全部载入。

## 这是什么

Windows 桌面代理客户端，两个进程：

```text
Tauri 2 / React (src + src-tauri)  ──命名管道 NDJSON──▶  halo-host.exe (native/windows)
                                                    └─ mihomo.exe
```

核心不变量：**运行状态只有 `halo-host.exe` 读写**，UI 一律通过管道请求；业务数据
（SQLite 节点、订阅、设置）由 Rust 业务层直接读写，宿主不链接 SQLite。详见
[docs/架构.md](docs/design/01-架构设计/1.1-系统架构.md)。UI 退出不停止代理。测速结果与 Windows 流量统计也
归宿主所有：UI 关闭不取消任务、不清空结果，宿主退出才结束会话。

Android 端没有 `halo-host`：Tauri UI 经 VpnPlugin驱动独立 `:vpn` 进程里的
libmihomo.so，状态写在应用私有目录的 `vpn-state.json`。见
[native/android/README.md](native/android/README.md)。

## 需求、设计与一致性检查

软件规格重写、建立需求与设计、维护工程资料或评审时使用 Ariadra。完整重建先核对交付对象、分册选择和验证范围，按已确认变更局部同步，只读比较不得改写原件。需求见[双端需求总入口](docs/requirements/requirements.md)，设计见[软件设计说明](docs/design/design.md)。命令在仓库根目录执行。

- 变更前执行 `npm run review:impact -- --id REQ-004` 或 `npm run review:impact -- --path src/Nodes.tsx`，按实际编号和路径替换参数。核对未登记的调用方、写入位置和失败分支。
- 行为变化同步两端适用条款、架构职责表、功能分图、专项设计及实际测试断言。新增、移动或删除文件时更新工程结构树、关联需求和实现位置。配置键、文件、默认值和回退修改同步[配置设计](docs/design/03-专项设计/3.3-配置设计.md)和提取器。用例新增或改名时同步 `scripts/quality/cases.json`。每项标注只覆盖对应断言。
- 完成后和提交前执行 `npm run review:impact`、`npm run check:consistency` 并按改动范围回归。复查未映射文件和未自动验证行为。检查依赖 Python 3.10+、Node.js 24、Edge 或 Chrome、PowerShell 7 和 Rust。详见[工程检查](docs/design/01-架构设计/1.3-工程结构与部署.md#工程检查)。项目内 `.ariadra/cli` 为固定工具副本，通用逻辑在 Ariadra 源仓库维护。

## 五条硬约束

1. **工具路径**：使用 `scripts/toolchain.ps1` 解析项目内 Go、Rust、Android 工具链。
2. **构建用 `pwsh`**（不是 Windows PowerShell 5.1），且**必须先退出正在运行的程序**，
   否则部署只完成一半
3. **测试范围按改动规模决定**，普通改动只跑受影响的包，不要全量
4. **大范围替换前先备份**，本项目曾因此删掉 260 行且无备份可恢复
5. **三种测量不能合并**：延迟、速度、连通性各自独立

## 索引

| 何时读 | 文档 |
| --- | --- |
| 要构建、部署、改 Go 二进制 | [docs/agents/build.md](docs/agents/build.md) |
| 要改 CI、发版、获取内核二进制 | [docs/agents/build.md](docs/agents/build.md#持续集成) |
| 要跑测试、用截图验证 UI | [docs/agents/testing.md](docs/agents/testing.md) |
| 要改测速 / 延迟 / 连通性相关代码 | [docs/agents/measurement.md](docs/agents/measurement.md) |
| 要处理换行符、`.gitignore`、日志、数据目录 | [docs/agents/repo.md](docs/agents/repo.md) |
| 要做脚本化批量改写 | [docs/agents/editing.md](docs/agents/editing.md) |
| 要用命令行导入订阅 / 节点 | [docs/agents/cli.md](docs/agents/cli.md) |
| 要改分流规则 / 内置规则集 | [docs/agents/rules.md](docs/agents/rules.md) |
| 要改 TUN 服务 / 安装时机 / 后端回退 | [docs/tun-service-design.md](docs/design/03-专项设计/3.5-TUN与VPN设计.md) |
| 要排查故障、怀疑上游缺陷 | [docs/agents/troubleshooting.md](docs/agents/troubleshooting.md) |

专项设计入口

- [docs/架构.md](docs/design/01-架构设计/1.1-系统架构.md) — 进程模型、状态与意图
- [docs/契约.md](docs/design/03-专项设计/3.1-接口设计.md) — 管道协议规格
- [docs/设计规范.md](docs/design/03-专项设计/3.4-界面设计.md) — 界面规范

## 代码分布

| 位置 | 职责 |
| --- | --- |
| `src` | React、TypeScript 和 Vite 界面 |
| `src-tauri/src` | Rust 业务、配置、SQLite、备份、IPC 及命令行工具 |
| `src-tauri/gen/android` | Android Tauri 应用与 VPN 插件 |
| `native/mihomo` | 两端共用的 Mihomo 配置转换 |
| `src-tauri/src/storage.rs`、`schema.sql` | SQLite schema 与仓储 |
| `native/windows` | Go 宿主，模块 `clash-halo/native/windows` |
| `native/windows/internal/contract` | 与 Rust/TypeScript 端匹配 |
| `native/android` | Android VPN 模块（`:vpn` 进程 + libmihomo.so），见其 README |

**`src-tauri/src/platform.rs`、`src/client.ts` 与 `native/windows/internal/contract` 必须同步改**，
否则 UI 连不上或读不懂。

## 验证的标准

改完要能回答"我怎么知道它生效了"，而不是"代码看起来对"：

- 新增行为：加测试 **并做反向验证**（把实现改回去，测试必须失败）
- 修复缺陷：先能复现，再修，再确认复现路径消失
- UI 改动：至少一次真实窗口截图确认

## 当前状态

仓库已有初始提交；后续改动已暂存，尚未提交。
