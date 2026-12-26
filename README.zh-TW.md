<p align="center"><img src="docs/ternterm.svg" width="128" alt="Ternterm icon: a tern as the terminal prompt, followed by a cursor"></p>

<p align="center"><a href="README.md">English</a> | <b>繁體中文</b></p>

# Ternterm

**桌面終端工具，SSH/SFTP、序列埠、ADB、本機 Shell 都在同一個視窗，還內建 MCP Server：
AI Agent 在你的終端裡工作，每一條指令你都看得到，危險的指令要你核准才會執行。**

[![Latest release](https://img.shields.io/github/v/release/ChengYouZhan/TernTerm)](https://github.com/ChengYouZhan/TernTerm/releases/latest)
[![License: Apache-2.0](https://img.shields.io/github/license/ChengYouZhan/TernTerm)](LICENSE)
[![M8ven Score](https://m8ven.ai/badge/mcp/chengyouzhan-ternterm-kdhcq7?v=7d72a596db2af5338b11a10a6d272e21&variant=verified)](https://m8ven.ai/mcp/chengyouzhan-ternterm-kdhcq7?s=readme)

**[下載 Windows 版](https://github.com/ChengYouZhan/TernTerm/releases/latest/download/Ternterm-windows-x64-setup.exe)** · [Linux（x64）](https://github.com/ChengYouZhan/TernTerm/releases/latest/download/Ternterm-linux-x64.tar.gz) · [Android（測試版）](https://github.com/ChengYouZhan/TernTerm/releases/latest/download/Ternterm-android.apk)
· [所有版本](https://github.com/ChengYouZhan/TernTerm/releases) · [網站](https://chengyouzhan.github.io/TernTerm/zh-TW/)
· [MCP 說明](docs/mcp-guide.zh-TW.md)

![示範：Agent 透過 SSH 修正設定檔，刪除資料夾前等待核准](docs/images/demo-mcp.gif)

AI Agent（這裡是本地的 Qwen3.5 35B）透過內建的 MCP Server 操作示範伺服器：找出並修正錯誤的資料庫連接埠，
執行 `rm -rf` 前則會等待核准。

## 功能

- **所有連線一個視窗：** 本機 Shell、SSH 加 SFTP 檔案面板、可切 Hex 檢視的序列埠，以及 ADB 的 Shell 和檔案。
  插上的序列埠和 Android 裝置會自動出現。
- **內建 MCP Server：** Claude Desktop、Cursor、Claude Code 等 MCP 客戶端可以開連線、下指令、讀輸出、傳檔案。
  預設關閉，而且只監聽 `127.0.0.1`。
- **主控權在你手上：** Agent 開的分頁會標上 `AI` 並即時顯示輸出，`rm -rf`、`sudo`、`reboot` 這類指令會等你核准，
  按 **Pause** 可以立刻擋下 Agent 的所有寫入動作。
- **編輯遠端檔案：** 用內建編輯器，或用你自己的程式、存檔自動上傳；root 擁有的檔案可以用 sudo 開啟。
- **哪裡都連得到：** ProxyCommand 與 Cloudflare Access、SSH 連接埠轉發（`-L` / `-R` / `-D`），
  序列埠拔掉再插回會自動重連。
- **手機也能連 SSH：** Android App 可匯入電腦版備份的連線，有指令歷史、鍵盤上方的終端機按鍵，
  並內建 Cloudflare Access（[使用說明](docs/android.zh-TW.md)）。
- **輕量的架構：** 微核心加模組，在設定中關掉的功能完全不會啟動。

Windows 與 Linux 優先；macOS 版本有提供，但尚未測試。Android App 是第一個測試版。

## 安裝

**Windows：** [下載安裝檔（x64）](https://github.com/ChengYouZhan/TernTerm/releases/latest/download/Ternterm-windows-x64-setup.exe)，或在 PowerShell 執行：

```powershell
irm https://github.com/ChengYouZhan/TernTerm/releases/latest/download/Ternterm-windows-x64-setup.exe -OutFile $env:TEMP\ternterm-setup.exe; & $env:TEMP\ternterm-setup.exe
```

**Linux（x64）：**

```sh
mkdir -p ternterm && curl -L https://github.com/ChengYouZhan/TernTerm/releases/latest/download/Ternterm-linux-x64.tar.gz | tar xz -C ternterm && ./ternterm/ternterm
```

**Android 8.0 以上（arm64，測試版）：** 用手機開啟 [Ternterm-android.apk](https://github.com/ChengYouZhan/TernTerm/releases/latest/download/Ternterm-android.apk)，
Android 詢問時允許瀏覽器安裝應用程式。目前尚未在 Play 商店上架。
如何帶入電腦上的連線，請看 [Android 使用說明](docs/android.zh-TW.md)。

這些連結永遠指向最新版。Windows 安裝檔不需要系統管理員權限，會安裝到 `%LOCALAPPDATA%\Programs\Ternterm`，
並可把 `ternterm-cli` 加入 PATH。也有[免安裝 zip](https://github.com/ChengYouZhan/TernTerm/releases/latest/download/Ternterm-windows-x64-portable.zip)：
解壓縮到任何地方後執行 `ternterm.exe`；在 **設定 → 命令列工具** 可以把 `ternterm-cli` 加入 PATH。
Windows 10/11 需要 WebView2 runtime，Windows 11 已內建。
執行檔尚未簽章，第一次啟動時 SmartScreen 可能會警告，請選 **其他資訊 → 仍要執行**。
未經測試的 macOS 版本在[版本頁面](https://github.com/ChengYouZhan/TernTerm/releases)，
也可以從原始碼建置（見[開發](#開發)）。[更新內容](https://github.com/ChengYouZhan/TernTerm/releases/latest)

## 連接 MCP 客戶端

1. 在 Ternterm 左側邊欄打開 **Agent** 分頁，按 **Enable MCP Server**。
2. 按 **Copy MCP Config**，貼到客戶端的 MCP 設定裡（Claude Desktop、Cursor、Claude Code 等），
   路徑已經自動填好：

   ```json
   {
     "mcpServers": {
       "ternterm": {
         "command": "C:\\path\\to\\ternterm.exe",
         "args": ["--mcp-stdio"]
       }
     }
   }
   ```

3. 讓 Ternterm 保持開著，請 Agent 連到伺服器或裝置。在預設的 **Semi-auto** 模式下，
   讀取和一般指令會直接執行，危險的指令會在 Agent 分頁等你決定。

`ternterm --mcp-stdio` 不會開第二個視窗，它會連到正在執行的 Ternterm。HTTP/SSE、控制模式、
完整工具清單和 `ternterm-cli` 請看 [MCP 說明](docs/mcp-guide.zh-TW.md)。

## 截圖

| SSH 終端機 + SFTP 檔案面板 | 內建編輯器（遠端檔案） |
|---|---|
| ![SSH 連線與檔案面板](docs/images/ssh-session.jpg) | ![編輯伺服器上的 config.yaml](docs/images/editor.jpg) |
| **新增 SSH 連線（Cloudflare Access）** | **序列埠，Hex 檢視** |
| ![使用 Cloudflare Access 代理的 SSH 設定視窗](docs/images/ssh-dialog.jpg) | ![以 Hex 檢視序列埠資料](docs/images/serial-hex.jpg) |

## 快速上手

**SSH 連到伺服器**

1. 按 **+ SSH…**，填入 *Host*、*Port*、*User*，選擇 *Password* 或 *Private key*。
2. 按 **Connect**；如果只想先存起來，按 **Save** 就會存到側邊欄，不會連線。
3. 第一次連線時，確認主機金鑰指紋後按 **Trust and connect**。
4. 左側檔案面板會跟著這個連線：雙擊開資料夾、拖檔案進來上傳、雙擊檔案用內建編輯器開啟。

**透過 Cloudflare Access**（例如放在 Cloudflare Tunnel 後面的樹莓派）

1. 安裝 `cloudflared`（`brew install cloudflared`、`winget install Cloudflare.cloudflared` 等）。
2. 在 SSH 設定視窗把 *Proxy / Tunnel* 設成 **Cloudflare Access (cloudflared)**，*Host* 填 Access 的網域
   （例如 `ssh.example.com`）。Ternterm 會替你執行 `cloudflared access ssh --hostname %h`；
   第一次連線會開瀏覽器讓你登入 Access。

**序列埠 / ADB**

插上的序列埠和 Android 裝置會自動出現在側邊欄。點一下、選好鮑率就能連線；二進位協定可以切到 **Hex** 檢視。

SSH 設定填到一半關掉了？設定會存成草稿，下次打開自動帶回來（密碼不會保留）。連線失敗也會先存好設定，
只要修正錯的地方就好。

## 開發

技術：Go + [Wails v2](https://wails.io)（後端）、React + TypeScript + xterm.js（前端）。

需要 Go 1.22+、Node.js 20+、Wails CLI：

```powershell
go install github.com/wailsapp/wails/v2/cmd/wails@latest
```

> `build/bin/ternterm-dev.exe` 是 `wails dev` 的暫存檔，`wails dev` 結束或重新編譯時會自動刪除，
> 請不要直接執行它；要單獨執行請用 `wails build` 產出的 `ternterm.exe`。

```powershell
wails dev      # 開發模式（熱重載），也可用瀏覽器開 http://localhost:34115
wails build    # 產出 build/bin/ternterm(.exe)
go test ./...  # 後端單元測試
go run ./cmd/devsshd   # 本機測試用 SSH+SFTP 伺服器：127.0.0.1:2222，帳密 dev / dev
go run ./cmd/devllm    # 假的 OpenAI 相容 LLM（127.0.0.1:11435，模型 devllm），測試 LLM 插件用
$env:TERNTERM_DEV_SERIAL = '1'   # 列出假的 LOOP0 序列埠（回顯 + 每秒 tick），不接硬體也能試 Serial 功能
go run ./cmd/genicon   # 重新產生圖示（build/appicon.png、build/windows/icon.ico、docs/ternterm.svg）
```

Linux 另需：`libgtk-3-dev libwebkit2gtk-4.1-dev`（build 時加 `-tags webkit2_41`）。

## 架構

```
main.go / app.go          Wails 進入點；App 是前端可呼叫的薄橋接層
internal/
  module/                 微核心：Module 介面 + Manager（啟動/停止/執行期開關）
  config/                 使用者設定（<UserConfigDir>/Ternterm/config.json）
  events/                 Emitter：後端 → 前端事件（與 Wails runtime 解耦）
  wailsevents/            電腦版的 Emitter（Wails runtime）
  terminal/               終端 session 管理；Backend 介面（PTY/SSH/Serial/ADB 共用）
  localshell/             模組：本機 Shell（Windows ConPTY / Unix PTY）+ 本地檔案管理（磁碟清單、複製佇列、編輯器）
  sshterm/                模組：SSH（密碼/金鑰、ProxyCommand/Cloudflare Access、known_hosts 指紋確認、~/.ssh/config 匯入、分組與標籤）
  sshfwd/                 模組：SSH 埠轉發（Local -L / Remote -R / Dynamic SOCKS5 -D，共用既有 SSH 連線）
  sysmon/                 模組：系統監控（遠端 SSH Linux 與本機 Windows Win32 API / Linux，含 CPU/GPU 溫度）
  sessionlog/             模組：終端機即時日誌錄製（支援去除 ANSI 色碼與每行時間戳）
  scripts/                模組：程式化腳本自動化引擎（本機 HTTP/NDJSON RPC、Stdio 模式與 `ternterm.py`）
  mcp/                    模組：內建 MCP Server（預設關閉；HTTP/SSE + `--mcp-stdio`，半自動／手動／全自動安全模式）
  backup/                 設定與連線清單 JSON 匯出/匯入（自動排除所有密碼）
  updater/                手動檢查 GitHub Release 更新（SHA-256 驗證、403 限流降級、自動解壓縮重啟）
  xfer/                   共用傳輸佇列 + tar 打包/解包（SFTP、ADB 面板共用）
  sftpfs/                 模組：SFTP 檔案面板（共用 SSH 連線、並行讀寫；資料夾走 tar over SSH）
                          + 遠端編輯（edit.go 內建編輯器讀寫、external.go 外部程式存檔自動上傳）
  secrets/                OS Keychain；無 Keychain 時回退主密碼加密檔 vault.json
  osutil/                 用系統預設程式開檔、開啟資料夾、在檔案總管中顯示
  testsshd/               測試用 SSH+SFTP 伺服器（單元測試與 cmd/devsshd 共用）
  serialconsole/          模組：Serial Console（baud/parity/stop bits/Enter 換行、拔插自動重連）
  history/                模組：每台機器的命令歷史與收藏（history.json，明文；開頭有空白的命令不記錄）
  adb/                    模組：ADB（adb server 協定：track-devices、shell v2、sync 檔案傳輸）
  textfile/               內建編輯器共用的文字處理（換行、BOM、衝突錯誤）
  plugin/                 模組：插件探索（內建 + 使用者資料夾）、權限、插件資料
  llm/                    本地 LLM 客戶端（OpenAI 相容 API，串流回覆）
  fakesh/                 測試用：模擬遠端 shell 指令（tar/rm/mkdir/mv/du）
  device/                 設備註冊表 + Serial 埠枚舉（每 2 秒輪詢，有變化才推送）
  cfaccess/               手機用的 Cloudflare Access 用戶端（瀏覽器登入 + WebSocket，不需 cloudflared）
  mobilecore/             Android 版後端：以 JSON 呼叫 sshterm、history、backup
mobile/                   mobilecore 的 gomobile 綁定
android/                  Android App（Kotlin 外殼，見 docs/android.zh-TW.md），介面在 frontend/src/mobile/
frontend/src/
  App.tsx                 Home 分頁 + 側欄（SSH/ADB 分頁時切換成對應的檔案面板）+ 雙欄分割分頁
  MenuBar.tsx             無邊框自訂標題列與選單（File / Edit / View / Settings）
  SettingsDialog.tsx      統一設定視窗（外觀與語言、模組、插件）
  Dialogs.tsx             Serial / ADB / SSH 設定對話框（含 ProxyCommand、host key 確認、主密碼解鎖）
  FilePanel.tsx           檔案側欄（Local、SFTP 與 ADB 共用；副檔名圖示、排序、快速篩選、拖放、滑鼠側鍵上下頁與鍵盤快捷操作）
  fileApi.ts              檔案面板 API：依 fsId 選 Local、SFTP 或 ADB 後端
  ImageTab.tsx            內建圖片預覽分頁（縮放、符合視窗、透明棋盤格背景）
  ScriptsPanel.tsx        程式化自動化腳本側欄面板（執行／停止／內建編輯／即時日誌）
  AgentPanel.tsx          MCP Server 控制、安全模式、Agent 已連線設備、指令稽核紀錄與敏感指令確認
  Transfers.tsx           傳輸清單（引擎、進度、備註）
  i18n.tsx                多國語言支援（English / 繁體中文）
  HistoryPanel.tsx        目前終端機那台機器的命令歷史（收藏、Ctrl+1…9）
  cmdcapture.ts           按 Enter 時從畫面讀出命令
  shellstate.ts           追蹤終端機目錄（OSC 7），給檔案面板的 cd / 跟隨按鈕用
  rxformat.ts             接收資料格式化：行時間戳記、Serial hex dump、hex 解析
  plugins/                插件宿主：PluginDock（沙箱 iframe + 權限橋接）、sdk.ts（插件內的 fx API）、設定
plugins/                  內建插件（嵌入 exe）
docs/plugins.md           插件開發說明
  EditorTab.tsx           內建 CodeMirror 編輯器分頁（工具列、Ctrl+S 存回遠端、衝突提示）
  TerminalView.tsx        xterm.js ↔ 後端 session（複製貼上、搜尋列、深淺色主題、時間戳記欄、Serial 文字/Hex 列）
```

### 事件

| 事件 | 內容 |
|---|---|
| `term:data:<id>` | base64 終端輸出 |
| `term:exit:<id>` | 結束原因 |
| `devices:changed` | 完整設備清單（僅在變化時送出） |
| `transfer:update` | 單一傳輸的快照（進度每 150ms 最多一次） |
| `llm:chunk` / `llm:done` | LLM 串流回覆片段 / 完成（依 request id） |
| `edit:update` | 外部編輯的狀態（watching / uploading / synced / conflict / error / stopped） |
| `history:changed` | 命令歷史有變動的機器 key |
| `sshfwd:changed` | 使用中的 SSH 埠轉發清單（`[]sshfwd.TunnelStatus`） |
| `sessionlog:changed` | 進行中的終端機日誌錄製清單（`[]sessionlog.Status`） |
| `scripts:changed` | 執行中與近期腳本紀錄（`[]scripts.RunStatus`） |
| `scripts:notify` | 腳本觸發的 Toast 通知 |
| `scripts:highlight` | 腳本觸發的終端機行高亮標記 |
| `mcp:status` | MCP Server 狀態、安全模式、暫停與待確認數（`mcp.StatusSnapshot`） |
| `mcp:activity` | Agent 已連線設備、指令稽核紀錄與待確認佇列（`mcp.ActivitySnapshot`） |
| `term:opened` | 後端開啟的新終端分頁通知（例如由 MCP Agent 開啟） |
| `updater:progress` | 更新下載／驗證／解壓縮／重啟進度（`updater.Progress`） |

### 新增一個模組

1. 實作 `module.Module`（`ID / Name / DefaultEnabled / Start / Stop`）。
2. 在 `app.go` 的 `mods.Register(...)` 加入。
3. 需要給前端呼叫的功能，在 `App` 加方法（`wails dev` 會自動產生 TS binding）。

## 路線圖

- [x] P1：骨架、模組開關、本機 Shell、Serial/ADB 設備即時偵測
- [x] P1：SSH 連線（密碼/金鑰、ProxyCommand/Cloudflare Access、host key 確認）、儲存連線設定
- [x] P3（提前）：Serial Console 連線、ADB shell
- [x] P1：SFTP 側欄（並行傳輸、拖放上傳、傳輸佇列、排序與快速篩選、副檔名圖示）
- [x] P2（部分）：SSH 密碼存 OS Keychain；無 Keychain 時用主密碼加密檔
- [x] P2：Host key 變更時提示（使用者明確確認才替換）
- [x] P2：遠端檔案直接編輯（內建 CodeMirror 編輯器 + 外部程式存檔自動上傳）
- [x] 以 sudo 編輯 SSH 上需要 root 權限的檔案（存檔被拒時詢問，或右鍵「以 sudo 編輯」；密碼不會被儲存）
- [x] P2：Home 分頁、SSH 分頁時側欄切換為 SFTP、雙欄分割視窗與可拖曳分頁
- [x] P2：資料夾傳輸打包成單一 tar 串流、刪除資料夾用 `rm -rf`（遠端沒有 tar/rm 時自動回退逐檔 SFTP）
- [ ] 之後：rsync over SSH（暫緩）
- [x] P3：ADB 檔案面板（sync 協定；資料夾走 tar、mkdir/改名/刪除走 shell v2；內建編輯器可直接改裝置上的檔案）
- [x] P3：Serial 拔插自動重連、Hex 檢視（Hex dump、Hex 送出）
- [x] P4：Plugin API（JS 插件跑在沙箱 iframe、權限同意、插件獨立 i18n、本地 LLM 代理；見 docs/plugins.md）
- [x] P4：內建插件 LLM 錄製（把終端操作寫成腳本）、LLM 助手（看日誌/錯誤、教指令、可摺疊思考過程）
- [x] P3：每台機器的命令歷史與收藏（點一下輸入命令、Ctrl+1…9 輸入第 1–9 個收藏；Enter 由你按）
- [x] P3：檔案面板 ↔ 終端機目錄同步（讓終端機 cd 到這裡／跳到終端機目錄，透過 OSC 7）
- [x] P3：檢視 → 接收行加上時間戳記
- [x] P4：SSH 埠轉發（-L / -R / -D）、程式化腳本引擎（`docs/scripts-rfc.zh-TW.md`）與內建 MCP Server + Agent 即時監控面板（`docs/mcp-guide.zh-TW.md`）
- [x] P4：Local Shell 本地檔案管理、檔案面板滑鼠側鍵上下頁與鍵盤快捷操作、內建圖片預覽（Local / SSH / ADB）
- [x] P4：系統監控（遠端 SSH Linux 與本機 Windows / Linux，含 CPU / GPU 溫度）
- [x] P4：終端機即時日誌錄製（去 ANSI / 時間戳）與目前輸出匯出
- [x] P4：`~/.ssh/config` 匯入、Saved SSH 可摺疊資料夾分組、標籤與搜尋
- [x] P4：設定與連線清單 JSON 備份／還原（不含密碼）與手動 GitHub Release 自動更新重啟
- [x] Android 版第一階段：SSH 終端機、指令歷史、Cloudflare Access、匯入電腦版備份（`docs/android.zh-TW.md`）
- [ ] Android 版第二階段：可含密碼的加密匯出檔、指紋解鎖、SFTP

## 名字的由來

> **Tern + terminal。** Tern 是燕鷗，飛得快、遷徙得遠，北極燕鷗每年往返南北極。
> Ternterm 想做的就是這樣的終端：輕快，又能飛到任何地方——遠端主機、序列埠上的開發板、
> USB 連著的 Android 裝置，都在同一個視窗裡。
>
> 圖示是一個終端提示字元 `>_`，只是 `>` 換成了一隻滑翔的燕鷗：白色的身體、淡藍的翅膀、
> 黑色的頭頂和張開的喙，後面跟著游標 `_`。燕鷗代表「快」，終端底色和游標讓你在工作列上
> 一眼認出這是終端。圖示由 `go run ./cmd/genicon` 產生（SVG、PNG、ICO 一次輸出）。

## 授權

[Apache License 2.0](LICENSE)。Ternterm 的名稱與圖示不在授權範圍內（授權第 6 條），
散布修改版本時請使用其他名稱與圖示，詳見 [NOTICE](NOTICE)。
