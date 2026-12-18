# RFC：ternterm-cli 實測問題與 MCP Token 瘦身規格書

> [MCP 使用教學](mcp-guide.zh-TW.md) | [前一份 RFC](mcp-improvements-rfc.zh-TW.md) | [改版前後差異對照](cli-mcp-before-after.zh-TW.md)
> 狀態：**已實作**（`exec --follow` 延後；第三輪審查修正見 §七）
> 範圍：`internal/mcp/cli.go`（CLI 用戶端）、`internal/mcp/jobs.go`（exec job）、
> `internal/mcp/format.go`（文字輸出）、`internal/mcp/mcp.go`（`toolDefinitions`）、
> `internal/mcp/instructions.go`（`AgentInstructions`）。

---

## 一、問題確認（對照原始碼）

| # | 回報問題 | 是否存在 | 根因（程式位置） |
|---|---|:---:|---|
| A1 | `ls local .` 列出的是 `ternterm.exe` 的目錄 | ✅ | `cliLS` 把 `"."` 原樣送出（`cli.go` `cliLS`），伺服器端 `localshell.List` 以 **GUI 行程的工作目錄** 解析相對路徑。`read`/`write`/`rm` 同樣如此；只有 `upload`/`download` 有做 `filepath.Abs`。`exec local` 未帶 `--cwd` 時，`cmd.Dir` 為空，也是在 GUI 行程目錄執行（`jobs.go` `runLocalBackground`）。 |
| A2 | 旗標寫在指令後面會被靜默吃進遠端指令 | ✅ | `cliExec` 用 `fs.Parse`，遇到第一個非旗標參數（target）就停止；之後所有 token 以空白 join 成 command。`cliSend` 同樣如此。這是**刻意**的（註解說 exec/send 的位置參數本身可能含旗標），但缺少誤用偵測。 |
| A3a | `job list` 混進同步 `exec` | ✅ | `execSyncOrDetach` 也呼叫 `startBackgroundExecJob(..., isBackground=false)`，而三個分支都無條件 `registerJob`；`execJobTool("list")` 不做任何過濾。同步短指令還會佔用 `maxFinishedJobs` 的保留名額，把真正的背景工作擠掉。 |
| A3b | `job wait` 重印已讀過的輸出 | ✅ | `stdoutOffset`/`stderrOffset` 預設為 0（`jobs.go` `execJobTool`）。CLI 每次是新行程、無法保存 offset；自動 detach 的同步 exec 也已經印過部分輸出，之後 `job wait` 又從 0 開始。 |
| A3c | 沒有 `job follow` 串流模式 | ✅ | 只有 `read`/`wait`/`list`/`kill`。 |
| B1 | `tools/list` 很大 | ✅ | 實測（11 個工具，`sshfwd` 關閉）：**9,367 字元**（≈2,300 tokens），其中描述文字 **5,252 字元（56%）**。`target`/`sessionId`/`fsId` 的說明在 8 個工具裡重複出現，且與 instructions 重疊。 |
| B2 | `instructions` 很長 | ✅ | 實測 **3,141 字元**（≈800 tokens）。另有小 bug：條列的工具名稱寫死了 `ssh_forward`，模組關閉時該工具並不存在。 |
| B3 | `discover` 印出 `id=` 與 `auth=` | ✅ | `formatDiscoverResult` 每個 profile 都印 `id=%s`、`auth=%s`；session 行也固定印 `machine/size/cursor/idle`。 |
| B4 | `ls` 輸出鬆散 | ✅ | `formatFSOpResult` 用 `"%s  %10d  %s"`（權限字串 + 10 欄寬靠右的大小），目錄也印大小。 |
| B5 | `job list` 預設全列 | ✅ | 同 A3a。 |

### 對回報數字的修正

- B1 的「壓掉 40–50%」偏樂觀：描述只佔 56%，其餘是 JSON 結構（`type`、`properties`、`enum`…）。**只精簡描述**實際約可省 **25–30%**；要到 40% 需要再把冷門參數從 schema 隱藏（見 §三-1）。
- 「每輪對話都固定占 3,500 tokens」在多數客戶端會被 prompt cache 吸收，金額成本沒那麼高；但它確實佔用 context window，且部分客戶端不做快取，所以仍值得做。

---

## 二、CLI 問題修正規格

### A1. local 相對路徑以呼叫端目錄為準

**原則**：CLI 一律送絕對路徑給伺服器；伺服器不再猜測相對路徑。

CLI（`cli.go`）：

1. 新增 helper `absLocalPath(target, p string) string`：當 `target == "local"` 或以 `local:` 開頭，且 `p` 非絕對路徑時，回傳 `filepath.Abs(p)`。
2. `ls`/`read`/`write`/`rm` 在呼叫 `fs_op` 前套用。`ls local`（未給路徑）= 目前目錄。
   - 例外：Windows 上 `ls local /` 或 `ls local \` 仍表示「列出磁碟根」（`listRootEntries`），不轉換。
3. `exec local` 未帶 `--cwd` 時，自動帶入 `os.Getwd()`；`--cwd` 給相對路徑時也先轉成絕對路徑。
4. `--cwd` 對非 local target 目前被伺服器忽略：改為 CLI 直接報錯（exit 2），避免使用者以為生效了。

伺服器（MCP 直接呼叫，沒有「呼叫端目錄」可用）：

5. `fs_op`/`fs_transfer` 的 local 路徑若為相對路徑 → 回傳錯誤 `local path must be absolute: "<p>"`。目前這種呼叫本來就會拿到錯的目錄，改成明確錯誤比靜默錯誤好。
6. `exec local` 的 `cwd` 為空時，預設改為使用者家目錄（`os.UserHomeDir()`），不再取決於 GUI 是怎麼被啟動的。工具描述註明「預設：home」。

測試：

- `cli_test.go`：以 fake HTTP server 攔截 request，斷言 `ls local .`、`read local a.txt`、`exec local "x"` 送出的 `path`/`cwd` 為 `t.TempDir()` 下的絕對路徑（測試內先 `t.Chdir`）。
- `mcp_test.go`：`fs_op` local + 相對路徑 → 回傳錯誤。

### A2. 指令後面的旗標不再靜默吞掉

保持「target 之後的 token 原樣傳給遠端」的設計（`exec vmware grep -b foo` 的 `-b` 必須是 grep 的），但加上**誤用偵測**：

規則（`exec` 與 `send` 共用 `detectTrailingCLIFlags`）：

1. 若 target 後面出現 `--`，`--` 之後一律視為指令內容，不做任何檢查（明確的逃生門）。
2. 否則，若**第一個指令 token 含空白**（代表使用者用引號包了整段指令）且後面還有 token，而其中任何一個**完全等於**本子命令定義的長旗標（`--timeout`、`--cwd`、`--max-bytes`、`--background`、`--raw-ansi`、`--kill-on-timeout`、`--stdin`、`--file`、`--json`；`send` 為 `--enter`、`--hex`、`--wait`、`--idle`、`--timeout`）或 `--flag=value` 形式 → **exit 2**，訊息：

   ```
   error: "--timeout" after the command is passed to the remote shell, not to ternterm.
   Put ternterm flags before the target:  ternterm exec --timeout 5000 local "Write-Output hi"
   Or use -- to send it literally:        ternterm exec local -- "Write-Output hi" --timeout 5000
   ```

3. 指令以多個未加引號的 token 給出（`exec vmware ls -la --color`）時不檢查，維持現行行為——這種寫法下後面的旗標本來就屬於遠端指令。

說明文件與 `printCLIUsage` 加一句：「ternterm 旗標必須寫在 target 之前」。

測試：回報中的實例 `exec local "Write-Output hi" --timeout 5000` → exit 2 且未呼叫伺服器；`exec local -- "Write-Output hi" --timeout 5000` → 正常送出；`exec vmware grep -b foo` → 正常送出。

### A3. job 清單、續讀與串流

#### A3a / B5. 同步 exec 不進 `job list`

`execJob` 新增欄位 `kind string`：`"background"`（`-b`）、`"sync"`、`"detached"`（同步逾時後轉背景）。

- 同步 exec 執行期間仍 `registerJob`（模組 `Stop` 時 `stopAllJobs` 才能殺掉它），但**同步完成並回傳結果後立刻從 `m.jobs` 刪除**，不佔 `maxFinishedJobs` 名額。
- 逾時自動 detach 時把 `kind` 改成 `"detached"`，之後與背景工作相同。
- `exec_job list` 預設只列 `kind != "sync"` 的工作（即背景、detached；執行中與已結束都列，已結束的仍受 `maxFinishedJobs` 限制）。新增參數 `all: boolean` 列出全部（含執行中的同步指令）。
- CLI：`job list [--all]`。

#### A3b. 續讀：只看新輸出

伺服器在每個 job 上記錄「已交付位置」`deliveredStdout`/`deliveredStderr`，每次 `read`/`wait` 回傳後更新為 `nextStdoutOffset`/`nextStderrOffset`；自動 detach 回傳部分輸出時也更新。

- MCP `exec_job` 新增參數 `fromLast: boolean`（預設 `false`，維持向後相容）。為 `true` 時忽略 `stdoutOffset`/`stderrOffset`，改從已交付位置開始。
- CLI `job read`/`job wait` **預設帶 `fromLast: true`**（CLI 每次是新行程，沒辦法自己記 offset）。需要從頭看時用 `--from-start`；明確給 `--stdout-offset`/`--stderr-offset` 時以明確值為準。
- 已交付位置是「每個 job 一份」，多個讀者同時讀會互相推進；在 `docs/mcp-guide*.md` 註明。需要精準控制的 Agent 繼續用明確 offset。

#### A3c. `job follow`

新增 CLI 子命令 `job follow <jobId> [--raw-ansi]`：

- 迴圈呼叫 `exec_job read`（`fromLast: true`、`timeoutMs: 2000`），把新 stdout/stderr 直接寫到本機 stdout/stderr，直到 `done`。
- 結束時的 exit code 與 `job wait` 相同（完成 = 遠端 exit code、`timed_out` = 124、`killed` = 137）。
- Ctrl+C 只停止跟看，不 kill job（stderr 印出 `still running as <jobId>`）。
- 延伸：`exec --follow <target> <cmd>` = 背景啟動 + `job follow`，讓長指令能邊跑邊看，取代「等到逾時才 detach」。（**尚未實作**，延後到第二階段；目前可用 `exec -b` + `job follow` 達到相同效果。）
- Ctrl+C 停止跟看時 exit **130**（已列入 exit code 表）。

測試：`jobs_test.go` 斷言同步 exec 完成後不在 `list`、detached 的有在；`fromLast` 連續兩次 read 不重複；CLI `job follow` 以 fake server 回傳兩段輸出 + done，斷言輸出串接且 exit code 正確。

---

## 三、Token 瘦身規格

**驗收方式**：新增 `TestToolDefinitionsBudget`／`TestInstructionsBudget`，把 `tools/list` JSON 長度與 instructions 長度設為上限，防止日後回胖。數字為目標值，實作時以實測調整。

| 項目 | 現況 | 目標 |
|---|---:|---:|
| `tools/list`（11 工具） | 9,367 字元 | ≤ 6,000 字元（-35% 以上） |
| `instructions`（含 CLI 路徑） | 3,141 字元 | ≤ 1,600 字元（-50%） |
| 合計 | ≈3,100 tokens | ≈1,900 tokens |

### 1. 精簡 `tools/list`

1. **共用一句短描述**：在 `toolDefinitions` 開頭定義
   `descTarget = "local | adb:<serial> | sessionId | SSH profile name/ID"`，
   `target`/`fsId`/`sessionId` 全部引用它。「auto-connects if not open」只在 instructions 講一次。
2. **工具描述只寫「做什麼」**，行為細節（auto-detach、head+tail、ANSI 剝除）移到 instructions 或刪除。例：
   - `exec`：`"Run a non-interactive command; returns stdout/stderr/exitCode. Auto-detaches to a job on timeout."`
   - `exec_job`：`"List/read/wait/kill exec jobs; byte-offset incremental reads."`
3. **參數描述只寫預設值與限制**：`"default 30000, max 300000"`，不再重複解釋用途已由名稱表達的參數（`command`、`path`、`content`…可用極短描述或省略 `description`）。
4. **冷門參數從 schema 隱藏但伺服器仍接受**：`normalizeNewlines`、`rawAnsi`、`maxBytes`（`exec`/`exec_job`/`read_output`）、`killOnTimeout`。在 `docs/mcp-guide*.md` 保留完整參數表。這一步是從 -25% 走到 -35% 以上的關鍵。
5. 不改工具名稱、參數名稱與語意，完全向後相容。

### 2. 精簡 `instructions`

改寫為條列規則，刪除與工具描述重複的內容。骨架（英文，實作時微調）：

```
# Ternterm MCP
Sessions/commands show live in the user's Ternterm GUI.
- Targets: local | adb:<serial> | sessionId | saved SSH profile name/ID (auto-connects, reuses open session). Never ask for passwords.
- Start with discover.
- exec: scripts and exit codes. Sync timeout -> job; use exec_job read/wait (offsets) or background:true.
- PTY/Serial: send_input (enter, waitPattern/idleMs) then read_output(sinceCursor). Anchor patterns: ^MARKER$.
- Files: fs_op for small text; fs_transfer for binaries/folders. Local paths must be absolute.
- "User declined ... instructions: X" -> stop, do X. Paused/denied -> stop, tell the user.
```

- 偵測到 `ternterm-cli` 時，在最前面加兩行即可：「Prefer `<path>` for multi-step work: `exec`, `-f`/`--stdin`, `upload`/`download`, `job follow`, `ls/read/write/rm`. Flags go before the target.」——不需要再把每個 MCP 工具教一遍。
- 進階工具（`ssh_forward`、`script`、`sysmon_sample`）不在 instructions 列名；模組開啟時工具本身就會出現在 `tools/list`。順便修正模組關閉時仍提到 `ssh_forward` 的問題。

### 3. `discover` 去掉非必要欄位

Profile 行：

- 只印 `name  user@host[:port]`；port 為 22 時省略。
- `id=` 只在**名稱為空**或**名稱與其他 profile 不分大小寫重複**時印（與 `target.go` 的歧義判斷一致，這時只能用 ID 指定）。
- 移除 `auth=`（Agent 用不到；`--json` 仍完整）。保留 `group=`。

Session 行：

- 固定印 `id  kind  state  title`；`machine` 只在與 title 不同時印。
- `size`/`cursor`/`idle` 移除（cursor 由 `send_input` 回傳，Agent 不需要從 discover 取）；`altScreen`、`promptHint`、`line` 維持「有值才印」。
- Devices 行：`id  kind  name`，`state` 只在不是 `device`/`online` 等正常狀態時印。

`--json`（CLI）與 MCP 的結構化 `data` 欄位不變。預期 `discover` 文字輸出 -35～45%。

### 4. `ls` 緊湊格式

- 目錄：`name/`（不印大小）。
- 檔案：`name size`（單一空白，不補齊）。
- 符號連結（若 Entry 有此資訊）：`name@`。
- 排序：目錄在前，再依名稱。
- 權限字串只在 `ls -l` 時印（`-l` 為 CLI 旗標；MCP `fs_op list` 新增選用參數 `long: boolean`）。

範例：

```
docs/
RELEASE_NOTES.md 1471
ternterm.exe 24117248
```

`-rw-rw-rw-        1471  RELEASE_NOTES.md`（40 字元）→ `RELEASE_NOTES.md 1471`（21 字元），約 -45%。

### 5. `job list`

同 §二-A3a：預設不列同步 exec；`--all` 列全部。文字格式順便縮短：

```
job10 running 12.3s vmware  ./build.sh
job7  done exit=0 2.1s local  Get-ChildItem
```

（移除 `out=…B err=…B`，需要時看 `--json`。）

---

## 四、第二輪實測發現

以下問題以 `C:\ternterm\ternterm-cli.exe` 在 Git Bash 下實測重現（只執行 local 唯讀指令），或直接由程式碼確認。

| # | 問題 | 實測 / 證據 | 嚴重度 |
|---|---|---|:---:|
| C1 | Windows local 的原生程式 exit code 遺失 | `exec local 'cmd /c exit 5'` → exit **1**（應為 5） | 高 |
| C2 | PowerShell 錯誤訊息洩漏內部包裝字串且很冗長 | `exec local 'Write-Error boom'` 的 stderr 開頭是 `[Console]::InputEncoding = ... ; Write-Error boom : boom`，後面再接 `CategoryInfo`/`FullyQualifiedErrorId` 共 5 行 | 中 |
| C3 | `--json exec` 永遠 exit 0 | `--json exec local 'cmd /c exit 3'` → exit 0 | 中 |
| C4 | `job wait` 逾時但 job 未結束時 exit 0 | `job wait --timeout 500 <job>` 印出 still running 後 exit 0，腳本無法分辨「成功結束」與「還在跑」 | 中 |
| C5 | local 腳本超過約 32 KB 直接失敗 | 58 KB 的 `-f big.ps1` → `fork/exec ...powershell.exe: The filename or extension is too long`（腳本是放在 `-Command` 參數裡，受 Windows 命令列 32,767 字元限制） | 高 |
| C6 | 多個指令 token 以空白 join，引號遺失 | `exec local Write-Output "C:/Program Files/..."` 被拆成兩行輸出；同理 `exec vmware ls "my dir"` 遠端收到的是 `ls my dir` | 中 |
| C7 | Git Bash 的路徑改寫只防了檔案指令，沒防 `exec`/`send` | `exec local Write-Output /etc/hosts` → 輸出 `C:/Program Files/Git/etc/hosts`；`/tmp/a:/tmp/b` → `C:\Users\...\Temp\a;C:\Users\...\Temp\b`。`checkMSYSPathMangling` 只在 `ls/read/write/rm/upload/download` 呼叫 | 高（對遠端很危險，例如 `rm -rf /tmp/x`） |
| C8 | Windows 寫的 CRLF 腳本送到 SSH/ADB 會壞 | 程式碼確認：`-f`/`--stdin` 內容原樣送出，無換行正規化 → 遠端 `$'\r': command not found` | 中 |
| C9 | 增量讀取會把 UTF-8 字元與 ANSI 序列切半 | 程式碼確認：`jobBuffer.readFrom` 以位元組數截斷、`stripANSIIfNeeded` 逐段處理。中文輸出在 `job read`（之後的 `job follow`）段落邊界會變成 `�`，被切開的 ESC 序列也剝不掉 | 中（A3c 實作後更明顯） |
| C10 | 同步 `--timeout` 超過 300000 被靜默截斷 | 程式碼確認：`clampExecLimits` 直接改成 300000，沒有任何提示 | 低 |

### C1 / C2 / C5. Windows local exec 改用暫存腳本檔

> 第三輪審查後已改為「使用者腳本獨立成檔 + `-Command` 前導程式」，見 §七 D5。下面是第一版設計，保留作為紀錄。

現行：`powershell -NoProfile -NonInteractive -Command "<編碼設定>; <使用者指令>"`。

改為：

1. 把指令寫進暫存檔 `%TEMP%\ternterm-exec-<random>.ps1`（UTF-8 **含 BOM**，PowerShell 5.1 才會用 UTF-8 解析），執行完刪除。
2. 用 `powershell -NoProfile -NonInteractive -ExecutionPolicy Bypass -File <tmp>` 執行（`Bypass` 只影響這個行程，不改系統設定）。→ 解決 C5，也不再受命令列長度限制。
3. 腳本內容由固定的前言與結尾包住使用者指令：

   ```powershell
   [Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
   $OutputEncoding = [Console]::OutputEncoding
   $global:LASTEXITCODE = 0
   try {
       & { <使用者指令> }
   } catch {
       [Console]::Error.WriteLine($_.Exception.Message)
       exit 1
   }
   if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
   ```

   - 最後一個原生程式的 exit code 會原樣回傳 → 解決 C1。
   - 終止性錯誤只印一行訊息，不再印包裝字串與 `CategoryInfo` → 解決 C2，同時省 token。
   - 非終止錯誤（`Write-Error`）維持 PowerShell 原本的語意（exit 0），在 docs 註明；需要嚴格模式時可在指令前自行加 `$ErrorActionPreference='Stop'`。
4. 若系統有 `pwsh`（PowerShell 7）可列為後續選項，但預設仍用 5.1，維持目前的行為描述。

測試：`cmd /c exit 5` → 5；`throw "x"` → stderr 只有 `x`、exit 1；60 KB 腳本可執行；中文輸出正確。（Windows 限定測試以 `runtime.GOOS` 跳過其他平台。）

### C3 / C4. CLI exit code 一致化

- `--json` 模式也要回傳與文字模式相同的 exit code（遠端 exit code、124、137）；JSON 照常印到 stdout。
- `job wait` 逾時但 job 仍在跑 → **exit 124**，與同步 exec 自動 detach 時相同（都代表「還在跑，請用 jobId 繼續」）。
- 在 `printCLIUsage` 與 docs 列出 exit code 表：`0..255` 遠端結果、`1` CLI／連線錯誤、`2` 用法錯誤、`124` 還在跑或逾時、`137` 被 kill。

### C6 / C7. 多 token 指令的引號與 Git Bash 路徑

- C6：指令以多個 token 給出時，**含空白或引號的 token 自動加上引號**再 join（POSIX target 用單引號、`local` on Windows 用 PowerShell 單引號規則）。不含空白的 token（例如 `|`、`>`）維持原樣，所以 `exec vmware ls \| grep x` 仍是管線。
- C7：把 MSYS 檢查延伸到 `exec`/`send`：當 `MSYSTEM` 環境變數存在，且任一指令 token 符合 `checkMSYSPathMangling` 的特徵（`/Program Files/Git/`、`\AppData\Local\Temp\` 等）時，exit 2 並提示 `MSYS_NO_PATHCONV=1` 或把整段指令用單引號包起來。對非 local target 一律報錯；`local` 只印警告（Windows 路徑可能是使用者本意）。
- docs 建議寫法：**整段指令用單引號包成一個參數**（實測不會被改寫）或改用 `-f`/`--stdin`。

### C8. 腳本換行正規化

- `-f`/`--stdin`/`-` 的內容送往非 local target 時，CLI 先把 `\r\n` 轉成 `\n`。提供 `--keep-crlf` 關閉。
- MCP `exec` 不改（Agent 送的內容由 Agent 負責），在工具描述的 docs 註明。

### C9. 增量讀取對齊字元與序列邊界

- `jobBuffer.readFrom`：若截斷點落在多位元組 UTF-8 字元中間，`nextOffset` 往回退到字元起點（下次再讀完整字元）。job 已結束時才允許回傳殘缺尾巴。
- 剝除 ANSI 前，若結尾是未完成的 ESC 序列（`\x1b` 之後尚未出現結束字元），同樣保留到下一段。
- 測試：寫入「中」(3 bytes) 後以 `maxBytes=4` 讀，第一段只回傳完整字元；把 `\x1b[31m` 分兩次寫入，兩次 read 的結果都不含 ESC 殘渣。

### C10. 逾時上限提示

- 同步 exec 的 `timeoutMs` 被截斷時，結果加上 `timeoutClampedMs: 300000`；CLI 印一行 `ternterm: --timeout capped at 300000ms; use -b or --follow for longer commands`。

---

## 五、相容性

| 變更 | MCP 呼叫端影響 | CLI 影響 |
|---|---|---|
| A1 local 相對路徑報錯 / exec 預設 home | 原本傳相對路徑會拿到錯目錄，改為明確錯誤 | 改為以呼叫端目錄為準（修正） |
| A2 尾端旗標偵測 | 無 | 誤用時 exit 2（原本靜默錯誤） |
| A3 job | `list` 預設少了同步工作；`fromLast` 為新選用參數 | `job read/wait` 預設只看新輸出，`--from-start` 可還原 |
| B1–B5 | 文字輸出變短；結構化 `data` 不變；參數全部仍接受 | 文字輸出變短；`--json` 不變 |
| C1/C2/C5 Windows local 暫存腳本 | exit code 變正確、錯誤訊息變短 | 同左；長腳本可用 |
| C3/C4 exit code | 無 | `--json` 與 `job wait` 的 exit code 改變（修正） |
| C6/C7/C8 引號、MSYS、CRLF | 無 | 含空白的 token 會被加引號；疑似被改寫的路徑報錯 |
| C9 邊界對齊 | `nextStdoutOffset` 可能比原本少幾個位元組 | 無感 |

---

## 六、實作順序（每項一個 commit，附回歸測試）

1. A2 尾端旗標偵測（最小、風險最低）
2. C3/C4 exit code 一致化
3. C1/C2/C5 Windows local 暫存腳本（高嚴重度）
4. C6/C7/C8 引號、MSYS 檢查、CRLF
5. A1 local 路徑
6. A3a/B5 job 分類與 `list` 過濾
7. C9 邊界對齊（`job follow` 的前置條件）
8. A3b `fromLast` + CLI 預設續讀
9. A3c `job follow`（`exec --follow` 可延後）；C10 逾時提示
10. B3/B4/B5 文字格式（`format_test.go` 更新期望值）
11. B1/B2 schema 與 instructions 瘦身 + budget 測試；同步更新 `docs/mcp-guide*.md`、`docs/mcp-agent-instructions*.md` 與 README 中的 CLI 說明

---

## 七、第三輪：實作審查發現與修正

實作完成後，審查 11 個 commit 的 diff，並用新編譯的 CLI 對新版 Ternterm 實測（Git Bash，只跑 local 唯讀指令）。以下問題都已修正，每項附回歸測試（`internal/mcp/rfc_followup_test.go`），測試在修正前失敗、修正後通過。

| # | 問題 | 證據 | 修正 |
|---|---|---|---|
| D1 | `job follow` / `job wait` 在 job 結束後只印前 64KB | 20,000 行的 job，follow 只印 3,507 行就結束 | CLI 在 job 結束後依 `nextStdoutOffset < stdoutTotalBytes` 繼續讀到底；follow 第一次讀之後改用明確 offset，避免與其他讀者互相干擾；`job wait` 在還沒結束但已有更多輸出時提示 `run 'job read'` |
| D2 | 緩衝區尾端是被保留的半個字元／控制碼時，`job read --wait` 立刻返回，`job follow` 空轉 | 程式碼：等待條件比較原始位元組總數，而 `readFrom` 會把殘缺尾巴留到下一次 | 新增 `execJob.waitDeliverable`：以 `readFrom` 實際能交付的內容判斷，沒有就繼續等 |
| D3 | 尾端旗標的建議指令本身跑不起來 | 建議寫 `ternterm exec --timeout local ...`，少了 `5000`，照打會 `invalid value "local"` | 建議指令連同旗標的值一起移到 target 前（布林旗標不吃值），其餘 token 保留；已知旗標改由子命令的 `FlagSet` 取得，不再另外維護一份清單 |
| D4 | Git Bash 路徑偵測漏掉單獨的 `/tmp` 與非預設路徑的 Git | `/tmp` 會被改寫成結尾沒有斜線的 `C:\Users\...\Temp`；Git 裝在其他位置時樣式比對不到 | 另外比對實際的 Git 根目錄（由 `EXEPATH` 推得）與 `os.TempDir()`，且只算完整路徑段；`checkMSYSPathMangling` 共用同一份樣式清單 |
| D5 | Windows local 的語法錯誤顯示暫存檔路徑、行號多 6，且 `using namespace` 會失敗 | `exec local 'if ('` 回報第 7 行；`using namespace ...` 報「必須出現在所有陳述式之前」 | 使用者指令原封不動寫成私有暫存資料夾中的 `script.ps1`，外層用短的 `-Command` 前導程式呼叫（`& $s`），行號與使用者一致、`using`／`param` 可用、`exit N` 正確回傳 |
| D6 | 暫存 `.ps1` 檔殘留在 `%TEMP%` | `TestJobListFiltersSyncExec` 留下還在跑的 detached job，每跑一次 `go test` 就殘留一個；GUI 在 job 執行中關閉也會殘留 | 執行完先刪除暫存資料夾再標記 job 完成；`Stop` 最多等 3 秒讓被 kill 的 job 收尾；`Start` 時清除超過 1 小時的 `ternterm-exec-*` |
| D7 | 沒有換行的提示／進度條在 `job follow` 看不到 | 程式碼：local 與 SSH 的輸出只有整行才送出 | `utf8LineWriter` 在輸出暫停 200ms 後送出未完成的行，但只在內容是合法 UTF-8 時；Big5 或半個字元仍等換行，確保整行解碼 |
| D8 | MCP 工具描述拿掉了 local 使用哪個 shell | Agent 只看得到工具描述與 instructions，兩邊都沒寫 | 依**伺服器執行時**的 `runtime.GOOS` 產生：Windows 為 `local = Windows PowerShell 5.1.`，其他平台為 `local = sh -c.`。MCP 伺服器一定跑在 local 所指的那台機器上，所以跨平台編譯也正確 |

### Windows local 的結束碼規則（文件化）

實測 `cmd /c exit 3; Write-Output after` 回傳 3：結束碼是 `$LASTEXITCODE`，也就是**最後一個原生程式**的結束碼（或 `exit N` 的值），不是最後一個陳述式的結果。前面有原生程式失敗時，即使後面的 cmdlet 成功，整體仍視為失敗；要覆蓋請在最後加 `exit 0`。這個行為比「失敗被吞掉」安全，因此保留並寫進 `docs/mcp-guide*.md` 與 `buildLocalCommand` 的註解。非終止錯誤（`Write-Error`）維持 PowerShell 語意（exit 0），其錯誤訊息仍會帶一行位置資訊，現在只顯示 `& $s`，不再顯示長暫存路徑。

### 文件與整理

- 長版 `docs/mcp-agent-instructions.md` 補上 `job follow`、`--from-start`、`--all`、`ls -l`、`--keep-crlf`、旗標位置、local 相對路徑與 exit code 表。
- exit code 表（`printCLIUsage`、`docs/mcp-guide*.md`）加入 `130`：`job follow` 被 Ctrl+C 中斷，job 仍在跑。
- 刪除誤產生的 `cmd/ternterm-cli/ternterm.exe`，`.gitignore` 排除 `cmd/` 下的 `*.exe`；`Makefile` 的 `build-cli` 改回 `-ldflags="$(LDFLAGS)" -o $(CLI_BIN)`（未 commit 的版本會出現 `flag provided but not defined: -s`）。

### Token 實測（修正後）

| 項目 | 原始 | 目標 | 實測 |
|---|---:|---:|---:|
| `tools/list`（11 工具，`sshfwd` 關閉） | 9,367 | ≤ 6,000 | 5,418 |
| `tools/list`（全部模組開啟，budget 測試條件） | — | ≤ 6,000 | 5,965 |
| `instructions`（含 CLI 路徑） | 3,141 | ≤ 1,600 | 937 |

全部模組開啟時離上限只剩約 35 字元，之後新增工具描述需要一併精簡。
