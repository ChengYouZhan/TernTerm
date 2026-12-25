# 上架 Google Play

素材都在 `fastlane/metadata/android/`（英文 `en-US`、繁中 `zh-TW`），可以直接複製到 Play Console，
也相容 fastlane 的格式。

| 檔案 | 用途 |
|---|---|
| `title.txt`、`short_description.txt`、`full_description.txt` | 名稱、簡短說明、完整說明 |
| `images/icon.png` | 圖示，512×512 |
| `images/featureGraphic.png` | 主題圖片，1024×500 |
| `images/phoneScreenshots/` | 手機截圖，1080×1920，五張 |

改圖上的標語：編輯 `render.py` 後執行 `python android/store/render.py`。原始截圖在 `screens/`，
內容是示範資料。

## 步驟

1. **設定簽章金鑰**，見 [docs/android.zh-TW.md](../../docs/android.zh-TW.md)。之後 GitHub 每次編譯都會產生
   `ternterm-android-play`，裡面的 `Ternterm.aab` 就是要上傳的檔案。
2. **註冊開發者帳號**（個人）：一次性 25 美元，不收預付卡，並要驗證身分和一支 Android 手機。
   Play 上會公開你的法定姓名、國家和開發者電子郵件；App 有收費時還會公開完整地址
   （[官方說明](https://support.google.com/googleplay/android-developer/answer/13628312)）。
   建議另外申請一個信箱當公開聯絡用。
3. 用自己的帳號登入 [Play Console](https://play.google.com/console)，**建立應用程式**：
   名稱 `Ternterm: SSH Terminal`、預設語言英文、類型「應用程式」、免費。
4. **商店資訊**：填入上表的素材，再新增繁體中文翻譯。類別建議選「工具」。聯絡用的電子郵件會公開顯示。
5. **應用程式內容**（以下是依目前程式碼建議的答案，送出前請自己確認）：
   - 隱私權政策：`https://chengyouzhan.github.io/TernTerm/privacy/`
   - 廣告：沒有
   - 應用程式存取權：需要使用者自己的 SSH 伺服器。審查人員可能需要一台能登入的測試主機，
     請準備臨時的，不要用自己的機器。
   - 資料安全性：開發者不收集、不分享資料
   - 目標對象：18 歲以上
   - 前景服務（`specialUse`）：用途是「使用者切換到其他 App 時，維持互動式 SSH 連線；只在有連線時執行」。
     可能需要附一段示範影片。
6. **測試**：2023 年 11 月 13 日之後建立的個人帳號，要先有至少 12 位測試者連續加入封閉測試 14 天，
   才能申請正式發布（[官方說明](https://support.google.com/googleplay/android-developer/answer/14151465)）。

## 注意

- **Play 版與 GitHub 版的簽章**：Play 預設用 Google 產生的金鑰簽署，和 GitHub 上的 APK 不同，兩者不能互相更新。
  想要相同，建立應用程式時就要在「Play 應用程式簽署」選擇上傳自己的金鑰。
- 每次上傳的版本代碼都必須比上次高。它由版本號算出（1.6.0 → 10600），所以同一個版本號只能上傳一次。
- 公開上架後，把官網和 README 的「測試中」改成商店連結。
