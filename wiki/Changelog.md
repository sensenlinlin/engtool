# 更新日志

## v0.1.1（2026-12-18）

### 新增

- **MQTT 协议下拉**：客户端页把 Broker 地址拆为「协议」下拉（`tcp` / `ssl` / `ws` / `wss`）+「主机[:端口]」输入，缺省端口按协议自动补全（1883 / 8883 / 8083 / 8084）；兼容粘贴完整 URL，ws/wss 默认路径 `/mqtt`。
- **macOS / Linux 发布包**：三平台一次构建并同步发布 `v0.1.1` —— Windows（安装包 / 便携 exe / 便携 zip）、macOS 通用 `EngTool-0.1.1-darwin-universal.zip`（Apple Silicon + Intel）、Linux（`engtool-0.1.1-linux-amd64.tar.gz`、`.deb`、`.rpm`）。
- **界面截图与英文文档**：`docs/screenshots/` 6 张界面截图加入仓库并在 README 展示；新增 `README.en.md` 英文说明。

### 改进与修复

- **UI 对齐**：侧栏铺满窗口高度，修复左上角空白；新增 `action()` 辅助，把按钮/复选框与带标题的输入框按同一基线对齐（探测、终端、MQTT、Modbus、IEC104 各页）。
- **Windows 探测不再弹黑框**：改用 `iphlpapi.dll` 的 `IcmpSendEcho` 在后台完成 ping（无需管理员、无子进程），回退的 `ping.exe` 也隐藏窗口；扫描只在本页显示进度、结果与错误。
- **Wiki 同步脚本**：`scripts/sync-wiki.ps1` 加 UTF-8 BOM 兼容 PowerShell 5.1、修复 stderr/管线处理并加重试；Gitee / GitHub Wiki 均可用令牌 git 推送。
- **文档**：全部页面与 Wiki 标注 AtomGit / Gitee / GitHub 三个平台均可查看、下载与提 Issue；补充临时文件说明。

---

## v0.1.0（2026-12-17）

首个可用版本。

### 新增

- **网络探测**：局域网网段扫描（ICMP ping + TCP 端口判定存活，并发/超时/端口范围可配）、单点 ping 延迟、Telnet 端口连通性与首包横幅。
- **收发终端**：串口（波特率/数据位/校验/停止位）、TCP 客户端、TCP 服务端（多客户端、广播或指定客户端）、UDP（远端可留空回复对端）。
  - 发送格式 ASCII（`\r \n \t \0 \\ \xNN` 转义）/ HEX；显示格式 ASCII / HEX / 双显。
  - 定时发送（周期可配，最小 10 ms）、断线自动重连（指数退避）、心跳。
  - 接收存盘：`.log` 全量可读日志 + `.rx` 原始接收字节流。
  - 日志环形缓冲（2000 条），界面刷新按 80 ms 合并节流。
- **MQTT**：客户端（连接/断开、订阅/发布、QoS 0/1/2、保留消息、自动重连并恢复订阅、消息与日志查看）；内嵌 MQTT Broker（mochi-mqtt，匿名连接）。
- **Modbus**：RTU / TCP 主站（01/02/03/04 读、05/06 写，后续库内提供 16 写多寄存器）；Modbus TCP / RTU 从站模拟（100 点四区，可手动修改，输入寄存器自动 +1）；帧级十六进制日志。
- **IEC104**：主站（STARTDT、总召唤、单点遥控、TESTFR、点表解析与实时刷新、报文日志）；从站模拟（默认 4 遥信 + 4 遥测，总召/遥控应答、周期或手动突发上送）。
- **工程**：MyGo Native UI 单窗口 12 页面；`go test ./...` 覆盖编解码、会话/重连/定时/存盘、探测、Modbus、IEC104、MQTT 与 UI 渲染/端到端测试；`go tool mygo build` 生成 exe 与安装包；使用手册、开发说明、Wiki 源文件与同步脚本。
- **发布**：AtomGit / Gitee / GitHub 三平台仓库同步，均发布 `v0.1.0` Release（`EngTool.exe`、`engtool-setup-0.1.0-amd64.exe`、`EngTool-v0.1.0-windows-amd64-portable.zip`）与 Wiki 页面。
- **界面修复**：MyGo 的 `.Label()` 仅作无障碍名不绘制，所有输入框 / 下拉框 / 分段控件改为显式可见字段标题。

### 已知限制

见 [协议与报文](Protocols) 末尾"已知限制汇总"与 [FAQ](FAQ)。
