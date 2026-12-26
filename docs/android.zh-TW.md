# Ternterm Android 版

[English](android.md)

Android 8.0 以上的 SSH 終端機，連線設定從電腦版帶過來。第一版包含：已存連線（密碼或私鑰）、
Cloudflare Access、主機金鑰確認、多分頁、兩排終端機按鍵（Esc、Tab、Ctrl+C、方向鍵等）、指令歷史與收藏。
SFTP、埠轉發、Serial、ADB、插件和 MCP 目前只有電腦版有。

## 安裝

用手機開啟 [Ternterm-android.apk](https://github.com/ChengYouZhan/TernTerm/releases/latest/download/Ternterm-android.apk)，
Android 詢問時允許瀏覽器安裝應用程式。目前是 arm64 裝置適用的測試版，尚未在 Play 商店上架。
更新時用同樣的方式安裝新版 APK，連線會保留。

## 從電腦搬移連線

1. 電腦版：**設定 → 匯出備份**，把 JSON 檔傳到手機。
2. 手機：**⚙ → 匯入電腦版備份**。

備份不含密碼和私鑰。密碼在連線時輸入；使用私鑰的連線會請你選一次金鑰檔。再次匯入會更新連線，
並保留手機上已加入的金鑰。加入金鑰後，請刪除手機「下載」資料夾裡的金鑰檔。

## 使用須知

- **中文等輸入法**：按按鍵列的 **A** 會切換成 **中**。「A」模式每個鍵立即送出，不會自動校正；
  「中」模式可正常使用輸入法，選字後才送出。
- **指令歷史**（🕘）依機器存在手機上，和 shell 自己的歷史一樣是純文字。點一下會輸入指令，由你按
  Enter。開頭加一個空格的指令不會記錄；在 `tmux` 等全螢幕程式裡執行的指令也不會記錄。電腦版備份
  會帶來收藏，但不含歷史。
- **Cloudflare Access**：ProxyCommand 是 `cloudflared access ssh --hostname …` 的連線可直接使用，
  手機不需安裝 `cloudflared`。登入時會開啟手機瀏覽器，完成後回到 App。登入會記住，直到
  Cloudflare 讓它過期。其他 ProxyCommand 無法在手機上執行。
- **背景執行**：連線期間會顯示通知，讓 Android 保留 App；但手機仍可能把它停掉（有些廠牌省電很嚴格），
  切換網路也會中斷 SSH。長時間的工作請用 `tmux`。
- **密碼與金鑰**以 Android Keystore 的金鑰加密，該金鑰不會離開手機，也不會進入 Android 的備份。
  移除 App 後就沒了。

上架 Google Play 的素材與步驟在 [android/store](../android/store/README.zh-TW.md)。

## 編譯

需要 Go、Node.js、JDK 17 以上，以及 Android SDK 和 `android/gradle.properties` 指定版本的 NDK。
在 Bash（Windows 用 Git Bash）設好 `ANDROID_HOME` 和 `JAVA_HOME`：

```bash
(cd frontend && npm ci && npm run build:mobile)   # 介面
./scripts/android-core.sh                         # Go 核心
(cd android && ./gradlew :app:assembleDebug)      # android/app/build/outputs/apk/debug/app-debug.apk
(cd android && ./gradlew :app:connectedDebugAndroidTest) # 鍵盤輸入測試，要先開模擬器
```

改了介面要重跑第一步，改了 Go 要重跑第二步。

## GitHub 編譯

推送到 `main`、相關的 PR，或在 Actions 頁手動執行，都會跑 `.github/workflows/android.yml`。
測試版 APK 在該次執行的 **Artifacts**（`ternterm-android-debug`），可和正式版並存。每次執行的
測試簽章都不同，安裝新的測試版前要先移除舊的（資料會一併刪除）。

設定好簽章金鑰後，每次推送還會編譯**正式簽章**的 APK（artifact `ternterm-android-release`），
可直接更新已安裝的正式版並保留資料。推送版本標籤（`v1.6.0`）時會附到 `release.yml` 建立的 Release。

### 簽章金鑰（只做一次）

Android 只接受同一把金鑰簽的更新。**金鑰或密碼遺失，使用者就只能移除重裝**，所以兩者都要備份在
安全的地方，不要放進儲存庫。

```powershell
powershell -ExecutionPolicy Bypass -File scripts\android-signing-key.ps1
```

腳本會請你設定密碼，把金鑰建立在 `%USERPROFILE%\ternterm-signing`，再把金鑰內容放到剪貼簿，
並開啟 GitHub 新增 secret 的頁面。請新增兩個：

| Secret | 內容 |
|---|---|
| `ANDROID_KEYSTORE_BASE64` | 直接貼上剪貼簿 |
| `ANDROID_KEYSTORE_PASSWORD` | 你設定的密碼 |

（金鑰若是用其他方式建立的，可再設定 `ANDROID_KEY_ALIAS` 和 `ANDROID_KEY_PASSWORD`；
預設是 `ternterm` 和同一個密碼。）

沒有設定這些 secret 時，其他部分照常運作，只是沒有正式簽章的 APK。

應用程式 ID `io.github.chengyouzhan.ternterm` 在第一次發布後就不能再改，否則會被當成另一個 App。
