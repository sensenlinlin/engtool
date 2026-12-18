# 常见问题 FAQ

## 连接与端口

**Q：点「连接」后一直"连接中"或很快报错？**
A：依次确认：地址与端口填写正确（`host:port`）、对端程序已启动并监听在可达网卡（不是只监听 127.0.0.1）、本机防火墙放行。IEC104 主站若 5 秒内收不到 `STARTDT con` 会报错断开——确认对端是 IEC104 从站而不是普通 TCP 服务。

**Q：502 或 2404 端口启动失败？**
A：换高位端口（如 1502、12404），并同步修改主站连接地址。Windows 下 502 可能被其他 Modbus 软件占用或受限。

**Q：重连时页面日志里的旧内容还在，重连后发送框里之前排队的帧会不会补发？**
A：每次重建连接前排空发送队列，不会把断开前未发出的帧补发到新连接。界面日志保留（同一会话），重连成功后显示「重连成功」并累计重连次数；重连退避从 300 ms 翻倍到 5 s。

## 串口

**Q：串口打开失败？**
A：确认串口号（COM3 等，串口页下方有系统检测到的端口提示）；确认没有其他串口工具占用（Windows 串口为独占）；USB 转串口需先装好驱动。

**Q：串口接收断断续续？**
A：属于正常轮询读取，界面显示以一次驱动读取为单位；存盘的 `.rx` 是原始字节流不受影响。

## 网络探测

**Q：扫描结果为空或很慢？**
A："填入本机网段"使用的是第一块启用网卡的 IPv4 网段；确认目标与扫描机在同一二层/路由可达；端口列表填目标真正开放的端口；适当调大超时、减小并发可避免旧设备丢包。

**Q：扫描时会弹出一堆黑色窗口吗？**
A：不会。Windows 下 ping 直接调用系统 `iphlpapi.dll` 的 `IcmpSendEcho`（无需管理员、不启动子进程）；若回退到系统 `ping.exe` 也会以隐藏窗口方式在后台运行。页面只显示进度（已完成/总数）、结果与错误。

**Q：Windows 提示没有权限/无法 ping？**
A：程序优先使用系统 ICMP API，受限时会隐藏窗口调用系统 `ping` 命令；仍不可用时可取消勾选「ICMP ping」，用 TCP 端口判断存活即可。

**Q：Telnet 结果显示"端口开放"但看不到提示符？**
A：本工具做的是端口连通性与首包横幅探测，不是交互式终端。需要持续交互请用「TCP 客户端」连接目标主机的 23 端口。

## 存盘与日志

**Q：`接收存盘` 的文件在哪？**
A：Windows 为 `%AppData%\EngTool\recordings\`（即 `C:\Users\<用户>\AppData\Roaming\EngTool\recordings`）；Linux 为 `~/.config/EngTool/recordings`；macOS 为 `~/Library/Application Support/EngTool/recordings`。文件名 `<页面>-<yyyyMMdd-HHmmss>.log` 与同名 `.rx`。页面勾选存盘后会显示当前 `.log` 路径。

**Q：单文件 exe 会写临时文件吗？**
A：便携版 `EngTool.exe`（以及 macOS/Linux 可执行文件）正常运行不写临时文件、不解压自身。只有两处落盘：① 主动开启「接收存盘」时的 `.log`/`.rx`；② Windows 下 MyGo 图形层把编译后的着色器缓存到 `%LocalAppData%\MyGo\ShaderCache\`（上限 32 MB，可随时删除）。Windows 安装包（NSIS）只在安装过程中使用系统临时目录。

**Q：在哪里提问题？三个平台都能看吗？**
A：AtomGit、Gitee、GitHub 三个平台都可查看代码、下载 Release 与提交 Issue，任选其一：
- <https://atomgit.com/sensenlin91/engtool/issues>
- <https://gitee.com/sensenlin/engtool/issues>
- <https://github.com/sensenlinlin/engtool/issues>
维护者每天 09:30 定时查看三个平台的 Issue 并修复，请附版本、页面、复现步骤与日志。

**Q：为什么界面日志与 `.log` 不完全一样？**
A：界面会按「显示格式」切换 ASCII/HEX/双显，超过 420 字符截断并加 `…`；`.log` 固定为 `日期 时间 方向(可选标签) HEX | ASCII` 的完整行；`.rx` 只包含 RX 方向原始字节。

**Q：定时发送/周期上送的修改何时生效？**
A：定时发送按启动时刻的内容与周期运行，修改发送内容或周期后需重新勾选一次「定时发送」；IEC104 从站周期上送从当前点表取值，修改（或自动 +1.0）会反映到下一拍。

## 协议

**Q：Modbus 主站报"非法数据地址 02"？**
A：从站模拟区为 100 点（地址 0~99），请求的「起始地址 + 数量」超出范围即返回 02。检查地址与数量。

**Q：Modbus 从站模拟里为什么读不到我写入的线圈？**
A：写线圈用「写线圈 (值非 0=合)」按钮；主站侧用 05 写单线圈、01 读线圈可在模拟数据区观测到变化。

**Q：IEC104 总召后点表为空？**
A：确认总召的公共地址 CA 与从站一致；查看报文日志是否存在 `激活确认(7)` 与 `响应总召(20)`。对端若是真实设备，其点表类型需在支持的类型范围内（1/3/9/11/13 及带时标变体）。

**Q：IEC104 遥控从站没有执行？**
A：本工具主站发送的是直接执行帧（S/E=0）。部分设备要求"选择-执行"两步，需在其侧确认。模拟从站收到执行帧会立即更新对应遥信点并在日志中回显 `遥控确认 IOA=...`。

**Q：MQTT 发布后收不到消息？**
A：确认已订阅匹配的主题（如 `bench/#`、`bench/test`）；QoS 与 Broker 支持有关；收到的消息列表最多保留最近 500 条。Broker 为匿名模式，不需要账号密码。

## 构建与发布

**Q：国内 `go mod tidy` / `go tool mygo build` 很慢或卡住？**
A：设置 `GOPROXY=https://goproxy.cn,direct`、`GOSUMDB=off`；首次构建会下载 NSIS 生成安装包（约 10 分钟，取决于网络），完成后有缓存。

**Q：如何提交问题或建议？**
A：在 AtomGit（<https://atomgit.com/sensenlin91/engtool/issues>）、Gitee（<https://gitee.com/sensenlin/engtool/issues>）或 GitHub（<https://github.com/sensenlinlin/engtool/issues>）提 Issue，请附上：操作系统、页面、复现步骤、期望与实际结果、界面日志（或 `.log` 片段）。维护者每天定时查看并修复，修复后会在 Issue 中回复并同步更新 Wiki。
