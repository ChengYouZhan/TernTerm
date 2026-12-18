# Ternterm MCP Server 使用教學

> [English](mcp-guide.md) | **繁體中文** | [給 Agent 的操作說明](mcp-agent-instructions.md) | [已知問題與改善規格 (RFC)](mcp-improvements-rfc.zh-TW.md)

Ternterm 內建標準 **Model Context Protocol (MCP)** 伺服器，讓外部 AI Agent（如 Claude Desktop、Cursor、Antigravity、Claude Code 等）可以直接操作整個 Ternterm——包含探索 Serial/ADB 裝置、開啟 SSH/Serial/ADB/Local 連線、執行終端指令、讀取輸出、管理遠端與本地檔案、建立埠轉發與執行自動化腳本——同時**你可以在介面上即時看到 Agent 連了哪些設備、輸入了哪些指令**。

## 1. 手動啟用 MCP Server（預設關閉）

基於安全考量，`mcp` 模組**預設為關閉**，需要由你手動開啟：

1. 打開 Ternterm，點擊左側欄的 **Agent** 分頁（或前往 **設定 → 模組管理**）。
2. 點擊 **啟用 MCP Server**。
3. Ternterm 會在僅限本機的 `127.0.0.1:24680` 啟動伺服器，並於 `<UserConfigDir>/Ternterm/mcp.json` 自動建立隨機 Bearer Token。

## 2. 連接你的 AI Agent 工具

### 方式一：Stdio 模式（推薦，免手動貼 Token）
大多數 MCP 用戶端（Claude Desktop、Cursor、Antigravity、Claude Code）都支援 Stdio 模式。在 **Agent** 分頁點擊 **複製 MCP 設定**，貼到你的 MCP 設定檔即可：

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

`ternterm --mcp-stdio` 不會另開視窗，而是自動讀取本機 `mcp.json` 的 Port 與 Token，將 stdin/stdout JSON-RPC 轉發給正在執行的 Ternterm GUI 視窗。

### 方式二：Streamable HTTP / SSE
若 Agent 工具使用 HTTP 連線：
- **Streamable HTTP 端點**：`POST http://127.0.0.1:24680/mcp`
- **SSE 端點**：`GET http://127.0.0.1:24680/sse`
- **驗證標頭**：`Authorization: Bearer <token>`（可在 Agent 分頁展開「連線教學與設定」一鍵複製或重設 Token）。

## 3. 三段安全控制模式

你隨時可以在 **Agent** 分頁切換控制模式：

| 模式 | 行為說明 |
|---|---|
| **半自動（預設）** | 唯讀查詢（`discover`、`read_output`、`sysmon_sample`、`fs_op` 的 `list`/`read`、`ssh_forward` 的 `list`、`script` 的 `list`）與一般指令自動執行；遇到**敏感動作**（如 `rm -rf`、`sudo`、`reboot`、`shutdown`、`dd`、`mkfs`、`fastboot`、`flash`、`kill -9`、`send_input` 傳送 `hex`、`fs_op` 執行 `remove`、透過 `fs_op` `write` 或 `fs_transfer` `upload` 寫入系統目錄）時暫停並於 UI 詢問你。 |
| **手動** | 所有會改變狀態的操作（連線、送出指令、寫檔、跑腳本）都會先詢問確認。 |
| **全自動** | 所有操作自動執行，不彈出詢問（仍會完整記錄，且可隨時按緊急暫停）。 |

### 遇到詢問時的三種選擇
1. **允許執行**：立刻放行該次操作。
2. **拒絕**：阻擋該次操作並回報給 Agent。
3. **其他方法…**：輸入你的替代指示或改採的做法（例如：「*先不要重開機，改查 `dmesg | tail -n 50`*」），Ternterm 會取消原指令並將你的指示直接回傳給 Agent，讓 Agent 改用你的方式執行。

### 緊急暫停（Kill Switch）
點擊 Agent 分頁頂端的 **緊急暫停**，會立刻阻擋所有 Agent 寫入動作（唯讀查詢不受影響）。

## 4. 全程可視化監控

- **分頁 `AI` 徽章**：凡是 Agent 開啟的終端機分頁都會自動出現在視窗並標記 **`AI`** 徽章，你可以即時觀看畫面並隨時手動接手輸入。
- **Agent 已連線設備**：列出所有 Agent 連線或操作中的設備卡片、已執行指令數，點擊卡片立即跳轉到該分頁，或一鍵關閉連線。
- **Agent 指令與操作紀錄**：即時更新的時間軸，清楚顯示每筆動作的時間、目標設備、輸入的完整指令與狀態，支援關鍵字篩選與清除。

## 5. 精簡 11 工具架構與可靠互動

Ternterm 提供 **8 個核心工具** 與 **3 個依模組啟用狀態動態顯示的進階工具**（切換模組時會透過 SSE 廣播 `notifications/tools/list_changed`）：

- **核心工具（8 個）**：
  - `discover`（`scope`：`all` | `sessions` | `profiles` | `devices`）— 探索已連線裝置、已儲存 SSH 設定檔（不回傳密碼）與開啟中的終端機 Session（含 `state`、`cols`/`rows`、`cursor`、`idleMs`、`altScreen`、`currentLine` 與 `promptHint`：`idle` / `busy` / `password_prompt` / `pager` / `alt_screen`）。
  - `open_session`（`kind`：`local` | `ssh` | `serial` | `adb`）與 `close_session` — 開啟與關閉終端機分頁。
  - `exec`（`target`：`"local"`、`"adb:<serial>"` 或 SSH `"<sessionId>"`）— 不經過互動式 PTY，直接回傳分離的 `stdout`、`stderr`、`exitCode`、`timedOut` 與 `durationMs`（同樣受安全審核控管，並即時串流到唯讀 `AI Exec` 分頁與審計紀錄）。
  - `send_input` — 傳送自動分塊節流與正規化換行的 `text`，加上 `enter: true` 會按下 Enter（寫入前擷取並回傳 `cursor`，可帶入 `waitPattern` 一次完成送出與等待），或傳送原始 `hex` 位元組。
  - `read_output` — 採用有狀態 `vtBuffer` 清理 ANSI/VT 控制碼，支援傳入 `sinceCursor` 增量讀取與 `waitPattern` 樣式等待。
  - `fs_op`（`action`：`list` | `read` | `write` | `remove`）與 `fs_transfer`（`direction`：`upload` | `download`）— 支援 `local`、SFTP 與 ADB 的目錄/文字檔操作與即時進度檔案傳輸。
- **模組閘控進階工具（3 個）**：
  - `ssh_forward`（`action`：`list` | `add` | `remove`）— 於 `sshfwd` 模組啟用時提供。
  - `script`（`action`：`list` | `run` | `stop`）— 於 `scripts` 模組啟用時提供。
  - `sysmon_sample`（`sessionId`）— 於 `sysmon` 模組啟用時提供。

## 6. 命令列工具（`ternterm-cli`）與進階參數

多步驟本機＋遠端流程（編譯 → 上傳 → 遠端執行 → 下載）建議使用輕量純 console 的 `ternterm-cli`。每個 release 都會把它放在 `ternterm.exe` 旁邊（從原始碼建置：`go build ./cmd/ternterm-cli`）。它透過本機 `/api/call` 與執行中的 Ternterm GUI 通信，共用相同的 Bearer token 與安全模式。

- **加入 PATH**：Windows 安裝檔有「Add ternterm-cli to PATH」選項（加入安裝資料夾）。用 zip 的話，請在 **設定 → 命令列工具** 操作：Ternterm 會把 CLI 複製到固定的資料夾（`%LOCALAPPDATA%\Ternterm\bin`，Linux／macOS 是 `~/.local/bin`），PATH 只加入這個資料夾，所以之後移動解壓縮的資料夾也不會讓指令失效。每次啟動都會更新這份複本。Linux 和 macOS 不會修改 shell 設定檔；如果 `~/.local/bin` 不在 PATH 上，設定頁會顯示要加入的那一行。
- **更新**：程式內的自動更新會同時替換 `ternterm.exe` 和 `ternterm-cli`。CLI 和執行中的 Ternterm 版本不同時，CLI 會在 stderr 印出一次警告。

- **旗標位置**：`exec` 與 `send` 的 ternterm 旗標必須寫在 `<target>` 之前；需要原樣傳送同名旗標時請在 `<target>` 後加 `--`。
- **多行腳本與換行**：使用 `-f <file>`、`--stdin` 或 `-` 傳入腳本；送往非 local 目標時會自動將 CRLF 轉成 LF（加 `--keep-crlf` 可保留）。在 Git Bash 下建議把整段遠端指令用單引號包成單一參數，或設 `MSYS_NO_PATHCONV=1`。
- **local 路徑**：CLI 會依呼叫端目前目錄將 `local` 相對路徑（與 `exec local` 的 cwd）轉為絕對路徑；直接呼叫 MCP 時 `local` 檔案路徑必須為絕對路徑（`exec local` 未指定 `cwd` 時預設為家目錄）。
- **背景工作**：`exec -b` 立即回傳 `jobId`；`job follow <id>` 可即時串流輸出（沒有換行的提示或進度條在輸出暫停約 200ms 後也會顯示；工作結束時會把緩衝區剩下的輸出全部印完；Ctrl+C 只停止跟看，不 kill 工作）；`job read`/`job wait` 預設從上次已交付位置續讀（加 `--from-start` 從頭讀；注意每個 job 共用一份已交付位置，多讀者同時讀會互相推進）；`job list` 預設不列同步短指令（`--all` 顯示全部）。
- **CLI 結束碼**：`0..255` 遠端結束碼、`1` CLI／連線錯誤、`2` 用法／旗標錯誤、`124` 逾時或仍在執行、`130` `job follow` 被 Ctrl+C 中斷（工作仍在跑）、`137` 已被 kill；`--json` 模式也回傳相同結束碼。
- **隱藏進階 MCP 參數**（為節省 token 不列在 `tools/list`，伺服器仍完整支援）：`exec`（`maxBytes`、`rawAnsi`、`killOnTimeout`）、`exec_job`（`maxBytes`、`rawAnsi`）、`send_input`（`normalizeNewlines`）、`read_output`（`maxBytes`）。
- **舊版 Android 裝置（< 7，不支援 shell protocol v2）**：對 `adb:<serial>` 的 `exec` 會退回舊的 `exec:`（Android 5–6）或透過 PTY 的 `shell:`（Android 4）服務。stderr 會併入 stdout、stdin 會被關閉，exit code 由一行標記取得並從輸出中移除。指令長度上限約 4 KB，更長的腳本請先上傳成檔案再執行。
- **Windows local PowerShell**：指令原封不動存成私有暫存資料夾中的 `script.ps1`（UTF-8 含 BOM），再由一段很短的 `-Command` 前導程式執行：不受 32 KB 命令列限制、錯誤位置就是你自己的行號、`using namespace`／`param` 可正常使用。結束碼規則：終止性錯誤只印訊息並 exit 1；否則為 `$LASTEXITCODE`，也就是**最後一個原生程式**的結束碼或 `exit N` 的值。前面有原生程式失敗時，即使後面的 cmdlet 成功，整體仍視為失敗；要覆蓋請在最後加 `exit 0`。非終止錯誤（`Write-Error`）維持 PowerShell 預設語意（exit 0），需要嚴格模式請在指令前加 `$ErrorActionPreference = 'Stop'`。
