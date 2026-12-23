# 快速开始

## 1. 获取与运行

### 直接运行现成程序

- 三平台同步发布 `v0.3.0`，附件相同，下载页任选其一：
  - AtomGit：<https://atomgit.com/sensenlin91/engtool/releases/tag/v0.3.0>
  - Gitee：<https://gitee.com/sensenlin/engtool/releases/tag/v0.3.0>
  - GitHub：<https://github.com/sensenlinlin/engtool/releases/tag/v0.3.0>
- Windows：`engtool-setup-0.3.0-amd64.exe`（安装版）、`EngTool.exe`（便携版，约 15 MB）、`EngTool-v0.3.0-windows-amd64-portable.zip`
- macOS：`EngTool-0.3.0-darwin-universal.zip`（Apple Silicon + Intel 通用 `.app`，macOS 12+；未签名，首次右键 → 打开或 `xattr -dr com.apple.quarantine /Applications/EngTool.app`）
- Linux：`engtool-0.3.0-linux-amd64.tar.gz`（解压运行 `./engtool`）、`engtool_0.3.0_amd64.deb`、`engtool-0.3.0-1.x86_64.rpm`
- 本地构建产物位于 `build/windows-amd64/`、`build/darwin-universal/`、`build/linux-amd64/`

### 从源码运行

环境要求：Go 1.27 及以上（MyGo v0.11 要求）。本项目使用 MyGo **Native UI**，不需要 Node/Bun/WebView2。

```bash
# 任选其一
git clone https://atomgit.com/sensenlin91/engtool.git
git clone https://gitee.com/sensenlin/engtool.git
git clone https://github.com/sensenlinlin/engtool.git
cd engtool
go run .
```

国内网络建议：

```bash
go env -w GOPROXY=https://goproxy.cn,direct
go env -w GOSUMDB=off
```

## 2. 构建与打包

```bash
go test ./...              # 全部测试（单元 + 协议环回 + UI 无窗口渲染）
go vet ./...
go tool mygo build         # 当前平台（Windows：build/windows-amd64/EngTool.exe 与安装包）
go tool mygo build -platform windows/amd64,darwin/universal,linux/amd64   # 三平台一次构建
```

首次 `mygo build` 会自动下载 NSIS 用于生成 Windows 安装包，耗时取决于网络；之后复用缓存。MyGo 不依赖 cgo，可跨平台编译；macOS 的 `.dmg` 与签名需在 macOS 上完成。

## 3. 界面速览

左侧导航分为五组：

1. **网络探测**：`扫描 · ping · telnet`
2. **收发终端**：`串口`、`TCP 客户端`、`TCP 服务端`、`UDP`
3. **协议主站**：`MQTT 客户端`、`Modbus RTU`、`Modbus TCP`、`IEC104 主站`
4. **文件传输**：`FTP 客户端`、`FTP 服务端`
5. **服务模拟**：`MQTT Broker`、`Modbus 从站`、`IEC104 从站`

每个页面顶部是参数与状态，中部是发送/操作区，底部是结果或日志列表；日志列表可选中复制。

## 4. 5 分钟自测

### 4.1 Modbus TCP

1. 侧栏「Modbus 从站」→「启动从站」（默认 `0.0.0.0:502`，从站地址 1）。
2. 侧栏「Modbus TCP」→ 目标地址 `127.0.0.1:502`，从站地址 `1` →「连接」。
3. 功能码 `04 读输入寄存器`，起始 `0`，数量 `8` →「读取」→ 结果区显示 0~7。
4. 写入地址 `0`、写入值 `1234` →「写单寄存器 (06)」；功能码改 `03 读保持寄存器`、起始 0、数量 1 →「读取」→ 值为 `0x04D2 (1234)`。
5. 批量写入：批量起始地址 `2`、寄存器值 `10, 20, 0x1E` →「写多寄存器 (16)」，结果区列出 2~4 地址写入值；批量起始地址 `0`、线圈值 `1, 0, 1, 1` →「写多线圈 (15)」，切到从站「模拟数据区」可看到线圈 0~3 依次为 ON/OFF/ON/ON。
6. 日志区可看到 `TX 00 01 00 00 00 06 01 04 ...` 与对应 `RX` 帧，以及功能码 `10` / `0F` 的批量写帧。
7. ASCII 主从联调：从站页「从站类型」选 `Modbus ASCII` 并启动（或接真实串口设备/虚拟串口对），在「Modbus RTU」页把「串口协议」切到 `ASCII`，标题变为「Modbus ASCII 主站」，两端日志都以 `TX  :010300000002FA` 这样的可读文本显示帧；ASCII 从站页最小窗口效果见 `docs/screenshots/10-modbus-ascii-slave.png`。

### 4.2 IEC104

1. 侧栏「IEC104 从站」→「启动从站」（默认 `0.0.0.0:2404`，CA=1）。
2. 侧栏「IEC104 主站」→ 从站地址 `127.0.0.1:2404`，公共地址 `1` →「连接」（等待 STARTDT 确认）。
3. 点「总召唤」→ 点表出现 8 个对象：IOA 1~4（遥信）、IOA 1001~1004（遥测 220.5 等）。
4. 遥信 IOA 填 `2`，勾「合 (1)」→「发送遥控」→ 从站点表中 IOA 2 变为合；主站日志出现 `C_SC_NA_1 ... 激活确认(7)`。
5. 在从站页勾「周期上送（遥测 +1.0）」，主站点表中遥测值会周期增加。

### 4.3 MQTT

1. 侧栏「MQTT Broker」→「启动 Broker」（默认 1883）。
2. 侧栏「MQTT 客户端」→ 协议选 `tcp`、Broker 地址填 `127.0.0.1:1883` →「连接」→ 日志显示连接成功。（协议下拉还支持 `ssl` 8883 / `ws` 8083 / `wss` 8084，端口缺省自动补全）
3. 订阅主题 `bench/#`，QoS 0 →「订阅」。
4. 发布主题 `bench/test`，内容 `hello` →「发布」→ 消息列表出现 `bench/test ... hello`。

### 4.4 TCP 回环

1. 「TCP 服务端」→ 监听地址 `0.0.0.0:9000` →「开始监听」。
2. 「TCP 客户端」→ 主机 `127.0.0.1`，端口 `9000` →「连接」。
3. 客户端发送框输入 `hello\r\n`（ASCII 格式）→「发送」→ 两端日志均显示收发记录，服务端状态显示 `客户端 1 个`。

### 4.5 网段扫描

侧栏「扫描 · ping · telnet」→ 点「填入本机网段」→ 按需修改端口列表 →「开始扫描」。结果列表在发现主机时实时增加。

### 4.6 FTP

1. 侧栏「FTP 服务端」→ 根目录默认 `%AppData%\EngTool\ftp-root`（可改或「选择目录…」）→「启动服务」（默认 `0.0.0.0:2121`）。
2. 侧栏「FTP 客户端」→ 主机 `127.0.0.1`、端口 `2121`、用户名 `anonymous` →「连接」→ 目录列表显示根目录内容。
3. 「选择…」选一个本地文件 →「上传到当前目录」→ 上传过程显示进度条，列表出现该文件；选中后点「下载选中文件」，日志显示 `RETR` 与保存路径。若保存路径下已有该文件的半截副本（小于远端），再次下载会自动 `REST` 续传并在日志注明偏移。
4. 可在客户端「新目录名」+「新建」、「删除」、路径框 +「进入」/「上一级」管理远端目录；FTP 日志完整记录请求与响应。

下一步：阅读 [使用手册](User-Guide) 了解每个字段的细节；遇到问题看 [FAQ](FAQ)。
