# EngTool 工程调试工具 Wiki

EngTool 是面向工程现场调试的 Windows 桌面工具箱（Go + MyGo 原生 UI，单个 exe）：局域网扫描与 ping/telnet、串口 / TCP / UDP 原始收发、MQTT / Modbus / IEC104 主站与从站模拟、FTP 客户端/服务端。

- 仓库（三个平台均可查看代码、下载 Release、提交 Issue）：AtomGit <https://atomgit.com/sensenlin91/engtool> ｜ Gitee <https://gitee.com/sensenlin/engtool> ｜ GitHub <https://github.com/sensenlinlin/engtool>
- 下载：三平台 Release 同步发布 `v0.3.0` — Windows（安装包 / 便携 exe / 便携 zip）、macOS（`EngTool-0.3.0-darwin-universal.zip` 通用版）、Linux（tar.gz / deb / rpm）
- 界面：深色品牌侧栏 + 浅色工作区卡片、暗色日志控制台、语义色状态胶囊（v0.2.0 起）；截图见仓库 `docs/screenshots/`（README 顶部展示 8 张：网络探测、TCP 客户端、MQTT、Modbus 主站、IEC104 主站、Modbus 从站模拟、FTP 客户端、FTP 服务端）
- 问题反馈：在任一平台提交 Issue（每天 09:30 定时查看三个平台并修复）
- 源码内文档：`README.md`（中文）、`README.en.md`（English）、`docs/使用手册.md`、`docs/开发说明.md`、`docs/ROADMAP.md`（路线图）

## 页面导航

| 页面 | 内容 |
| --- | --- |
| [快速开始](Getting-Started) | 下载/构建/运行，5 分钟完成 Modbus、IEC104、MQTT、TCP 自测 |
| [使用手册](User-Guide) | 14 个页面的字段、按钮、日志格式与自测流程 |
| [架构与开发](Architecture) | 目录结构、Link/Session 抽象、UI 线程模型、FTP、扩展与发布流程、Wiki 同步规则 |
| [路线图](Roadmap) | 竞品对标（MThings / 弓口虫 / EMQX / edgeCore）、产品拆分（EngTool Bench / EngBroker / EngEdge）与每日迭代机制 |
| [协议与报文](Protocols) | Modbus / IEC104 / MQTT / FTP 的支持范围、帧格式与日志解读、已知限制 |
| [常见问题 FAQ](FAQ) | 连不上、扫不到、端口占用、存盘位置等 |
| [更新日志](Changelog) | 版本记录（随功能/修复同步） |

## 功能地图

| 分组 | 页面 | 一句话说明 |
| --- | --- | --- |
| 网络探测 | 扫描 · ping · telnet | 网段扫描（ping 或端口判定存活），单点 ping 延迟、telnet 端口与首包横幅 |
| 收发终端 | 串口 / TCP 客户端 / TCP 服务端 / UDP | ASCII/HEX、转义、定时发送、断线重连、接收存盘（.log + .rx） |
| 协议主站 | MQTT 客户端 | 订阅、发布、断线重连后自动恢复订阅，查看收到报文 |
| | Modbus RTU / ASCII / TCP 主站 | 01/02/03/04 读，05/06 写单点，15/16 批量写多线圈/多寄存器；RTU 页「串口协议」可切 RTU / ASCII，帧日志 |
| | IEC104 主站 | STARTDT、总召、单点遥控、TESTFR、点表解析 |
| 服务模拟 | MQTT Broker | 内嵌 mochi-mqtt，匿名连接 |
| | Modbus 从站 | TCP/RTU/ASCII，100 点四区模拟，可手改、输入寄存器可递增 |
| | IEC104 从站 | 4 遥信 + 4 遥测，总召/遥控/周期或手动上送 |
| 文件传输 | FTP 客户端 | 被动模式连接标准 FTP：浏览目录、新建/删除、上传下载（传输进度 + 下载断点续传）、命令日志 |
| | FTP 服务端 | 被动模式 FTP 服务器：根目录沙箱、匿名/账号、只读开关、文件列表与日志 |

## 5 分钟自测

1. **Modbus**：启动「Modbus 从站模拟」→「Modbus TCP 主站」连接 `127.0.0.1:502` → 读输入寄存器 0 起 8 个，应得 0~7；写保持寄存器 0=1234 后读保持寄存器验证；再用「写多寄存器 (16)」写 `10, 20, 30`、「写多线圈 (15)」写 `1, 0, 1, 1` 验证批量写入。ASCII：从站类型选 `Modbus ASCII` + 主站页「串口协议」选 `ASCII`，经虚拟串口对联调，日志显示可读帧文本。
2. **IEC104**：启动「IEC104 从站模拟」→「IEC104 主站」连接 `127.0.0.1:2404` → 总召 → 点表出现 IOA 1~4、1001~1004；遥控 IOA 2 合闸后，从站点表 IOA 2 变为合。
3. **MQTT**：启动「MQTT Broker」→「MQTT 客户端」连接 `tcp://127.0.0.1:1883` → 订阅 `bench/#` → 发布 `bench/test`=`hello` → 收到消息。
4. **TCP 回环**：「TCP 服务端」监听 9000，「TCP 客户端」连 `127.0.0.1:9000`，互发消息。
5. **扫描**：探测页点「填入本机网段」→ 开始扫描，查看 IP、延迟、开放端口。

## 文档维护规则

`wiki/` 目录是 Wiki 的单一来源，随代码一同提交；每次功能、字段、协议范围、限制或版本变化，必须同步更新对应 Wiki 页面并推送到 Gitee Wiki 与 GitHub Wiki（`scripts/sync-wiki.ps1`）。详见 [架构与开发](Architecture) 的"文档与 Wiki 同步"一节。
