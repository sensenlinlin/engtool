# 更新日志

## 未发布（v0.3.x）

### 新增

- **Modbus ASCII 主站串口接入**：协议库 `internal/proto/modbus/ascii.go` 新增 `LRC`、`EncodeASCII(unit, pdu)`、`DecodeASCII(line)` 与 `ASCIIFrameLen(pduLen)`，实现 `:` 起始 + 大写十六进制（从站地址、PDU、LRC）+ CRLF 的 ASCII 帧编码与解码（单字节 LRC 为 8 位累加和的二进制补码；编码拒绝空 PDU 与超过 253 字节的 PDU，整帧最长 513 字节；解码兼容小写十六进制与省略 CRLF 的输入，中文错误区分缺少起始符、奇数位、非法十六进制字符、帧过短/过长与 LRC 校验失败）。`master_ascii.go` 新增 `OpenASCII(cfg)` 与 `exchangeASCII`：复用 RTU 的串口参数解析/打开逻辑，按 `LF` 读响应行，校验从站地址与 LRC，超时、断线、缺少 `:`、帧过长等给出中文错误，`Master.Kind()` 为 `ascii`。主站页「连接设置」新增「串口协议」下拉（`RTU` 默认 / `ASCII`）：选 `ASCII` 时标题/副标题变为「Modbus ASCII 主站」，日志直接显示可读 ASCII 帧（如 `TX  :010300000002FA`）。ASCII 从站模拟见下条。
- **Modbus ASCII 从站模拟**：`internal/proto/modbus/slave_ascii.go` 新增 `StartASCIISlave(cfg, bank)`：按 RTU 串口参数打开端口，逐字节收集到 `LF`（单帧上限 513 字节，静默间隔内未收到 `LF` 的不完整帧丢弃并记中文日志），用 `DecodeASCII` 校验起始符/偶数位/非法十六进制/LRC 后按从站地址匹配（`0` 应答所有地址），经 `Bank.HandlePDU` 处理并用 `EncodeASCII` 回写；错帧在日志给出中文原因且不回包，`Desc()` / `Close()` 与 RTU 从站一致。从站页「从站类型」扩展为 `Modbus TCP` / `Modbus RTU` / `Modbus ASCII` 三选一，ASCII 模式的通讯日志直接显示可读文本帧（如 `RX  :010300000002FA`、`TX  :010304006400C8CC`）。假串口环回覆盖 01/02/03/04/05/06/0F/10 全功能码、Unit=0 通配、地址不匹配不回包与 LRC 错/奇数位/非法字符/缺 `:`/过短/超长/不完整帧。截图：`docs/screenshots/06-simulator.png` 重拍，新增 `10-modbus-ascii-slave.png`（1180×740 最小窗口 ASCII 从站）。
- **FTP 传输进度与下载断点续传**：FTP 客户端上传/下载时「上传与下载」卡片显示进度条与「已传 / 总量 · 百分比」（总量来自 `SIZE` 或本地文件大小，未知时显示已传字节与不确定进度）；下载时若本地目标文件已存在且小于远端文件，自动 `REST <已有字节>` 从断点续传并追加写入，完成提示与日志给出续传字节和偏移（如「共 262144 字节，续传 159744 字节，自偏移 102400」）；服务器不支持 `REST`（如 502）时自动回退完整下载，已写入部分字节后中断则保留半截文件供下次续传。上传仍整文件覆盖（暂不支持上传续传）。截图：`docs/screenshots/07-ftp-client.png` 重拍，新增 `09-ftp-progress.png`（1180×740 最小窗口进度行）。
- **协议库（FTP）**：`internal/proto/ftpx` 服务端实现 `REST <offset>`（`350` 一次性偏移、`RETR` 从偏移发送剩余字节且 `150` 标注剩余长度；非法/负数/溢出参数 `501`，偏移超过文件长度 `554`；`STOR` 清除偏移；`FEAT` 增加 `REST STREAM`）；客户端新增 `SetProgress`（`Progress func(done, total int64)`，50 ms 节流、结束必回调、`total=-1` 表示未知）与 `RetrieveResume(name, w, offset, total)`，`Retrieve`/`Store` 自动上报进度。
- **Modbus 多写（FC16 / FC15）**：主站页（RTU 与 TCP 共用）新增「写多寄存器 (16)」与「写多线圈 (15)」。使用「批量起始地址」+「寄存器值」（1~123 个，逗号/空格/分号分隔，支持十进制与 `0x`）或「线圈值」（0/1，最多 1960 个，也接受 `off`/`on`）一次连续写入；成功时结果区逐地址回显并显示起始地址/数量/地址范围，日志区输出完整 TX/RX 帧（功能码 `10` / `0F`）；空列表、超数量、非法数字、地址越界（超过 65535）与从站异常均在状态栏给出中文错误。
- **协议库**：`internal/proto/modbus` 新增 `FCWriteMultipleCoils (0x0F)` 与 `Master.WriteMultipleCoils(addr, bits)`（数量 1~1960、地址上限校验、响应长度/起始地址/数量比对）；`Bank.HandlePDU` 支持 0F（校验数量、字节数 `(数量+7)/8`、长度与地址范围），FC16/FC15 主站响应均比对起始地址与数量。
- **界面细节**：主站页连接状态胶囊移到「连接设置」卡片右上角，让 RTU 连接的 6 个字段 + 连接按钮在 1180×740 最小窗口下保持单行不换行，结果区提示完整显示；`docs/screenshots/04-modbus.png` 重拍。

---

## v0.3.0（2026-12-19）

### 新增

- **FTP 客户端**（侧栏「文件传输」→「FTP 客户端」）：被动模式（`PASV`，失败或 IPv6 回退 `EPSV`）连接标准 FTP 服务器；登录（匿名或账号密码）、目录浏览/进入/上一级/刷新、新建目录、删除（文件/空目录）、选择本地文件上传、选中文件下载/另存为、双击目录进入或双击文件下载；目录列表带名称/大小/修改时间/类型、选中高亮，自动解析 Unix / DOS / MLSD 列表；完整请求响应日志（密码显示 `***`；控制命令 20 秒超时）。
- **FTP 服务端**（侧栏「文件传输」→「FTP 服务端」）：内置纯 Go 被动模式 FTP 服务器，默认 `0.0.0.0:2121`、根目录默认 `%AppData%\EngTool\ftp-root`（可选择目录、启动时自动创建）；支持 `USER/PASS/SYST/FEAT/OPTS/NOOP/TYPE/MODE/STRU/PWD/CWD/CDUP/PASV/EPSV/LIST/NLST/SIZE/MDTM/RETR/STOR/DELE/MKD/RMD/RNFR/RNTO/QUIT` 等；匿名（留空或 anonymous）或指定用户名密码；「允许上传/删除/新建目录」取消即只读；根目录文件列表与服务日志（连接/登录/命令/传输字节数）。路径归一化 + `filepath.Rel` 校验，`..`、反斜杠、绝对路径都无法越出根目录。
- **协议库** `internal/proto/ftpx`：服务端 + 客户端 + LIST 解析（Unix/DOS/MLSD），含环回、鉴权/只读、越界保护、EPSV 等测试；服务端/客户端日志脱敏与多行响应解析。
- **路线图**：新增 `docs/ROADMAP.md` 与 Wiki [Roadmap](Roadmap)：对标摩尔信使 MThings、弓口虫 104 工具、Modbus32、EMQX、edgeCore/联犀类网关；产品演进路线（开源免费的 EngTool Bench 做深做透 → EngBroker → EngEdge，共享 Go 内核，核心 MIT、GPL 项目只做行为对标）与每日迭代机制（09:00 计划核对与竞品扫描 + 09:30 Issue 巡检与每日一更 + 每周小版本 + 每月复盘）。
- **界面**：侧栏新增「文件传输」分组（FTP 客户端 / FTP 服务端）；新增 2 张界面截图 `docs/screenshots/07-ftp-client.png`、`08-ftp-server.png`；README 截图、功能表、自测与架构速览同步更新。

### 说明

- FTP 仅被动模式、明文传输（v0.3.0 发布时不支持 `PORT/EPRT` 主动模式、`REST` 断点续传与 `AUTH TLS`；后续未发布版本已支持下载 `REST` 续传与传输进度，上传追加仍未支持），建议在可信内网使用。

---

## v0.2.1（2026-12-18）

### 打包优化

- **Linux 包去掉 WebKitGTK 依赖**：`mygo.json` 增加 `"linux": { "webview": false }`（EngTool 为 MyGo Native UI，不加载网页）。重新构建后 `engtool_0.2.1_amd64.deb` 的 `Depends` 只保留 GTK（不再带 `libwebkit2gtk-4.1-0`），RPM 与 PKGBUILD 同样只依赖 GTK，`install.sh` 与 `mygo doctor` 也不再检查 WebKitGTK。
- **三平台重新构建**：Windows（安装包 / 便携 exe / 便携 zip）、macOS 通用 `EngTool-0.2.1-darwin-universal.zip`、Linux（`engtool-0.2.1-linux-amd64.tar.gz`、`engtool_0.2.1_amd64.deb`、`engtool-0.2.1-1.x86_64.rpm`）同步发布 `v0.2.1`；功能与界面同 v0.2.0。

---

## v0.2.0（2026-12-18）

### 界面质感升级

- **全新主题与配色**：`theme.go` 定义统一的浅色工作台主题与设计令牌——冷灰画布、纯白卡片、浅色输入底、蓝色强调色，圆角 8/12，控件更紧凑统一。
- **深色品牌侧栏**：替换默认侧栏为深蓝渐变导航列，含品牌徽标、分组标题、线性图标与选中态的蓝色渐变胶囊 + 投影；底部显示本地运行状态。
- **卡片与层次**：表单卡片与数据面板加入细边框、双层柔和投影和带图标的标题行；页面标题加渐变强调条与副标题。
- **深色日志控制台**：收发日志、操作日志、通讯帧与报文日志改为暗色圆角控制台（等宽字体、对比度更高的浅色文字），空状态带居中图标与说明。
- **状态胶囊与表格**：连接/监听/扫描/运行状态用带状态点的语义色胶囊（在线、扫描中、未连接、失败等）；探测结果与点表使用带表头、悬停高亮、彩色延迟与端口标签的表格样式。
- **图标与按钮**：`icons.go` 内置一套 24px 线性 SVG 图标（品牌、导航 12 项、操作按钮与空状态）；主要操作按钮（连接、开始扫描、读取、发送、发布、总召唤、启动等）带图标。
- **最小尺寸与布局**：窗口最小尺寸调整为 1180×740，默认 1280×820，各页在最小尺寸下不裁切；MQTT 表单重新排布避免换行。
- **截图重拍**：`docs/screenshots/` 6 张截图全部替换为新界面（含真实回环收发日志、IEC104 总召唤点表与 Modbus 从站数据）；
  - 新增 `ENGTOOL_PREVIEW_FILLED` 预览测试（`preview_filled_test.go`）用于渲染带示例数据的界面。

---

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
