# Clash Halo 测试语料

Rust 导入测试使用分享链接、Base64、Clash YAML 和出站 JSON 样本。空输入、空白和随机文本由测试直接构造。Go 宿主和 TUN 服务共用入站配置样本。

## 目录

| 路径 | 用途 |
| --- | --- |
| `share_links/basic.txt` | 常见协议的分享链接，每行一条 |
| `share_links/bad_lines.txt` | 混合输入，检查成功数与失败数之和 |
| `share_links/base64.txt` | Base64 包裹的订阅正文 |
| `clash/yaml_basic.yaml` | Clash 风格 `proxies:` 列表 |
| `clash/yaml_bad.yaml` | 缺字段 / 类型错误 |
| `singbox/json_basic.json` | 旧版 `outbounds` 导入格式 |
| `singbox/json_bad.json` | 非法结构 |
| `halo/tun_inbound.json` | Windows 宿主与 TUN 服务使用的默认入站配置 |
