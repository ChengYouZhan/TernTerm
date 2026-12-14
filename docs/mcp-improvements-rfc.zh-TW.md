# RFC：MCP Server 實測問題紀錄與改善規格書

> [MCP 使用教學](mcp-guide.zh-TW.md) | [給 Agent 的操作說明](mcp-agent-instructions.md)  
> 狀態：**草案（待實作）**  
> 範圍：改善 `internal/terminal` 共用終端層與 `internal/mcp` 工具介面，解決實際操作中遇到的競態條件、多行輸入遺失、ANSI 清理不完整、缺乏增量讀取、Session 狀態不足與缺少非互動式 Exit Code 等問題。所有變更均維持與現有 MCP 工具**完全向後相容**。

---

## 一、實測問題紀錄與根因盤點

以下紀錄來自實際透過外部 AI Agent 操作 Ternterm MCP Server 時踩到的問題：

| # | 實測問題 | 實際現象 | 對應程式碼 | 根本原因 |
|---|---|---|---|---|
| 1 | `send_input` + `wait_for_output` 有 Race Condition（競態條件） | 兩次呼叫 `wait_for_output` 都回傳 `terminal: expect timeout`，但改用 `read_output` 一看，指令早在 `wait_for_output` 開始監聽之前就已跑完並印出 marker。兩次 MCP tool call 之間有 1–3 秒的 LLM 往返時間。 | `internal/terminal/observer.go` | `Expect()` 在呼叫當下才透過 `AddTap()` 訂閱後續資料，不會回頭掃描已經進入緩衝區的輸出。 |
| 2 | 多行文字 / Heredoc 透過 `send_input` 送出時，後段指令未執行 | 一次送出 `sudo python3 - <<'PY' ... PY` 後面接著 6 行 `sudo systemctl ...`，結果 Python 區塊有執行，但後面的 6 行沒有真正跑起來；最後改用 `&&` 串成單行才成功。 | `internal/terminal/terminal.go` | `Write()` 單次 `io.WriteString()` 直接灌入整段字串，未處理 `\n → \r` 正規化，也未做分塊節流（chunking/pacing），易觸發 PTY 輸入佇列溢位或在 `sudo`/子行程切換 termios 時丟失緩衝區。 |
| 3 | `read_output` 的 ANSI 清理不完整 | 工具說明寫 `ANSI-stripped`，但實際回傳仍夾雜：<br>• 冒號分隔的 256 色 SGR：`\u001b[0;1;38:5:185m`、`\u001b[0;38:5:245m`<br>• Keypad 模式切換：`\u001b=`、`\u001b>`<br>• 退格與響鈴字元：`cd or\b\bproject/c\u0007\b\u0007`、`eo\blec_fish_bowl/`<br>• 一行連印幾十次 `pi@dennispi:... $` 的殘影 | `internal/terminal/observer.go` | `ansiRe` 漏掉 CSI 冒號參數（`38:5:185`）、Keypad 模式（`\x1b=`/`\x1b>`）與字元集指定（`\x1b(B`）；跨封包截斷的轉義序列無法辨識；且僅粗暴移除 `\r`，未模擬 `\r` 回行首覆寫與 `\b` 退格刪除。 |
| 4 | 缺乏增量輸出（Incremental Read）與回傳範圍控制 | `read_output` 只能拿「最後 N 行」，會混到前幾個指令的歷史輸出；指令輸出超過 N 行又會被截斷。 | `internal/mcp/mcp.go` | `lineRing` 沒有單調遞增游標（cursor），無法精準只讀「剛才那段指令的輸出」。 |
| 5 | `list_sessions` 資訊過少 | 目前僅回傳 `id`、`title`、`kind`、`machine`，看不到：<br>• 連線狀態（`connected` / `disconnected` / `reconnecting`）<br>• 是否正在執行前景程式（`busy` / `idle`）或卡在互動提示（`less` pager、`sudo` 密碼提示）<br>• 終端機尺寸（`cols × rows`）與最後活動時間<br>• 目前游標所在行內容（例如使用者已先打了半截 `cd project/elec_fish_bowl/` 尚未按 Enter，Agent 直接送指令會接在後面報錯） | `internal/terminal/terminal.go` | `terminal.Info` 僅記錄靜態識別資訊，未追蹤連線狀態、尺寸、活動時間、alt-screen 狀態與目前游標行內容。 |
| 6 | PTY 無法直接取得指令 Exit Code | 透過 PTY 跑指令時，Agent 無法直接知道指令成功或失敗，只能手動包 `; echo __DONE__ $?` 來判斷，且容易被使用者未送出的輸入或 `less` pager 干擾。 | `internal/mcp/mcp.go` | 缺少非互動式執行工具（不經互動式 PTY、直接回傳 `stdout`、`stderr`、`exitCode`）。 |

---

## 二、各連線類型改善範圍對照表

改善分為兩層：**共用終端層（第 1～5 項）** 與 **非互動式執行工具（第 6 項）**。

| 改善項目 | Local Shell | SSH | Serial | ADB Shell | 實作層級 |
|---|:---:|:---:|:---:|:---:|---|
| 1. 輸出游標 `cursor` + `sinceCursor` + `send_input(waitPattern)` | ✅ | ✅ | ✅ | ✅ | 共用 `internal/terminal.Manager` |
| 2. `WritePaced` 多行分塊節流與換行正規化 | ✅ | ✅ | ✅ | ✅ | 共用 `internal/terminal.Manager` |
| 3. 有狀態 `vtBuffer`（ANSI/VT 清理、`\r`/`\b` 覆寫、`altScreen`） | ✅ | ✅ | ✅ | ✅ | 共用 `internal/terminal.Manager` |
| 4. `read_output` 增量讀取與位元組上限 | ✅ | ✅ | ✅ | ✅ | 共用 `internal/terminal.Manager` + `internal/mcp` |
| 5. `list_sessions` 狀態增強（`state/cols/rows/idleMs/altScreen/currentLine/promptHint`） | ✅ | ✅ | ✅ | ✅ | 共用 `internal/terminal.Manager` + `internal/mcp` |
| 6. 非互動式執行（直接回傳 `stdout` / `stderr` / `exitCode`） | ✅ `local_exec` | ✅ `ssh_exec` | ❌ 硬體串列埠無獨立 exec channel | ✅ `adb_exec` | 各模組專屬頻道 + `internal/mcp` 統一審計 |

> **說明**：
> - **第 1～5 項**位於共用終端層 `internal/terminal`，只要改一次，**Local Shell、SSH、Serial、ADB Shell 四種連線會同時受惠**。
> - **第 6 項**非互動式執行工具規劃支援 `ssh_exec`（復用 `sshterm.Client`）、`adb_exec`（復用 `internal/adb/run.go` 的 `shell,v2` 協定）與 `local_exec`（`os/exec`），統一回傳 `stdout` / `stderr` / `exitCode` / `timedOut` / `durationMs`，並共用安全審核與 GUI 審計紀錄。Serial 因硬體介面限制無獨立 exec channel，維持透過共用終端層（第 1～5 項）改善。

---

## 三、詳細改善規格

### 1. 單調輸出游標（Output Cursor）與消除 Race Condition

在 `internal/terminal` 的輸出緩衝層引入**單調遞增游標 `cursor`（`uint64`）**，代表該 session 自建立以來清理後輸出串流的累計位元組偏移量：

- **資料結構升級**：
  - 保留滾動緩衝區（預設容量 `256 KB` 或 `4000` 行），記錄 `baseOffset uint64`（最早仍保留的位元組位置）與 `endOffset uint64`（目前最新位置）。
  - 當請求的 `sinceCursor < baseOffset` 時，標記 `truncated: true` 並從 `baseOffset` 開始回傳。
- **`send_input` 變更**：
  - **在寫入 PTY 之前**先擷取當前 `cursorBefore`，消除任何競態空窗。
  - 新增**可選參數**（一次呼叫完成「送出 + 等待 + 增量讀取」）：
    - `waitPattern` (`string`, optional)：送出後立刻從 `cursorBefore` 開始等待比對。
    - `regex` (`boolean`, default `true`)
    - `timeoutMs` (`integer`, default `10000`)
  - 回傳新增欄位（`cursor` 一律回傳；`nextCursor / matched / output` 僅在帶 `waitPattern` 時回傳）：
    ```json
    {
      "ok": true,
      "sessionId": "t1",
      "cursor": 14820,
      "nextCursor": 14950,
      "matched": true,
      "output": "..."
    }
    ```
- **`wait_for_output` 變更**：
  - 新增可選參數 `sinceCursor` (`integer`, optional)。
  - 若提供 `sinceCursor`，先鎖定並掃描 `[sinceCursor, endOffset]` 的現有緩衝區；**若已命中則立即回傳**，未命中才掛載監聽器等待後續輸出。
  - 回傳新增 `cursor`（命中結束後的最新游標）與 `output`（從 `sinceCursor` 到命中處的增量文字，上限預設 16 KB）。

---

### 2. `send_input` 多行安全寫入（Chunking & Pacing）

在 `internal/terminal` 新增 `WritePaced(ctx context.Context, id string, data string, opts WriteOptions) error`：

- **換行正規化**：
  - `normalizeNewlines`（預設 `true`）：將 `\r\n` 與 `\n` 統一轉為 `\r`（模擬真實鍵盤 Enter；若未來需送原始 LF 可設為 `false`）。
- **分塊與逐行節流**：
  - 單行短指令（`len <= 256` 且不含多行）：維持直接一次寫入，零延遲。
  - 多行或長字串（`> 256 bytes` 或包含多於一個換行）：
    - 以每塊上限 `256 bytes`（遇到 `\r` 優先切段）依序寫入。
    - 每塊之間間隔 `15ms`（每行結束後間隔 `25ms`），期間監聽 `ctx.Done()` 可隨時中斷。
- **Agent 操作指引更新**（`internal/mcp/instructions.go`）：
  - 明確建議 Agent：遇到多行腳本或 Heredoc 時，優先使用對應的非互動式執行工具（`ssh_exec` / `adb_exec` / `local_exec`）或「`fs_write_text` 寫暫存檔 → 執行」，而非透過 PTY 貼上大量多行指令。

---

### 3. 有狀態 VT/ANSI 解析與畫面行清理引擎（`vtBuffer`）

將 `internal/terminal/observer.go` 中無狀態的 `StripANSI` + `lineRing` 替換為**有狀態的終端串流清理器（`vtBuffer`）**：

- **完整的狀態機解析（跨 `Read()` 邊界不斷裂）**：
  - **CSI 序列**：`\x1b\[[\x30-\x3f]*[\x20-\x2f]*[\x40-\x7e]`（涵蓋 `38:5:185` 冒號分隔 SGR、私有模式 `?1049h` 等）。
  - **OSC 序列**：`\x1b\].*?(?:\x07|\x1b\\)`（視窗標題、OSC 7 路徑等）。
  - **DCS / APC / PM / SOS**：`\x1b[PX^_].*?\x1b\\`。
  - **2-byte 與字元集指定序列**：`\x1b[\x20-\x2f]+[\x30-\x7e]`（如 `\x1b(B`）與 `\x1b[\x30-\x7e]`（涵蓋 `\x1b=`、`\x1b>` Keypad 切換）。
  - 保留未收尾的轉義前綴於 parser state，待下一次 `Write()` 補齊後再處理。
- **行內游標編輯模擬（消除殘影與退格雜訊）**：
  - `\r`：將當前行游標歸零（後續字元覆寫原內容，避免數十次 prompt 殘影或進度條堆疊）。
  - `\b` (`0x08`)：游標左移 1 格（配合後續字元或空白覆寫，解決 `cd or\b\bproject` 雜訊）。
  - `CSI K`（Erase in Line：`0K` 清至行尾、`1K` 清至行首、`2K` 清整行）與 `CSI G / C / D`（水平游標移動）：同步更新當前行緩衝區。
  - 過濾 `\x07`（BEL）及其他不可見控制字元（保留 `\t`、`\n`）。
- **Alternate Screen 偵測**：
  - 偵測 `CSI ?1049h` / `?1047h` / `?47h` 設為 `altScreen = true`；收到對應 `l` 設為 `false`。
  - 供 `list_sessions` 直接回報是否正處於 `less` / `vim` / `htop` 等全螢幕介面。

---

### 4. `read_output` 增量讀取與範圍控制

擴充 `read_output` 參數與回傳結構（舊呼叫只傳 `sessionId` + `lines` 時行為完全不變）：

- **輸入參數**：
  | 參數 | 型別 | 預設 | 說明 |
  |---|---|---|---|
  | `sessionId` | `string` | (必填) | Terminal session ID |
  | `sinceCursor` | `integer` | (選填) | 若提供，僅回傳此游標之後的新增輸出 |
  | `lines` | `integer` | `50` | 未提供 `sinceCursor` 時取最後 N 行；有提供時作為最大行數上限（上限 500） |
  | `maxBytes` | `integer` | `32768` | 回傳文字最大位元組數，避免超過 LLM Context |
- **回傳格式**：
  ```json
  {
    "sessionId": "t1",
    "lines": ["..."],
    "cursor": 14820,
    "nextCursor": 15210,
    "truncated": false,
    "currentLine": "pi@dennispi:~/project $ "
  }
  ```

---

### 5. `list_sessions` 狀態與前景資訊增強

擴充 `terminal.SessionSnapshot`（保留原有 `id / title / kind / machine` 欄位）：

```json
{
  "id": "t1",
  "title": "dennispi",
  "kind": "ssh",
  "machine": "pi@dennispi:22",
  "state": "connected",
  "cols": 120,
  "rows": 36,
  "cursor": 15210,
  "lastOutputAt": 1734144000,
  "lastInputAt": 1734143995,
  "idleMs": 1250,
  "altScreen": false,
  "currentLine": "pi@dennispi:~ $ cd project/elec_fish_bowl/",
  "promptHint": "idle"
}
```

- **`state`**：`"connected"` | `"reconnecting"` | `"disconnected"`（在 `session` 上追蹤，並在 Serial 自動重連時更新）。
- **`cols` / `rows`**：於 `Attach()` 與 `Resize()` 時記錄。
- **`currentLine`**：取自 `vtBuffer` 當前游標所在行（限制最多 512 字元），讓 Agent 一眼看出使用者是否已經打了半截指令或停在某個提示。
- **`promptHint`**（輕量啟發式狀態提示）：
  - `altScreen == true` → `"alt_screen"`（如 `less` / `vim` / `top`）
  - `currentLine` 符合 `(?i)(password|passphrase).*:\s*$` → `"password_prompt"`
  - `currentLine` 符合 `--More--|^\(END\)|^:` → `"pager"`
  - `idleMs < 500` → `"busy"`
  - 其餘 → `"idle"`

---

### 6. 非互動式執行工具（`ssh_exec` / `adb_exec` / `local_exec`）

提供不經過互動式 PTY 的獨立執行工具，統一回傳結構、逾時控管、安全審核與 GUI 審計紀錄：

- **工具與底層頻道**：
  - `ssh_exec`：復用 `sshterm.Module.Client(sessionID)` 開獨立 SSH exec channel（`client.NewSession()`，不呼叫 `RequestPty`）。
  - `adb_exec`：復用 `internal/adb/run.go` 的 `shell,v2` 協定，分離 `stdout`、`stderr` 與 `exitCode`。
  - `local_exec`：透過 `os/exec` 在本機執行指令並擷取 `stdout`、`stderr` 與 `exitCode`。
- **共用輸入參數**：
  | 參數 | 型別 | 預設 | 說明 |
  |---|---|---|---|
  | `sessionId` / `serial` | `string` | (視工具而定) | `ssh_exec` 帶 `sessionId`、`adb_exec` 帶 `serial`、`local_exec` 可選 `cwd` |
  | `command` | `string` | (必填) | 要執行的指令（支援多行與 Heredoc） |
  | `timeoutMs` | `integer` | `30000` | 逾時毫秒數（上限 `300000`） |
  | `maxBytes` | `integer` | `65536` | `stdout` / `stderr` 各自截斷上限 |
- **統一回傳格式**：
  ```json
  {
    "target": "t1",
    "exitCode": 0,
    "stdout": "...",
    "stderr": "",
    "stdoutTruncated": false,
    "stderrTruncated": false,
    "timedOut": false,
    "durationMs": 142
  }
  ```
- **安全與 GUI 審計整合**（`internal/mcp/policy.go` & `internal/mcp/mcp.go`）：
  - `isMutatingTool()` 全部回傳 `true`（受 Kill Switch 與 `manual` 模式控管）。
  - `classifySensitive()` 對 `command` 套用與 `send_input` 完全相同的 `builtinSensitivePatterns` 與 `customPatterns`（例如 `sudo`、`rm -rf`、`systemctl restart` 在半自動模式一樣會彈出審核）。
  - `summarizeCommand()` 顯示實際執行指令，並在 `AgentPanel` 的指令紀錄列呈現（完成後於 `detail` 附註 `exit=<code>`）。

---

## 四、影響檔案與實作分期

| 優先序 | 項目 | 影響檔案 | 解決的痛點 |
|---|---|---|---|
| **P0（最關鍵）** | 1. 狀態機 `vtBuffer`（ANSI 清理 + `\r`/`\b` + `altScreen` + 單調 `cursor`）<br>2. `send_input` 回傳 `cursor` + 可選 `waitPattern`<br>3. `wait_for_output` / `read_output` 支援 `sinceCursor` | `internal/terminal/vtbuf.go`（新增）<br>`internal/terminal/observer.go`<br>`internal/terminal/terminal.go`<br>`internal/mcp/mcp.go` | 根治 Race Condition、亂碼殘影、增量讀取（適用全部四種連線） |
| **P0（最關鍵）** | 4. 新增 `ssh_exec` / `adb_exec` / `local_exec` + 安全審核 + 審計紀錄 | `internal/mcp/mcp.go`<br>`internal/mcp/policy.go`<br>`internal/mcp/instructions.go`<br>`internal/adb/run.go` | 取得精確 Exit Code、安全跑多行/Heredoc、不受 PTY 干擾 |
| **P1（高價值）** | 5. `send_input` 多行分塊與節流寫入（`WritePaced`）<br>6. `list_sessions` 狀態增強（`cols/rows/idleMs/altScreen/currentLine/promptHint`） | `internal/terminal/terminal.go`<br>`internal/mcp/mcp.go` | 解決多行貼上掉字、防止撞到使用者打一半的輸入或 `less` |
| **P2（文件與同步）** | 7. 更新 `docs/mcp-guide.md`、`docs/mcp-guide.zh-TW.md`、`docs/mcp-agent-instructions.md` | `docs/mcp-*.md` | 同步工具規格與最佳實務 |

---

## 五、驗證與測試計畫

實作完成後，需以 `go test ./internal/terminal/... ./internal/mcp/... ./internal/adb/...` 覆蓋以下案例：

1. **Race Condition 測試**：送出指令並立即輸出 marker 後，再以 `send_input` 回傳的 `cursor` 呼叫 `wait_for_output(sinceCursor)`，確認立即命中而非 timeout；同步驗證 `send_input(waitPattern)` 單次呼叫成功。
2. **多行寫入測試**：透過 mock `Backend` 送入 20 行 Heredoc + 後續 6 行指令，驗證 `\n → \r` 正規化、分塊大小 ≤ 256B 與完整送達無漏行。
3. **VT/ANSI 清理測試**：餵入實測出現的原始序列（`\x1b[0;1;38:5:185m`、`\x1b=`、`\x1b>`、`cd or\b\bproject\x07`、多次 `\rprompt $ ` 覆寫、跨 chunk 切斷的 CSI 序列），驗證輸出乾淨無控制碼與殘影。
4. **Session 狀態測試**：送入 `\x1b[?1049h` 驗證 `altScreen: true` 與 `promptHint: "alt_screen"`；送入未換行文字驗證 `currentLine` 正確反映。
5. **非互動式執行整合測試**：
   - 使用專案內建 `internal/testsshd` 驗證 `ssh_exec` 正常指令（`exitCode: 0`）、失敗指令（非 0 `exitCode` + `stderr`）、逾時中止、以及 `semi-auto` 模式下 `sudo` 指令觸發審核並記錄於 `Activity()`。
   - 驗證 `local_exec` 正常執行、失敗 `exitCode`、逾時中止與敏感指令審核。
   - 驗證 `adb_exec` 解析 `shell,v2` 的 `stdout` / `stderr` / `exitCode` 與審核紀錄。
