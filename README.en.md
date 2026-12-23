# EngTool — Engineering Debugging Toolkit

A desktop toolbox for field commissioning: LAN scanning, ping, telnet, raw serial / TCP / UDP terminals, MQTT (tcp / ssl / ws / wss), Modbus and IEC104 masters plus slave simulators, an FTP client/server — all in one Go + [MyGo](https://mygo.egoist.dev) native-UI program (Windows / macOS / Linux).

The project is mirrored on three code hosts — view the code, download releases and open issues on any of them:

- **AtomGit**: <https://atomgit.com/sensenlin91/engtool> (releases: <https://atomgit.com/sensenlin91/engtool/releases/tag/v0.3.0>)
- **Gitee**: <https://gitee.com/sensenlin/engtool> (releases: <https://gitee.com/sensenlin/engtool/releases/tag/v0.3.0>)
- **GitHub**: <https://github.com/sensenlinlin/engtool> (releases: <https://github.com/sensenlinlin/engtool/releases/tag/v0.3.0>)

> Feedback: open an issue on any of the three platforms (include version, page, reproduction steps and logs). Issues are checked and fixed daily at 09:30 (UTC+8), with code, docs and Wiki kept in sync.

![Go](https://img.shields.io/badge/Go-1.27-00ADD8) ![MyGo](https://img.shields.io/badge/UI-MyGo%20Native-6C5CE7) ![License](https://img.shields.io/badge/License-MIT-green) ![Platform](https://img.shields.io/badge/Platform-Windows%20%7C%20macOS%20%7C%20Linux-4D6BFE)

[中文 README](README.md)

## Screenshots

| Network probe (scan / ping / telnet) | Raw terminals (serial / TCP / UDP) |
| --- | --- |
| ![Network probe](docs/screenshots/01-probe.png) | ![TCP client](docs/screenshots/02-terminal.png) |
| MQTT client (protocol dropdown tcp / ssl / ws / wss) | Modbus TCP master |
| ![MQTT client](docs/screenshots/03-mqtt.png) | ![Modbus TCP master](docs/screenshots/04-modbus.png) |
| IEC104 master (interrogation / command / point table) | Modbus slave simulator (simulated data areas) |
| ![IEC104 master](docs/screenshots/05-iec104.png) | ![Modbus slave simulator](docs/screenshots/06-simulator.png) |
| FTP client (browse / upload / download) | FTP server (root sandbox / permissions / logs) |
| ![FTP client](docs/screenshots/07-ftp-client.png) | ![FTP server](docs/screenshots/08-ftp-server.png) |

> Screenshots are rendered headlessly by `ui.Tester` (1280×820) from the real UI, with sample data. Regenerate with `ENGTOOL_PREVIEW_FILLED=<dir> go test -run TestRenderFilledPreviews .` and copy `*_filled.png` to `docs/screenshots/01-probe.png` etc.

## Features

| Group | Pages | Highlights |
| --- | --- | --- |
| Network probe | Scan · ping · telnet | CIDR sweep (ICMP ping + TCP port liveness), single ping latency, telnet port check with first-banner capture; on Windows ICMP uses the system API in the background, so no console window ever flashes |
| Raw terminals | Serial / TCP client / TCP server / UDP | Unified sessions: ASCII (with escapes) / HEX send & display, timed send, auto reconnect, receive-to-disk, log panel |
| Protocol masters | MQTT client | Protocol dropdown (`tcp` / `ssl` / `ws` / `wss`) + host[:port] with automatic default ports; subscribe (restored after reconnect), publish ASCII/HEX, QoS 0/1/2, retain |
| | Modbus RTU / ASCII / TCP master | FC 01/02/03/04 read, FC 05/06 single write, FC 15/16 multiple coils/registers write; the serial page switches between RTU and ASCII framing (ASCII frames such as `:010300000002FA` are logged as readable text), hex frame log |
| | IEC104 master | STARTDT, general interrogation, single command, TESTFR, S/E frames; decodes single/double point, normalized, scaled, short float |
| Simulators | MQTT broker | Built-in broker (mochi-mqtt) accepting anonymous clients |
| | Modbus slave | Modbus TCP / RTU / ASCII slave, 100 points in four areas, optional auto-incrementing input registers; ASCII frames are logged as readable text (e.g. `RX  :010300000002FA`) |
| | IEC104 slave | Answers STARTDT/STOPDT/TESTFR, interrogation and single commands; periodic or manual uploads |
| File transfer | FTP client | Passive mode (PASV / EPSV) against standard FTP servers: browse, enter/up, mkdir, delete, upload a local file, download the selected file (Save As) with a progress bar, resume interrupted downloads via `REST` (falls back to a full download when the server refuses), full command/response log |
| | FTP server | Built-in passive-mode FTP server: sandboxed root, anonymous or user/password, read-only switch, root picker, file listing and connection/transfer log |

## Download & Install

Release `v0.3.0` is published on all three hosts with the same assets:

| Platform | File | Notes |
| --- | --- | --- |
| Windows | `engtool-setup-0.3.0-amd64.exe` | Installer (recommended, ~5 MB) |
| | `EngTool.exe` | Portable single executable (~15 MB, no runtime dependencies) |
| | `EngTool-v0.3.0-windows-amd64-portable.zip` | Portable exe + installer + READMEs |
| macOS | `EngTool-0.3.0-darwin-universal.zip` | Universal `.app` (Apple Silicon + Intel, macOS 12+). Unsigned / unnotarized: right-click → Open on first launch, or run `xattr -dr com.apple.quarantine /Applications/EngTool.app` |
| Linux | `engtool-0.3.0-linux-amd64.tar.gz` | Executable + desktop entry; extract and run `./engtool` |
| | `engtool_0.3.0_amd64.deb` | Debian / Ubuntu package (`sudo dpkg -i`) |
| | `engtool-0.3.0-1.x86_64.rpm` | Fedora / RHEL package (`sudo rpm -i`) |

- Download from the releases page of any of the three hosts above.
- Verify with the SHA-256 listed on each release page (`sha256sum` on Linux/macOS, `Get-FileHash` / `certutil -hashfile` on Windows).

### Does the single executable write temporary files?

- `EngTool.exe` (portable) and the macOS/Linux binaries write **no temporary files during normal use**; they do not self-extract or require installation.
- Only two things ever touch disk: ① when you enable "record received data", `.log` / `.rx` files are written under `%AppData%\EngTool\recordings\` (Linux: `~/.config/EngTool/recordings`, macOS: `~/Library/Application Support/EngTool/recordings`); ② on Windows, MyGo's graphics layer caches compiled shaders in `%LocalAppData%\MyGo\ShaderCache\` (capped at 32 MB, safe to delete).
- The Windows NSIS installer uses the system temp folder while installing; the portable exe never does.

## Quick Start

### Build from source

Requires Go 1.27+ (MyGo v0.11). No Bun / Node / WebView — the UI is **native**.

```bash
# Run
go run .

# Tests (UI headless tests + protocol loopback tests)
go test ./...

# Build current platform (Windows: build/windows-amd64/EngTool.exe + installer)
go tool mygo build

# Build all three platforms at once
go tool mygo build -platform windows/amd64,darwin/universal,linux/amd64
```

> In mainland China set `GOPROXY=https://goproxy.cn`. The first `mygo build` downloads NSIS for the Windows installer. MyGo needs no cgo, so cross-compiling works from any OS; signing / `.dmg` creation for macOS needs a Mac.

### 5-minute self-test

1. **Modbus**: open "Modbus 从站模拟" → start slave (default `0.0.0.0:502`); open "Modbus TCP 主站" → connect `127.0.0.1:502`, slave address 1 → read `04 读输入寄存器`, start 0, count 8 → expect `0..7`; write value 1234 to address 0 with "写单寄存器 (06)" and read holding registers. For ASCII, pick `Modbus ASCII` as the slave type and `ASCII` as the master serial protocol, then pair them over a virtual serial cable (see `docs/screenshots/10-modbus-ascii-slave.png`).
2. **IEC104**: open "IEC104 从站模拟" → start slave (default `0.0.0.0:2404`, CA=1); open "IEC104 主站" → connect `127.0.0.1:2404` → "总召唤" shows 8 points (IOA 1–4 single point, 1001–1004 short float); send a command to IOA 2 and watch the slave point table update.
3. **MQTT**: open "MQTT Broker" → start broker (default 1883); open "MQTT 客户端" → protocol `tcp`, broker address `127.0.0.1:1883` → connect → subscribe `bench/#` → publish `bench/test` = `hello` → the message appears in the list. `ssl` / `ws` / `wss` are available from the protocol dropdown (defaults 8883 / 8083 / 8084).
4. **TCP loopback**: open "TCP 服务端" → listen on `0.0.0.0:9000`; open "TCP 客户端" → connect to `127.0.0.1:9000` → send `hello\r\n` and see it in both logs.
5. **Scan**: open "扫描 · ping · telnet" → "填入本机网段" → "开始扫描" — runs in the background without opening console windows; results show IP, latency, hostname and open ports.
6. **FTP**: open "FTP 服务端" → the root defaults to `%AppData%\EngTool\ftp-root` (editable) → "启动服务" (default `0.0.0.0:2121`); switch to "FTP 客户端" → host `127.0.0.1`, port `2121`, user `anonymous` → "连接" → pick a local file with "选择…" → "上传到当前目录" (a progress bar shows the transfer); select a file in the list and click "下载选中文件" to download it. If only part of the file exists locally, downloading again resumes from that offset with `REST` (visible in the log).

## Documentation & Wiki

| Document | Location |
| --- | --- |
| User manual (every field, button and self-test) | [docs/使用手册.md](docs/使用手册.md) |
| Developer guide (architecture, extending, tests, release, Wiki rules) | [docs/开发说明.md](docs/开发说明.md) |
| Roadmap (competitor benchmarks, product split, daily iteration) | [docs/ROADMAP.md](docs/ROADMAP.md) |
| Chinese README | [README.md](README.md) |
| UI screenshots | [docs/screenshots/](docs/screenshots/) |
| Wiki sources (synced with code) | [wiki/](wiki/) (includes `导航.md` index) |
| Gitee Wiki | <https://gitee.com/sensenlin/engtool/wikis/Home> |
| GitHub Wiki | <https://github.com/sensenlinlin/engtool/wiki> |
| AtomGit Wiki mirror | the `wiki/` folder of the main repository |

Wiki rule: `wiki/` is the single source of truth. Any commit that changes behavior, protocol coverage or usage must update `docs/` and `wiki/` in the same commit, then run `scripts/sync-wiki.ps1` to push to the Gitee and GitHub wikis.

## Architecture

```
engtool/
├── main.go / app.go        entry, window (min 1180×740), dark brand sidebar, 80 ms throttled repaint
├── theme.go / icons.go     design tokens, light workbench theme, cards/panels/status pills/dark console, 24px line SVG icons
├── page_*.go               14 page views & interactions (native UI, pure Go)
├── helpers.go / logring.go labeled/action alignment & termLog cache, TCP server log ring
├── internal/
│   ├── codec/              ASCII (escapes) / HEX encode & decode
│   ├── link/               Link abstraction: serial, TCP client, TCP server, UDP
│   ├── session/            per-link session: reconnect, heartbeat, timed send, log ring, recording
│   ├── probe/              LAN scan, ping (Windows: IcmpSendEcho, no console), TCP port probe
│   └── proto/
│       ├── mqttx/          MQTT client / embedded broker (paho + mochi-mqtt)
│       ├── modbus/         CRC16, PDU, Bank, RTU/TCP master & slaves
│       ├── iec104/         APCI/ASDU codec, master, slave
│       └── ftpx/           pure-Go FTP server (sandboxed root, passive) & FTP client
├── docs/                   manual, developer guide, ROADMAP, screenshots/
├── wiki/                   Wiki sources (synced to Gitee / GitHub wikis)
├── scripts/                Wiki sync script
└── resources/              app icon
```

Core rule: the UI only calls pure-Go `internal/*` packages. Background goroutines never mutate UI state directly; they mark the app dirty via `App.touch()`, and an 80 ms ticker merges repaints into one `Window.Invalidate()`.

## Data & Recordings

- Recordings directory: `%AppData%\EngTool\recordings\` on Windows (`~/.config/EngTool/recordings` on Linux, `~/Library/Application Support/EngTool/recordings` on macOS), decided by `os.UserConfigDir()`.
- FTP server default root: `%AppData%\EngTool\ftp-root` (`~/.config/EngTool/ftp-root` on Linux, `~/Library/Application Support/EngTool/ftp-root` on macOS); FTP client downloads go to the `recordings` directory when no save path is given.
- Enabling "接收存盘" creates a pair of files:
  - `<page>-<timestamp>.log` — full readable log with time, direction (TX/RX/SYS/ERR), hex and ASCII
  - `<page>-<timestamp>.rx` — raw received bytes only, for replay or feeding other tools

## Contributing

- Run `gofmt`, `go vet ./...` and `go test ./...` before committing.
- Put new protocols in `internal/proto/<name>` with a loopback test.
- When UI or behavior changes, update `docs/`, `wiki/` and both READMEs in the same commit.
- Issues on AtomGit / Gitee / GitHub are all monitored daily at 09:30 (UTC+8).

## License

MIT — see [LICENSE](LICENSE).
