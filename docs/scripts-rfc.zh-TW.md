# RFC：統一腳本自動化架構（本機 RPC 與串流轉發）

> [English](scripts-rfc.md) | **繁體中文**  
> 狀態：**草案 / 討論中**  
> 範圍：以單一可程式化的 `scripts` 自動化引擎，整併並取代現有的積木式 `macro` 與 `trigger` 模組。

## 1. 動機

目前獨立存在的積木式 `macro`（固定步驟 `send` / `delay` / `wait`）與 `trigger`（關鍵字匹配觸發動作）有兩個架構上的限制：

1. **表達力不足**：固定積木無法撰寫條件分支（`if`/`else`）、迴圈、正規式群組擷取（例如從開機 log 抓出 IP 或錯誤碼）、重試邏輯、讀寫本地檔案/報表，或呼叫外部 HTTP API 與工具。
2. **概念重疊**：
   - **Trigger** 本質上就是「常駐監聽終端輸出的腳本」。
   - **Macro** 本質上就是「一次性執行完畢的自動化腳本」。
   - 單行常用指令片段則已經由「命令歷史收藏（`Ctrl+1…9`）」完整涵蓋。

對於操作嵌入式設備（Serial / ADB）與遠端伺服器（SSH）的工程師而言，電腦上本來就有熟悉的開發環境（Python、PowerShell、Bash、Node.js、Go 執行檔）。最理想的做法是由 Ternterm **將終端機的輸入輸出與連線事件轉發給使用者的腳本**，同時保留終端機畫面讓使用者即時監看並在需要時手動接管。

---

## 2. 架構邊界重新定義：Plugins vs. Scripts

為了避免與既有的插件系統（`docs/plugins.md`）職責重疊，Ternterm 的擴充機制明確切分為兩層：

| 維度 | **Plugins（UI 插件）** | **Scripts（本機 RPC 自動化腳本）** |
|---|---|---|
| **核心定位** | 擴充 **Ternterm 的介面與互動體驗** | 驅動 **終端機自動化與外部系統整合** |
| **執行環境** | 瀏覽器沙箱 `<iframe sandbox="allow-scripts">`（JS / HTML / CSS） | 使用者本機程序（Python / PowerShell / Bash / Node / 原生執行檔） |
| **安全邊界** | **沙箱隔離**（無網路、無檔案系統、權限同意制、不代按 Enter） | **使用者自己的本機程式**（直接使用本機環境與套件，可送 Enter 與 Hex） |
| **介面形式** | 右側 Plugin Dock 完整自訂面板 | 無自訂 UI；僅輸出 `stderr` 執行日誌、發送 `notify` 通知、標記終端 `highlight` |
| **典型場景** | LLM 助手、協定解析視覺化面板、自訂工具面板 | U-Boot 開機自動攔截、產線燒錄驗證、100 次重開機壓測、異常 log 自動通知 Slack/Webhook |

---

## 3. 業界常見做法權衡

1. **專有腳本語言（DSL）**：體積小，但使用者需額外學習語法，無法使用既有套件生態。
2. **內嵌直譯器（如內建 Python / JS）**：免安裝外部環境，但內嵌 Python 會讓安裝包暴增數十 MB 且與本機 `venv` 隔離；內嵌 JS 沙箱則無法呼叫外部系統工具。
3. **純鍵盤錄製回放**：適合靜態重複動作，但無法應付動態提示字元或分支邏輯。
4. **本機 RPC + 串流轉發（推薦）**：維持 Ternterm 單一輕量執行檔、支援任何語言與本機套件，且腳本執行時終端機畫面依然即時可見、隨時可中斷接手。

---

## 4. `scripts` 模組架構草案

### 4.1 本機一次性 RPC 與事件串流
啟動腳本時，Ternterm 在 `127.0.0.1:0` 建立一個僅限該次執行有效的本地 HTTP / NDJSON 伺服器，搭配隨機一次性 Token，透過環境變數傳遞給腳本：

- `TERNTERM_API=http://127.0.0.1:<port>`
- `TERNTERM_TOKEN=<random-token>`
- `TERNTERM_SESSION=<session-id>`
- `TERNTERM_MACHINE=<machine-key>`

#### 控制端點（RPC）
- `POST /send` — 送出文字至綁定的終端機（`{"text": "reboot\r"}`）
- `POST /send_hex` — 送出原始 Hex 位元組（適用於 Serial 二進位協定）
- `POST /expect` — 等待輸出符合子字串或正規式（含 timeout），回傳匹配內容與捕獲群組
- `POST /notify` — 在 Ternterm 顯示 Toast 通知
- `POST /highlight` — 在終端機高亮標記目前／符合的行
- `POST /reconnect` — 請求重新連線（視連線類型支援）
- `GET /stream` — NDJSON 即時事件串流（`data`、`line`、`disconnected`、`reconnected`、`stopping`）

#### 選配：Stdio 串流轉發模式
針對想零樣板快速寫小腳本的情境，可切換為 Stdio 模式：直接把去 ANSI 後的終端輸出逐行導到腳本 `stdin`，腳本印到 `stdout` 的內容自動送回終端機，`stderr` 顯示在執行日誌區。

### 4.2 零依賴 Python 輔助模組（`ternterm.py`）
於使用者腳本資料夾提供一份約 50 行、僅使用 Python 標準庫的 `ternterm.py`，同時涵蓋一次性巨集與常駐監聽（原 Trigger）：

```python
import ternterm as tt

# 一次性自動化（取代舊 Macro）
tt.send("ifconfig eth0\r")
m = tt.expect(r"inet (\d+\.\d+\.\d+\.\d+)", timeout=5)
tt.notify(f"裝置 IP：{m.group(1)}")

# 常駐事件監聽（取代舊 Trigger）
for line in tt.lines():
    if "Kernel panic" in line:
        tt.highlight("#f85149")
        tt.notify("偵測到 Kernel panic！")
```

---

## 5. 設備斷線與重連處理機制

在嵌入式開發與伺服器維運中，斷線（如板子 `reboot` 造成 USB CDC 重置、ADB 進入 bootloader、SSH 重開機）往往是正常測試流程的一部分，不應直接暴力殺掉腳本，也不能讓腳本無限卡死。

### 5.1 明確的生命週期事件
裝置斷線時，RPC 伺服器維持存活，改由事件串流推送狀態事件：

- `disconnected`（附 `reason`：`eof`、`unplugged`、`closed`）— 設備斷線
- `reconnected`（附新 `sessionId`）— 同一台設備（同 `machine`：同 COM 埠 / 同 ADB serial / 同 SSH 主機）回到線上，RPC 自動將後續 `send` / `expect` 重新綁定到新連線
- `stopping` — 使用者點擊 **Stop** 或關閉 Ternterm（給予短暫寬限時間收尾後再強制終止）

### 5.2 預設 Fail-Fast 與顯式重連
- **預設安全（Fail-Fast）**：腳本若在斷線狀態呼叫 `send()` 或 `expect()`，RPC 直接回傳 `410 Gone`（Python 拋出 `DisconnectedError`），未處理斷線的腳本會立即清楚報錯結束。
- **顯式等待重連（壓測 / 重開機驗證）**：
  ```python
  for i in range(1, 101):
      tt.send("reboot\r")
      tt.wait_disconnect(timeout=15)   # 等待裝置斷線
      tt.wait_reconnect(timeout=60)    # 等待重連並自動重綁
      tt.expect(r"login:", timeout=30) # 驗證開機成功
      tt.log(f"第 {i} 次重開機通過")
  ```
- **各連線類型重連配合**：
  - **Serial**：銜接 Ternterm 既有的熱插拔自動重連機制，裝置回來後自動送出 `reconnected`。
  - **ADB**：監聽 `devices:changed`，偵測到同一個 `serial` 回到 `device` 狀態時自動重開 shell 並重綁。
  - **SSH**：腳本可呼叫 `tt.reconnect()` 或等待使用者重連同主機。

### 5.3 防殭屍程序清理
點擊 **Stop**、關閉 Ternterm 或停用 `scripts` 模組時，立即關閉臨時 RPC Server 並終止整個腳本程序樹（Windows 使用 Job Object、Linux 使用 Process Group `SIGTERM` → `SIGKILL`），不殘留背景程序。

---

## 6. 與 AI Agent 的合作模式（Scripts + LLM / MCP）

建立乾淨的 **本機 RPC + 事件串流** 底座後，確定性腳本與 AI Agent 會形成高度互補：

- **腳本（Scripts）**：負責**確定性、毫秒級速度、零 Token 成本**的自動化流程（高頻迴圈、開機攔截、精確 Hex 封包）。
- **Agent（AI）**：負責**撰寫／修復腳本、診斷非預期錯誤、高階除錯決策**（解讀未知 Kernel panic、分析卡住的開機 log、驅動改碼驗證閉環）。

在同一套 RPC 底座上可自然支援三種合作模式：

### 6.1 模式一：Agent 當「腳本產生器與維修工」
- 使用者用自然語言描述自動化需求，由 Agent 產出呼叫 `ternterm.py` 的腳本，確認後即可執行——**執行階段 100% 是確定性腳本，快速且不消耗 Token**。
- 當腳本因韌體提示字元改版或逾時失敗時，將錯誤與最後幾十行終端輸出交給 Agent 自動修正腳本。

### 6.2 模式二：腳本為主、異常升級給 Agent（Escalation）
- 99% 的正常流程由腳本執行；只有遇到未預期的錯誤或逾時，腳本才透過 RPC（例如 `POST /ask_agent`）呼叫內建 LLM 協助診斷：
  ```python
  try:
      tt.expect(r"login:", timeout=30)
  except tt.TimeoutError:
      report = tt.ask_agent(
          "板子 30 秒內未開到 login，請分析這段開機 log 找出卡在哪裡",
          context=tt.tail(80),
      )
      tt.notify(report)
  ```

### 6.3 模式三：將 Ternterm RPC 包裝為 MCP Server（IDE ↔ 實機硬體閉環）
- 本地 RPC 提供的原語（`sessions`、`send`、`send_hex`、`expect`、`read_screen`、`wait_reconnect`）天然對應 **Model Context Protocol (MCP)** 的 Tools。
- 透過一層極薄的 MCP 介面，IDE 中的外部 Coding Agent 可直接經由 Ternterm 操作桌上的實體開發板（Serial / ADB）與遠端 SSH 主機，打通「**改碼 → 編譯 → 燒錄／部署 → 看實機 log → 除錯**」的完整閉環。
- **安全閘道由 Ternterm 掌控**：預設關閉，支援依分頁個別開放（唯讀觀察，或寫入前須經使用者核准）。

```text
                  ┌──► 使用者腳本（Python / PS1 / Bash — 高速確定性自動化）
Ternterm 本機 RPC ┼──► 腳本異常時升級給內建 LLM（診斷錯誤、自動修腳本）
                  └──► MCP 橋接外部 Coding Agent（IDE ↔ 實體硬體除錯閉環）
```

---

## 7. 實作前待決定的開放問題

1. **舊模組去留**：`scripts` 上線後，是否直接移除 `internal/trigger` 與 `internal/macro`，或暫時保留過渡？
2. **自動掛載規則**：腳本是否需要輕量標頭／設定（例如連上 `serial:*` 或特定 SSH 主機時自動掛載執行）？
3. **腳本存放與編輯**：集中存放在 `<UserConfigDir>/Ternterm/scripts/`，並支援一鍵以 Ternterm 內建 `EditorTab` 開啟編輯？
4. **多語言輔助庫**：先提供零依賴的 `ternterm.py` 與原始 HTTP/curl 文件，後續視需求再補 PowerShell / Node.js helper？
5. **Agent / MCP 安全控管**：MCP 是否作為 `scripts` 之上的獨立可開關模組（`mcp`），並提供每個分頁「唯讀 / 核准後寫入」權限控制？
