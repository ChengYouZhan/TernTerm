# ternterm-cli 與 MCP Server：改版前後差異對照

> 比較範圍：`b56eed9`（改版前）→ `e337577`（改版後），共 20 個 commit，20 個檔案，+2,689／−284 行（其中測試 +1,011 行）。
> 規格與每項問題的根因見 [RFC](cli-token-rfc.zh-TW.md)。本文只整理「使用者看得到的差異」。

---

## 一、總覽

| 面向 | 改版前 | 改版後 |
|---|---|---|
| 每次對話的固定 token 開銷 | ≈ 3,100 tokens | ≈ 1,600 tokens（**−49%**） |
| 常用工具輸出長度 | — | `discover` −49%、`ls` −63～64%、`job list` −26% |
| Windows local `exec` 的 exit code | 原生程式一律變成 1 | 回傳實際的 exit code |
| Windows local 腳本長度 | 超過約 32 KB 直接失敗 | 無上限 |
| 舊版 Android（< 7）的 `exec` | 完全不能用 | 可以用（stderr 併入 stdout） |
| 長時間指令的即時輸出 | 只能反覆 `job read` 並自己記 offset | `job follow` 串流，`job read/wait` 自動續讀 |
| 誤用旗標（寫在指令後面） | 靜默送到遠端，exit 0 | exit 2 並給出可直接執行的正確寫法 |
| `local` 相對路徑 | 以 GUI 程式的目錄為準 | 以呼叫端目前目錄為準 |

---

## 二、Token 用量（同一份實際資料，分別用改版前後的程式格式化）

資料來源：本機的 `discover`、本專案資料夾、ADB 裝置（SDK 15）的 `/system/bin`、目前的 job 清單。token 以約 4 字元 ≈ 1 token 粗估。

### 每次對話都會載入的固定開銷

| 項目 | 改版前（字元） | 改版後（字元） | 減少 |
|---|---:|---:|---:|
| `tools/list`（11 個工具） | 9,367 | 5,418 | −42% |
| `instructions`（含 CLI 路徑） | 3,141 | 937 | −70% |
| **合計** | **12,508**（≈ 3,100 tokens） | **6,355**（≈ 1,600 tokens） | **−49%** |

### 每次呼叫工具的輸出

| 輸出 | 改版前（字元） | 改版後（字元） | 減少 |
|---|---:|---:|---:|
| `discover` | 843 | 428 | −49% |
| `ls`（本專案資料夾） | 757 | 271 | −64% |
| `ls`（裝置 `/system/bin`） | 9,914 | 3,638 | −63% |
| `job list` | 403 | 299 | −26%（實際更多，見下） |

- 改版前的 `job list` 預設還會列出每一個已結束的同步 `exec`；表中資料取自改版後，那些項目已不存在，所以 −26% 是保守值。
- 固定開銷在支援 prompt cache 的客戶端多半會被快取吸收，金額節省較少；但佔用的 context window 確實減少了。
- 防止回胖：`TestToolDefinitionsAndInstructionsBudget` 把 `tools/list` 限制在 6,000 字元、instructions 限制在 1,600 字元以內。全部模組開啟時目前是 5,965 字元，接近上限。

---

## 三、輸出格式前後對照

範例中的主機名稱與 ID 為示意。

### `discover`

```text
改版前
Sessions:
  local-3  kind=local  state=connected  title=PowerShell  machine=PowerShell  size=120x30  cursor=48213  idle=5321ms
Profiles:
  vmware  dev@192.168.1.20:22  id=ssh-1796712447752047700  auth=password
Devices:
  5001216AW00018  kind=adb  name=5001216AW00018  state=device

改版後
Sessions:
  local-3 local connected PowerShell
Profiles:
  vmware  dev@192.168.1.20
Devices:
  5001216AW00018 adb
```

- Profile 只在名稱為空或名稱重複（不分大小寫）時才印 `id=`，因為這時只能用 ID 指定；`auth=` 移除。port 為 22 時省略。
- Session 移除 `size`、`cursor`、`idle`；`machine` 只在與 title 不同時印；`altScreen`、`promptHint`、`line` 仍是有值才印。
- 裝置名稱與 ID 相同時不重複印；狀態只在不是 `device`／`online` 時印。
- `--json` 與 MCP 的結構化資料完全不變。

### `ls`

```text
改版前
Lrwxr-xr-x           6  acpi
-rwxr-xr-x       90648  alsactl
drwxr-xr-x        4096  etc

改版後
etc/
acpi@
alsactl 90648
```

目錄在前且以 `/` 結尾、符號連結以 `@` 結尾、檔案只印大小。需要權限欄位時用 `ls -l`（MCP：`fs_op` 的 `long: true`）。

### `job list`

```text
改版前
job14  done       local  3305ms  exit=0  out=22B err=0B  Write-Host ...
job6   done       local  412ms   exit=0  out=3B  err=0B  Write-Output hi     ← 同步 exec 也被列出

改版後
job14 done exit=0 3.3s local  Write-Host ...
```

預設只列背景與逾時轉背景的工作；`job list --all` 列出全部（含執行中的同步指令）。

### Windows local 的錯誤訊息

```text
改版前：exec local 'throw "x"'
x
位於 線路:1 字元:115
+ ...  $OutputEncoding = [System.Text.UTF8Encoding]::new($false); throw "x"
+                                                                 ~~~~~~~~~
    + CategoryInfo          : OperationStopped: (x:String) [], RuntimeException
    + FullyQualifiedErrorId : x

改版後
x
```

語法錯誤現在指向你自己的行號（例如 `script.ps1:2`），改版前會多算 6 行，而且會帶出內部包裝程式碼。

### 誤把旗標寫在指令後面

```text
改版前：ternterm-cli exec local "Write-Output hi" --timeout 5000
hi
--timeout
5000                                   ← exit 0，--timeout 根本沒生效

改版後
error: "--timeout" after the command is passed to the remote shell, not to ternterm.
Put ternterm flags before the target:  ternterm exec --timeout 5000 local "Write-Output hi"
Or use -- to send it literally:        ternterm exec local -- "Write-Output hi" --timeout 5000
                                       ← exit 2，且沒有送出任何指令
```

---

## 四、行為差異

### CLI（`ternterm-cli`）

| 項目 | 改版前 | 改版後 |
|---|---|---|
| `ls/read/write/rm local <相對路徑>` | 以 `ternterm.exe` 所在目錄解析 | 以呼叫端目前目錄解析 |
| `exec local` 未帶 `--cwd` | 在 GUI 程式的目錄執行 | 在呼叫端目前目錄執行 |
| `--cwd` 用在非 local 目標 | 靜默忽略 | exit 2 |
| 旗標寫在引號指令後面 | 靜默送到遠端 | exit 2，提示正確寫法（`--` 可強制原樣送出） |
| 指令拆成多個參數 | 用空白接起來，引號遺失（`ls "my dir"` → `ls my dir`） | 含空白或引號的參數自動加引號；`\|`、`>` 等仍是運算子 |
| Git Bash 改寫路徑 | 只防 `ls/read/write/rm/upload/download` | `exec`、`send` 也防；可抓到單獨的 `/tmp` 與非預設路徑的 Git。遠端目標報錯，local 只警告 |
| `-f`／`--stdin` 的 CRLF 腳本 | 原樣送出，遠端出現 `$'\r': command not found` | 非 local 目標自動轉成 LF（`--keep-crlf` 可關閉） |
| `--json exec` 的 exit code | 一律 0 | 與文字模式相同 |
| `job wait` 逾時但 job 仍在跑 | exit 0 | exit 124 |
| `job read`／`job wait` | 預設從 byte 0 開始，會重印已讀過的輸出 | 預設從上次讀到的位置續讀（`--from-start` 從頭） |
| `job follow` | 不存在 | 串流輸出直到結束，回傳 job 的 exit code；Ctrl+C 只停止跟看（exit 130） |
| 已結束 job 的輸出超過 64 KB | — | `follow`／`wait` 會讀到最後一個 byte |
| `--timeout` 超過 300000 | 靜默改成 300000 | 照樣截斷，但印出提示 |
| exit code 規則 | 未說明 | `0..255` 遠端、`1` CLI／連線錯誤、`2` 用法錯誤、`124` 逾時或仍在跑、`130` follow 中斷、`137` 被 kill |

### MCP Server

| 項目 | 改版前 | 改版後 |
|---|---|---|
| `fs_op`／`fs_transfer` 的 local 相對路徑 | 以 GUI 程式的目錄解析（通常是錯的） | 回傳錯誤 `local path must be absolute` |
| `exec local` 未給 `cwd` | GUI 程式的目錄 | 使用者家目錄 |
| `exec_job list` | 列出所有 job，含已結束的同步 `exec` | 預設只列背景與逾時轉背景的 job；`all: true` 列全部 |
| `exec_job read/wait` | 只能用明確 offset | 新增 `fromLast: true`，從上次交付的位置續讀 |
| 分段讀取的邊界 | 可能把中文字或控制碼切成兩半（出現 `�`） | 切點對齊完整字元與控制碼 |
| `exec_job read` 帶 `timeoutMs` | 尾端是半個字元或控制碼時立刻返回，follow 會空轉 | 等到有完整內容或逾時 |
| 沒有換行的提示／進度條 | 指令結束前都看不到 | 輸出暫停 200ms 後送出（Big5 或半個字元仍等換行） |
| `fs_op list` | — | 新增 `long: true` 顯示權限 |
| `exec` 工具描述 | 寫死說明 Windows／其他平台 | 依伺服器執行時的作業系統說明 local 用哪個 shell |
| 冷門參數（`maxBytes`、`rawAnsi`、`killOnTimeout`、`normalizeNewlines`） | 列在 `tools/list` | 不列出以節省 token，伺服器仍接受（見 `docs/mcp-guide.md`） |

### Windows local `exec`（MCP 與 CLI 共用）

| 項目 | 改版前 | 改版後 |
|---|---|---|
| 執行方式 | `powershell -Command "<編碼設定>; <你的指令>"` | 你的指令原封不動存成暫存的 `script.ps1`，再由短的前導程式執行 |
| `cmd /c exit 5` | exit 1 | exit 5 |
| 腳本長度 | 約 32 KB 上限（`The filename or extension is too long`） | 無上限 |
| `using namespace`／`param` | 失敗 | 可用 |
| 語法錯誤的行號 | 多算 6 行 | 與你的腳本一致 |
| 終止性錯誤 | 6 行左右，含包裝程式碼 | 只有一行錯誤訊息，exit 1 |
| 暫存檔 | 不使用暫存檔（第一版改動後曾發生殘留） | 執行完即刪除；關閉時等待收尾；啟動時清除超過 1 小時的殘留 |

**結束碼規則**：結束碼是 `$LASTEXITCODE`，也就是**最後一個原生程式**的結束碼（或 `exit N` 的值）。前面有原生程式失敗時，即使後面的 cmdlet 成功，整體仍視為失敗；要覆蓋請在最後加 `exit 0`。非終止錯誤（`Write-Error`）維持 PowerShell 語意（exit 0）。

### ADB

| 項目 | 改版前 | 改版後 |
|---|---|---|
| Android 7 以上（shell v2） | stdout／stderr 分開、有 exit code | 不變 |
| Android 5–6 | `exec` 失敗：`device does not support shell protocol v2` | 改用 `exec:` 服務 |
| Android 4 | 同上 | 改用 `shell:`（透過 PTY），`\r\n` 轉回 `\n` |
| 舊裝置上的 stderr | — | 併入 stdout（舊協定沒有獨立的 stderr） |
| 舊裝置上的 exit code | — | 由一行帶隨機碼的標記取得，並從輸出中移除 |
| 舊裝置上的指令長度 | — | 上限約 4 KB，超過會給出明確錯誤，建議先上傳腳本 |

---

## 五、升級注意事項

以下是會改變既有呼叫結果的地方：

1. **直接呼叫 MCP 時，local 檔案路徑必須是絕對路徑。** 改版前傳相對路徑會拿到錯誤的目錄，現在改為明確錯誤。透過 `ternterm-cli` 不受影響（CLI 會自動轉成絕對路徑）。
2. **`exec local` 未指定 `cwd` 時改在家目錄執行**（CLI 則是呼叫端目前目錄），不再取決於 GUI 是怎麼被啟動的。
3. **CLI `job read`／`job wait` 預設只回傳新輸出。** 需要完整輸出請加 `--from-start`，或明確給 `--stdout-offset`。
4. **CLI exit code**：`--json exec` 會回傳遠端的 exit code，`job wait` 在 job 仍在跑時回傳 124。以 exit code 判斷成敗的腳本請確認。
5. **CLI 會拒絕寫在引號指令後面的 ternterm 旗標**（exit 2）。真的要把這些字串送到遠端，請在 target 後面加 `--`。
6. **Windows local 的 exit code 變得正確**：過去因為一律回傳 0 或 1 而「看起來成功」的腳本，現在可能會回報失敗。
7. **純文字輸出的格式變了**（`discover`、`ls`、`job list`）。解析純文字的腳本請改用 `--json`，`--json` 的結構沒有變。

---

## 六、驗證

- `go test ./...`、`go vet ./...` 全部通過；每項修正都附回歸測試，並確認修正前會失敗。
- 以正式編譯的 Ternterm（`C:\ternterm`）實測：
  - Windows local：exit code、語法錯誤行號、`using namespace`、中文、60 KB 腳本、暫存檔清除；
  - `job follow`：20,000 行完整印出；沒有換行的提示在 0.4 秒內出現；
  - ADB（SDK 15 裝置，只跑唯讀指令）：輸出、併入的 stderr、exit code 0／1／3、中文、逾時；半個控制碼停在尾端時 `job read --wait 2000` 確實等滿 2 秒；
  - `tools/list` 與 `instructions` 直接向伺服器取得：5,388／937 字元。
- 未在正式版驗證：關閉 MCP 模組時等待 job 收尾（需要停用模組，只有單元測試）。
