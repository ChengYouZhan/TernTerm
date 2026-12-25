# Ternterm for Android

[繁體中文](android.zh-TW.md)

An SSH terminal for Android 8.0 and later that takes its sessions from the
desktop app. This first version has: saved sessions (password or private key),
Cloudflare Access, host key confirmation, several tabs, a key bar
(Esc, Tab, Ctrl, Alt, arrows, …), and favorite commands. SFTP, port forwarding,
serial, ADB, plugins and MCP are desktop only for now.

## Moving sessions from the desktop

1. Desktop: **Settings → export a backup**, and copy the JSON file to the phone.
2. Phone: **⚙ → Import desktop backup**.

A backup has no passwords or private keys. Enter a password when you connect;
sessions that use a private key ask for the key file once. Importing again
updates the sessions and keeps the keys already on the phone. Delete the key
file from the phone's Downloads folder after adding it.

## Good to know

- **Chinese and other input methods:** the **A** button in the key bar switches
  to **中**. In *A* every key is sent at once, without autocorrect; in *中* the
  input method works as usual and its text is sent when you choose it.
- **Cloudflare Access:** sessions whose proxy command is
  `cloudflared access ssh --hostname …` work without `cloudflared`. The phone's
  browser opens for the login; come back to the app afterwards. The login is
  remembered until Cloudflare lets it expire. Other proxy commands can't run
  on a phone.
- **In the background:** a notification shows while a session is open. Android
  then keeps the app running, but the phone may still stop it (some makers are
  strict about battery use), and changing networks ends an SSH connection. Use
  `tmux` for long jobs.
- **Secrets** are encrypted with a key in the Android Keystore that never leaves
  the phone, and are excluded from Android's own backups. If the app is
  removed they are gone.

## Building

Needs Go, Node.js, a JDK (17 or later), and an Android SDK with the NDK version in
`android/gradle.properties`. In Bash (Git Bash on Windows), with
`ANDROID_HOME` and `JAVA_HOME` set:

```bash
(cd frontend && npm ci && npm run build:mobile)   # UI -> android/app/src/main/assets/www
./scripts/android-core.sh                         # Go core -> android/app/libs/ternterm-core.aar
(cd android && ./gradlew :app:assembleDebug)      # android/app/build/outputs/apk/debug/app-debug.apk
```

Repeat the first step after changing the UI and the second after changing Go code.

## GitHub builds

`.github/workflows/android.yml` runs on pushes to `main` and pull requests that
touch the app, or by hand from the Actions page. The debug APK is in the run's
**Artifacts** (`ternterm-android-debug`). It installs next to the released app as a
separate one. Each run signs with a new debug key, so remove the old
debug app before installing another (this deletes its data).

Version tags (`v1.6.0`) also build a **signed** APK and attach it to the release
that `release.yml` creates. This needs a signing key, set up once.

### Signing key (once)

Android only installs an update that is signed with the same key. **If the key or its
password is lost, users must uninstall and start over**, so keep a
backup of both somewhere safe, outside the repository.

```powershell
keytool -genkeypair -keystore ternterm-release.jks -storetype PKCS12 -alias ternterm -keyalg RSA -keysize 4096 -validity 10000
```

(`keytool` is in the JDK's `bin` folder; with Android Studio it is in
`C:\Program Files\Android\Android Studio\jbr\bin`.)

Then add four repository secrets under **Settings → Secrets and variables → Actions**:

| Secret | Value |
|---|---|
| `ANDROID_KEYSTORE_BASE64` | the file as Base64, see below |
| `ANDROID_KEYSTORE_PASSWORD` | the password you chose |
| `ANDROID_KEY_ALIAS` | `ternterm` |
| `ANDROID_KEY_PASSWORD` | the same password (PKCS12 has only one) |

```powershell
[Convert]::ToBase64String([IO.File]::ReadAllBytes("$PWD\ternterm-release.jks")) | Set-Clipboard
```

Without these secrets a release still works; it just has no APK.

The application ID `io.github.chengyouzhan.ternterm` can't change after the first
release: Android would treat it as a different app.

## How it is built

```
frontend/src/mobile/   React + xterm.js UI, shown in a WebView from the app's own files
android/               Kotlin shell: WebView, keyboard input, file picker, Keystore, notification
mobile/                gomobile binding (simple types only)
internal/mobilecore/   JSON calls and events around the desktop's SSH, profile and history code
internal/cfaccess/     Cloudflare Access client
```

SSH connections live in Go, not in the page, so they survive when Android
destroys the page; the page then redraws from the last 512 KB of output.
