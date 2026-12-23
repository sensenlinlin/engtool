# 架构与开发

完整版见仓库 `docs/开发说明.md`，本页给出 Wiki 版要点。

## 技术栈

- **Go 1.27+**，单二进制静态发布（Windows 下 `EngTool.exe` 约 15 MB）。
- **MyGo v0.11 Native UI**：界面由 Go 描述、GPU 绘制，不启动 WebView，不需要 Bun/Node。
- **模块化单体**：一个主程序、五组 14 个页面，共享链路、编解码、重连、定时发送、日志、录制与 FTP 协议实现；后续按 `docs/ROADMAP.md` 同仓库孵化 EngBroker / EngEdge。

## 目录

```
main.go / app.go      入口、窗口（最小 1180×740）、深色品牌侧栏、touch 节流重绘
theme.go / icons.go   设计令牌与浅色工作台主题、卡片/面板/状态胶囊/深色控制台、24px 线性 SVG 图标
page_*.go             14 个页面视图与交互（含 FTP 客户端/服务端）
helpers.go             labeled/action 对齐、pageTitle、logPanel、termLog 等
preview*_test.go      ui.Tester 无窗口截图渲染（空状态 / 带示例数据）
logring.go            TCP 服务端页的日志环（含存盘）
internal/codec        ASCII(转义) 与 HEX
internal/link         Link 接口 + Serial / TCPClient / TCPServer / UDP
internal/session      会话：重连、心跳、定时发送、日志环、录制
internal/probe        CIDR 展开、扫描、ping（Windows IcmpSendEcho 无窗口）、TCP/Telnet 探测
internal/proto/mqttx  paho 客户端封装 + mochi-mqtt Broker 封装
internal/proto/modbus CRC16、Bank、Master、TCPSlave、RTUSlave
internal/proto/iec104 APCI/ASDU、Master、Slave
internal/proto/ftpx   纯 Go FTP 服务端（PASV/EPSV、根目录沙箱、只读）+ 客户端（LIST/RETR/STOR/...）
docs/                 使用手册、开发说明、screenshots/ 界面截图
wiki/                 Wiki 源文件（同步到 Gitee / GitHub Wiki）
scripts/sync-wiki.ps1 Wiki 同步脚本
```

## 关键设计

### Link 接口

`Open / Read / Write / Close / State / LocalAddr / RemoteAddr`；`Open` 必须可重复调用（失败或 Close 后再次 Open 即重连）。串口读超时 100 ms 返回 `(0, nil)`；TCP 客户端每次重连新建连接并替换旧连接。

TCP 服务端是监听型，不实现 Link，独立提供 `Start/Stop/Clients/Send(clientID, data)`（`clientID=0` 广播）。

### Session（重连 / 定时 / 心跳 / 日志 / 录制）

- 状态：Idle → Connecting → Online → (Reconnecting) → Closed / Error。
- 自动重连：退避 300 ms 起、每次翻倍、上限 5 s，成功后复位；关闭自动重连时断开即 Error。
- 单写协程：手动/定时/心跳全部进 `writeCh`，串行写出；离线写入返回 `ErrNotOnline`，队列满返回 `ErrQueueFull`；建连前排空旧队列。
- 心跳：空闲达到 `HeartbeatInterval` 才发，日志标记 `心跳`。
- 定时发送：独立 ticker goroutine，每拍 `Write(payload, "定时")`，离线自动跳过，最小周期 10 ms。
- 日志环：固定 2000 条覆盖写；`Revision()` 单调递增供界面缓存；`Snapshot()` 返回副本。
- 录制：`.log` 全量可读日志（HEX+ASCII），`.rx` 仅 RX 原始字节。

### UI 线程模型

- 后台 goroutine（收发、扫描、协议回调）只写共享数据并 `App.touch()` 置脏。
- 80 ms 定时器发现脏标记后 `mygo.RunOnMain(win.Invalidate)`，把一批更新合并成一帧。
- 页面日志用 `termLog` 缓存格式化结果，仅当 `Revision()` 或显示模式变化才重算；`ui.List` 只渲染可见行并 `FollowEnd`。
- 长耗时动作（连接、读取、遥控等）放 goroutine，结果写回锁保护的状态后 `touch`。

### 界面与主题

- 根视图每帧 `c.SetTheme(appTheme())`，把冷灰画布、浅色输入底、蓝色强调色、圆角 8、间距 4 写入主题，内置控件统一跟随；自定义配色集中在 `theme.go` 的 `col*` 令牌。
- 侧栏为自绘深蓝渐变列（`sidebar()`/`sideItem()`）：品牌徽标、五组 14 页（`navGroups`）、线性图标；当前页是蓝色渐变胶囊 + 投影，悬停项 `Hovered()` 叠浅色，`OnClick` 写 `App.page`。
- 复用组件：`card`/`cardHead`（白底细边双层投影的表单卡片）、`panel`/`panelGrow`（带图标标题、计数 chip 与分割线的数据面板，可分配剩余高度）、`console`/`consolePanel`（深色圆角日志控制台）、`pill`（语义色状态胶囊）、`chip`/`readout`/`note`/`emptyState`/`tableHead`/`btn`/`primaryBtn`。
- 图标在 `icons.go`：`mustSVG()` 包裹 24×24 线性 SVG（`stroke="currentColor"`），用 `ui.Icon(c, ic).Size(n, n).TextColor(...)` 着色缩放。
- 新增页面请在 1180×740（窗口最小尺寸）下用 `ui.NewTester` 验证不裁切。

### 探测

存活 = ICMP ping 或任一 TCP 端口可连；ping 优先 pro-bing 的非特权实现，失败回退系统 `ping`（解析 `time=/时间=`），因此中文 Windows 也能用。Telnet 探测额外读取首包横幅。

### Modbus

自研实现：CRC16（初值 0xFFFF、多项式 0xA001）；ASCII 帧编解码（`ascii.go`：`:` 起始、累加和二进制补码 LRC、CRLF 结尾，最长 PDU 253 字节，解码兼容小写与省略 CRLF 并给出中文错误分类）；主站 `OpenASCII`（`master_ascii.go`）复用 RTU 串口打开逻辑，按行读到 `LF` 并按 LRC/从站地址校验，`serialLink` 抽象便于内存假串口单测，界面按文本显示 ASCII 帧（`modbusFrameText`）；从站 `StartASCIISlave`（`slave_ascii.go`）同样按 `LF` 收帧、校验 LRC 与从站地址并由 `Bank.HandlePDU` 应答，错帧记中文日志不回包，主↔从假串口环回覆盖 01/02/03/04/05/06/0F/10；`Bank.HandlePDU` 支持 01/02/03/04/05/06/0F/10 与异常 01/02/03（0F 校验数量 1~1960 与字节数 `(数量+7)/8`）；主站 RTU 按功能码推算长度并以 50 ms 静默切帧，TCP 校验 MBAP 事务号；`WriteMultipleRegisters`/`WriteMultipleCoils` 发包前校验数量与 65535 上限，应答比对起始地址与数量；从站 TCP/RTU/ASCII 共用 Bank。

### IEC104

自研最小子集：U/S/I 帧；STARTDT/STOPDT/TESTFR；总召（100）、单点遥控（45）；解析类型 1/3/9/11/13 及带时标变体 30/31/34/35/36（时标跳过）。主站收 I 帧即回 S 帧、收到 TESTFR 自动确认；从站总召按 激活确认(7) → 各点(20) → 激活终止(10) 应答，`Broadcast()` 按 突发(3) 上送。

### MQTT

`paho.mqtt.golang` 客户端（自动重连 + 重连后恢复订阅 + 异步消息回调）与内嵌 `mochi-mqtt` Broker（匿名 AllowHook、TCP 监听、`Serve` 后台运行）。

## 测试

```
go test ./...     # 核心包 + UI 无窗口测试（ui.Tester）
go vet ./...
```

- 协议包都有环回测试（主站 ↔ 从站 / 本地监听）。
- UI 测试覆盖：14 个页面渲染、侧栏点击切换、TCP 客户端真实回显并在渲染结果中出现 `RX ...` 行。
- 预览渲染（跳过除非设置环境变量）：`ENGTOOL_PREVIEW_DIR` 渲染各页空状态；`ENGTOOL_PREVIEW_FILLED` 渲染带示例数据的截图（探测结果、真实回环收发日志、MQTT 消息、Modbus 读写与从站数据、IEC104 总召唤点表）。

## FTP（`internal/proto/ftpx`）

- 服务端仅被动模式（`PASV`/`EPSV`，数据端口动态分配）；`resolve()` 以 `path.Clean("/"+v)` 归一后拼接根目录并用 `filepath.Rel` 校验，`..`、反斜杠、绝对路径都限制在根目录内。
- 匿名规则：`User` 为空或 `anonymous` 时任意用户名密码通过；否则必须匹配 `User`/`Pass`；`ReadOnly` 拒绝上传/删除/新建/重命名。
- 客户端 `PASV` 失败回退 `EPSV`，数据连接取控制连接对端 IP 以穿透 NAT；`ParseListing` 兼容 Unix / DOS / MLSD 列表；密码在日志中显示为 `***`。
- 续传与进度：服务端 `REST` 以会话一次性偏移实现（`RETR` 入口 `takeRest()` 消费，`STOR` 清除；非法参数 `501`、偏移越界 `554`）；客户端 `SetProgress` 以 50 ms 节流上报 `(done, total)`（`done` 含偏移、`total=-1` 未知），`RetrieveResume(name, w, offset, total)` 先 `REST` 再 `RETR`。页面 `ftpClientPage.transferInto` 在本地已有半截文件时以追加方式续传，`REST` 被拒则回退完整下载；视图用 `ui.Progress`（总量未知传负值）+ `progressLabel` 显示进度行。后台 goroutine 回写主线程字段统一走 `App.runOnMain`（无窗口/测试时内联执行）。

## 扩展步骤

1. 新链路：实现 `link.Link`，在 `terminalPage` 增加分支（配置控件、构造 Link、文案）。
2. 新协议：`internal/proto/<name>` 编解码 + 主/从 + 环回测试；`page_<name>.go` 页面；`app.go` 加侧栏项。
3. 协议日志统一 `codec.EncodeHex`；时间戳风格与现有日志一致。

## 发布

- 版本号见 `mygo.json`；`go tool mygo build` 产出当前平台产物，`-platform windows/amd64,darwin/universal,linux/amd64` 一次产出三平台：Windows（exe / 安装包 / 便携 zip）、macOS 通用 `EngTool.app`（打包为 zip）、Linux（tar.gz / deb / rpm）。
- `mygo.json` 设 `"linux": { "webview": false }`（纯 Native UI，不显示网页），Linux 的 deb / rpm / PKGBUILD 仅依赖 GTK，不再依赖 WebKitGTK；Windows 安装包为 MyGo 默认的用户级 NSIS 安装（`%LOCALAPPDATA%\Programs\EngTool`，免 UAC）。
- 发版同步更新 `wiki/Changelog.md`、`README.md`、`README.en.md` 与 `docs/`；在 AtomGit / Gitee / GitHub 三个仓库发布 Release 并上传同一批附件（三个平台均可查看与提 Issue）。
- 界面截图由 `ENGTOOL_PREVIEW_FILLED=<目录> go test -run TestRenderFilledPreviews .` 无窗口渲染（带示例数据），按 `01-probe.png` … `06-simulator.png`、`09-ftp-progress.png`、`10-modbus-ascii-slave.png` 保存到 `docs/screenshots/` 并由 README / 文档引用。

## 文档与 Wiki 同步（强制）

- `wiki/` 是 Wiki 的单一事实来源；代码提交涉及功能、字段、协议范围、限制、版本时，**同一提交**内同步更新 `wiki/*.md` 与 `docs/*.md`。
- 推送代码后运行：

```powershell
$env:GITEE_OWNER="sensenlin"; $env:GITEE_TOKEN="<gitee-pat>"
$env:GITHUB_OWNER="sensenlinlin"; $env:GITHUB_TOKEN="<github-pat>"
./scripts/sync-wiki.ps1
```

脚本分别克隆 Gitee Wiki 仓库（`https://gitee.com/<owner>/engtool.wiki.git`）与 GitHub Wiki 仓库（`https://github.com/<owner>/engtool.wiki.git`），以 `wiki/` 覆盖并提交推送；未提供令牌的站点自动跳过。
AtomGit 无独立 Wiki 仓库，以主仓库 `wiki/` 目录为准（Wiki 页面：Home、导航、Getting-Started、User-Guide、Architecture、Protocols、FAQ、Changelog）。
