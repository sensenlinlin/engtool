# EngTool 工程调试工具

面向工程现场调试的桌面工具箱：局域网扫描、ping、telnet，串口 / TCP / UDP 原始收发，MQTT（tcp / ssl / ws / wss）、Modbus、IEC104 主站与从站模拟、FTP 客户端/服务端，全部装在一个 Go + [MyGo](https://mygo.egoist.dev) 原生 UI 程序里（Windows / macOS / Linux）。

三个平台都可以查看代码、下载 Release、提交问题：

- **AtomGit**：<https://atomgit.com/sensenlin91/engtool>（Release：<https://atomgit.com/sensenlin91/engtool/releases/tag/v0.3.0>）
- **Gitee**：<https://gitee.com/sensenlin/engtool>（Release：<https://gitee.com/sensenlin/engtool/releases/tag/v0.3.0>）
- **GitHub**：<https://github.com/sensenlinlin/engtool>（Release：<https://github.com/sensenlinlin/engtool/releases/tag/v0.3.0>）

> 问题反馈：在任一平台的 Issues 提交即可（附版本、页面、复现步骤与日志）；维护者每天 09:30 定时查看三个平台的 Issue 并修复，修复后同步更新代码、文档与 Wiki。

![Go](https://img.shields.io/badge/Go-1.27-00ADD8) ![MyGo](https://img.shields.io/badge/UI-MyGo%20Native-6C5CE7) ![License](https://img.shields.io/badge/License-MIT-green) ![Platform](https://img.shields.io/badge/Platform-Windows%20%7C%20macOS%20%7C%20Linux-4D6BFE)

[English README](README.en.md)

## 界面截图

| 网络探测（扫描 · ping · telnet） | 收发终端（串口 / TCP / UDP） |
| --- | --- |
| ![网络探测](docs/screenshots/01-probe.png) | ![TCP 客户端](docs/screenshots/02-terminal.png) |
| MQTT 客户端（协议下拉 tcp / ssl / ws / wss） | Modbus TCP 主站 |
| ![MQTT 客户端](docs/screenshots/03-mqtt.png) | ![Modbus TCP 主站](docs/screenshots/04-modbus.png) |
| IEC104 主站（总召唤 / 遥控 / 点表） | Modbus 从站模拟（模拟数据区） |
| ![IEC104 主站](docs/screenshots/05-iec104.png) | ![Modbus 从站模拟](docs/screenshots/06-simulator.png) |
| FTP 客户端（浏览 / 上传 / 下载） | FTP 服务端（根目录沙箱 / 权限 / 日志） |
| ![FTP 客户端](docs/screenshots/07-ftp-client.png) | ![FTP 服务端](docs/screenshots/08-ftp-server.png) |

> 截图由 `ui.Tester` 无窗口渲染（1280×820）生成，与实际界面一致；重新生成：`ENGTOOL_PREVIEW_FILLED=<目录> go test -run TestRenderFilledPreviews .`，再把 `*_filled.png` 命名到 `docs/screenshots/01-probe.png` 等文件名。

## 功能一览

| 分组 | 页面 | 能力 |
| --- | --- | --- |
| 网络探测 | 扫描 · ping · telnet | 网段扫描（ICMP ping + TCP 端口探测判定存活）、单点 ping 延迟、telnet 端口连通性与首包横幅；Windows 下 ICMP 走系统 API、后台执行，不弹出任何控制台黑框 |
| 收发终端 | 串口 / TCP 客户端 / TCP 服务端 / UDP | 统一会话：ASCII / HEX 发送与显示、转义、定时发送、断线自动重连、接收存盘、日志 |
| 协议主站 | MQTT 客户端 | 协议下拉（`tcp` / `ssl` / `ws` / `wss`）+ 主机端口，缺省端口自动补全；订阅（重连后自动恢复）、发布 ASCII/HEX、QoS 0/1/2、保留消息 |
| | Modbus RTU / ASCII / TCP 主站 | 01 读线圈、02 读离散输入、03 读保持寄存器、04 读输入寄存器、05 写单线圈、06 写单寄存器、15 写多线圈、16 写多寄存器；RTU 页「串口协议」可切 RTU / ASCII（ASCII 帧如 `:010300000002FA` 以文本入日志）；通讯帧十六进制日志 |
| | IEC104 主站 | STARTDT、总召唤、单点遥控、TESTFR、S/E 帧应答；解析遥信/双点/归一化/标度化/短浮点，点表实时刷新 |
| 服务模拟 | MQTT Broker | 内置 MQTT Broker（mochi-mqtt），允许匿名连接，现场可当服务端 |
| | Modbus 从站模拟 | Modbus TCP / RTU / ASCII 从站，100 点四区模拟（线圈、离散输入、保持寄存器、输入寄存器），输入寄存器可自动递增；ASCII 帧以可读文本入日志（如 `RX  :010300000002FA`） |
| | IEC104 从站模拟 | 应答 STARTDT/STOPDT/TESTFR、总召唤、单点遥控；周期或手动上送遥信/遥测 |
| 文件传输 | FTP 客户端 | 被动模式（PASV / EPSV）连接标准 FTP：浏览/进入/上级/新建/删除目录，上传本地文件、下载选中文件（另存为），上传/下载进度条，下载断点续传（`REST`，服务器不支持时自动整文件重下），完整命令与响应日志 |
| | FTP 服务端 | 内置被动模式 FTP 服务器：根目录沙箱、匿名或账号密码、只读/可写开关、选择根目录、根目录文件列表与连接/收发日志 |

## 下载安装

三平台同步发布 `v0.3.0`，附件一致：

| 平台 | 文件 | 说明 |
| --- | --- | --- |
| Windows | `engtool-setup-0.3.0-amd64.exe` | 安装版（推荐，约 5 MB） |
| | `EngTool.exe` | 便携版，双击即用（约 15 MB，无运行时依赖） |
| | `EngTool-v0.3.0-windows-amd64-portable.zip` | 便携版 + 安装包 + README 打包 |
| macOS | `EngTool-0.3.0-darwin-universal.zip` | 通用版 `.app`（Apple Silicon + Intel，macOS 12+）。未签名/未公证：首次需右键 → 打开，或执行 `xattr -dr com.apple.quarantine /Applications/EngTool.app` |
| Linux | `engtool-0.3.0-linux-amd64.tar.gz` | 可执行文件 + 桌面入口，解压即可运行（`./engtool`） |
| | `engtool_0.3.0_amd64.deb` | Debian / Ubuntu 安装包（`sudo dpkg -i`） |
| | `engtool-0.3.0-1.x86_64.rpm` | Fedora / RHEL 系安装包（`sudo rpm -i`） |

- 下载地址：上述三个平台的 Release 页任选其一。
- 校验：每个 Release 页列出 SHA-256；Windows 可用 `Get-FileHash <文件> -Algorithm SHA256` 或 `certutil -hashfile <文件> SHA256`，Linux/macOS 用 `sha256sum`。

### 单文件会写临时文件吗？

- `EngTool.exe`（便携版）与 macOS/Linux 可执行文件**正常运行不写临时文件**，不依赖安装，也不解压自身。
- 只有两处落盘：① 主动点「接收存盘」时写入 `%AppData%\EngTool\recordings\`（Linux `~/.config/EngTool/recordings`、macOS `~/Library/Application Support/EngTool/recordings`）的 `.log` / `.rx`；② Windows 下 MyGo 图形层会缓存着色器到 `%LocalAppData%\MyGo\ShaderCache\`（自动限制 32 MB，可随时删除）。
- Windows 安装包（NSIS）只在安装过程中使用系统临时目录释放文件；便携版不涉及。

## 快速开始

### 从源码运行与构建

需要 Go 1.27+（MyGo v0.11 的要求），无需 Bun / Node / WebView，因为本项目使用 **Native UI** 模式。

```bash
# 运行
go run .

# 测试（含 UI 无窗口测试与各协议环回测试）
go test ./...

# 只构建当前平台（Windows 生成 build/windows-amd64/EngTool.exe 与安装包）
go tool mygo build

# 一次构建三平台（Windows + macOS universal + Linux amd64）
go tool mygo build -platform windows/amd64,darwin/universal,linux/amd64
```

> 国内网络建议设置 `GOPROXY=https://goproxy.cn`；首次执行 `mygo build` 会下载 NSIS 用于生成 Windows 安装包。MyGo 不需要 cgo，跨平台无需 C 工具链；macOS 的 `.dmg` 签名需要在 macOS 上完成。

### 5 分钟自测

1. **Modbus**：侧栏「Modbus 从站模拟」→ 启动从站（默认 `0.0.0.0:502`）；切到「Modbus TCP 主站」→ 连接 `127.0.0.1:502`、从站地址 1 → 功能码选 `04 读输入寄存器`、起始 0、数量 8 → 读取，应看到 `0..7`；再用写入地址 0、值 1234 点「写单寄存器 (06)」，读保持寄存器可见 1234；从站「从站类型」选 `Modbus ASCII` 与主站页「串口协议」选 `ASCII` 可经虚拟串口对联调（见 `docs/screenshots/10-modbus-ascii-slave.png`）。
2. **IEC104**：侧栏「IEC104 从站模拟」→ 启动从站（默认 `0.0.0.0:2404`，CA=1）；切到「IEC104 主站」→ 连接 `127.0.0.1:2404` → 点「总召唤」，点表应出现 8 个点（IOA 1~4 遥信，1001~1004 遥测）；遥信 IOA 填 2、勾「合 (1)」发送遥控，从站点表与日志会更新。
3. **MQTT**：侧栏「MQTT Broker」→ 启动 Broker（默认 1883）；切到「MQTT 客户端」→ 协议选 `tcp`、Broker 地址 `127.0.0.1:1883` → 连接 → 订阅 `bench/#` → 发布主题 `bench/test`、内容 `hello` → 点发布，消息列表应收到 `hello`。页面也支持 `ssl` / `ws` / `wss`（分别自动补 8883 / 8083 / 8084）。
4. **TCP 回环**：侧栏「TCP 服务端」→ 监听 `0.0.0.0:9000`；切到「TCP 客户端」→ 连接 `127.0.0.1:9000` → 发送 `hello\r\n`（ASCII 模式支持转义），两端日志可见收发数据与字节统计。
5. **扫描**：侧栏「扫描 · ping · telnet」→ 点「填入本机网段」→「开始扫描」，后台执行（不会弹黑框），结果列表给出 IP、延迟、主机名与开放端口。
6. **FTP**：侧栏「FTP 服务端」→ 根目录默认 `%AppData%\EngTool\ftp-root`（可改）→「启动服务」（默认 `0.0.0.0:2121`）；切到「FTP 客户端」→ 主机 `127.0.0.1`、端口 `2121`、用户名 `anonymous` →「连接」→ 点「选择…」选一个本地文件 →「上传到当前目录」（显示传输进度）；选中列表文件点「下载选中文件」，在根目录或保存路径确认结果；若本地目标文件只剩半截，再点下载会自动断点续传（日志出现 `REST`）。

## 文档与 Wiki

| 文档 | 位置 |
| --- | --- |
| 使用手册（每个页面的字段与自测步骤） | [docs/使用手册.md](docs/使用手册.md) |
| 开发说明（架构、扩展、测试、发布、Wiki 维护） | [docs/开发说明.md](docs/开发说明.md) |
| 演进路线图（竞品对标、产品拆分、每日迭代） | [docs/ROADMAP.md](docs/ROADMAP.md) |
| English README | [README.en.md](README.en.md) |
| 界面截图 | [docs/screenshots/](docs/screenshots/) |
| 仓库 Wiki 源文件（随代码同步） | [wiki/](wiki/)（含 `导航.md` 页面索引） |
| Gitee Wiki | <https://gitee.com/sensenlin/engtool/wikis/Home> |
| GitHub Wiki | <https://github.com/sensenlinlin/engtool/wiki> |
| AtomGit 仓库 Wiki 镜像 | 仓库 `wiki/` 目录（AtomGit 无独立 Wiki 仓库，以此为准） |

Wiki 维护规则：`wiki/` 是 Wiki 的单一事实来源；任何改动功能、协议范围或使用方式的提交，都必须在同一个 commit 里同步更新 `wiki/` 与 `docs/`，然后运行 `scripts/sync-wiki.ps1` 推送到 Gitee Wiki 与 GitHub Wiki（可选 AtomGit 镜像）。详见开发说明。

## 架构速览

```
engtool/
├── main.go / app.go        入口、窗口（最小 1180×740）、深色品牌侧栏、80ms 节流重绘
├── theme.go / icons.go     设计令牌与浅色工作台主题、卡片/面板/状态胶囊/深色控制台、24px 线性 SVG 图标
├── page_*.go               14 个页面的视图与交互（Native UI，纯 Go）
├── helpers.go / logring.go labeled/action 对齐与 termLog 缓存、TCP 服务端日志环
├── internal/
│   ├── codec/              ASCII(转义) / HEX 编解码
│   ├── link/               Link 抽象：串口、TCP 客户端、TCP 服务端、UDP
│   ├── session/            单链路会话：重连、心跳、定时发送、日志环、存盘
│   ├── probe/              局域网扫描、ping（Windows 走 IcmpSendEcho 无窗口）、TCP 端口探测
│   └── proto/
│       ├── mqttx/          MQTT 客户端 / 内嵌 Broker（paho + mochi-mqtt）
│       ├── modbus/         CRC16、PDU、Bank、RTU/TCP 主站与从站
│       ├── iec104/         APCI/ASDU 编解码、主站、从站
│       └── ftpx/           纯 Go FTP 服务端（根目录沙箱、被动模式）与 FTP 客户端
├── docs/                   使用手册、开发说明、路线图 ROADMAP、screenshots/ 界面截图
├── wiki/                   Wiki 源文件（同步到 Gitee / GitHub Wiki）
├── scripts/                Wiki 同步脚本
└── resources/              应用图标
```

核心约定：**UI 只调用 `internal/*` 纯 Go 包**；后台 goroutine 不直接改 UI 状态，而是通过 `App.touch()` 置脏标记，由 80 ms 定时器合并成一次 `Window.Invalidate()`，因此大量收发数据不会打爆主线程。

## 数据与存盘位置

- 记录文件目录：`%AppData%\EngTool\recordings\`（Windows；Linux 为 `~/.config/EngTool/recordings`，macOS 为 `~/Library/Application Support/EngTool/recordings`），由 `os.UserConfigDir()` 决定。
- FTP 服务端默认根目录：`%AppData%\EngTool\ftp-root`（Linux `~/.config/EngTool/ftp-root`，macOS `~/Library/Application Support/EngTool/ftp-root`）；FTP 客户端下载未填保存路径时存到同级的 `recordings` 目录。
- 每次「接收存盘」生成一对文件：
  - `<页面>-<时间戳>.log` —— 带日期时间、方向（TX/RX/SYS/ERR）、十六进制与 ASCII 的完整记录
  - `<页面>-<时间戳>.rx` —— 仅收到的原始字节流，便于事后回放或喂给其他工具

## 开发约定

- 代码使用 `gofmt`；提交前执行 `go vet ./... && go test ./...`
- 新协议实现放在 `internal/proto/<name>`，并提供环回测试（主站 ↔ 从站或本地监听）
- 修改界面或功能时，同一次提交内同步更新 `docs/`、`wiki/` 与 `README`/`README.en.md`
- 问题反馈：AtomGit / Gitee / GitHub 三个平台的 Issues 均可，定时任务每天 09:30 检查并修复
- 截图更新：`ENGTOOL_PREVIEW_FILLED=<目录> go test -run TestRenderFilledPreviews .` 生成带示例数据的页面截图（空状态页面用 `ENGTOOL_PREVIEW_DIR=<目录> go test -run TestRenderPreviews .`），再命名到 `01-probe.png` 等文件名
- 需要改文档时英文 README 同步更新
- 每日迭代按 [docs/ROADMAP.md](docs/ROADMAP.md) 的队列推进：每天一个小步（代码 + 测试 + docs/wiki 同提交），每周核对计划与同类软件动态，按社区反馈调整优先级；基础功能保持免费开源并做到最好用

## License

MIT，见 [LICENSE](LICENSE)。
