import type {Lang} from '../i18n'

const en = {
    sessions: 'Sessions', search: 'Search', add: 'New session', edit: 'Edit', remove: 'Delete', cancel: 'Cancel',
    save: 'Save', connect: 'Connect', settings: 'Settings', close: 'Close', copy: 'Copy all', paste: 'Paste',
    empty: 'No saved sessions yet. Import a backup from the desktop app, or add a session.',
    noMatch: 'No session matches.',
    import: 'Import desktop backup',
    importHint: 'On the desktop, export a backup from Settings and copy the JSON file to this phone. Passwords and private keys are not in it.',
    imported: 'Import finished. Sessions: {n}, favorite commands: {f}.',
    needKey: 'Sessions that still need their private key: {n}. Open each one to add it.',
    name: 'Name', host: 'Host', port: 'Port', user: 'User', auth: 'Sign in with', password: 'Password', key: 'Private key',
    passphrase: 'Key passphrase', group: 'Folder', remember: 'Remember the password on this device',
    keepPassword: 'Saved — leave empty to keep it',
    chooseKey: 'Choose key file', keyReady: 'Key added', keyMissing: 'This session needs its private key on this phone.',
    keyNote: 'The key is stored encrypted with the Android Keystore.',
    viaCloudflare: 'Connect through Cloudflare Access',
    proxyUnsupported: 'This session uses a ProxyCommand that a phone can\'t run: {c}',
    hostRequired: 'Host and user are required.',
    confirmDelete: 'Delete “{n}”? Its saved password is deleted too.',
    connecting: 'Connecting to {n}…',
    accessWait: 'Finish the Cloudflare login in your browser, then come back here.',
    accessReopen: 'Open the login page again',
    unknownHost: 'Trust this server?',
    unknownHostText: 'First connection to {h}. Check that this fingerprint matches the server:',
    trust: 'Trust and connect',
    changedHost: 'The server\'s key has changed',
    changedHostText: '{h} now shows a different key. Someone may be intercepting the connection, or the server was reinstalled. Only replace the key if you know why it changed.',
    oldKey: 'Known key', newKey: 'New key', replaceKey: 'Replace the key and connect',
    ended: 'Session ended', confirmClose: 'Close “{n}”? The connection will be ended.',
    history: 'Command history', noHistory: 'No commands yet. Commands you run here are listed for this machine.',
    historyHint: 'Tap a command to type it, then press Enter yourself. Start a command with a space to keep it out of the history.',
    pin: 'Add to favorites', unpin: 'Remove from favorites', clearHistory: 'Clear', keepsFavorites: 'Clear this machine\'s history? Favorites are kept.', screenText: 'Screen text',
    fontSize: 'Terminal font size', language: 'Language', version: 'Version',
    latin: 'Keyboard: letters (typed at once)', ime: 'Keyboard: input method (Chinese etc.)',
}

const zhTW: Record<keyof typeof en, string> = {
    sessions: '連線', search: '搜尋', add: '新增連線', edit: '編輯', remove: '刪除', cancel: '取消',
    save: '儲存', connect: '連線', settings: '設定', close: '關閉', copy: '全部複製', paste: '貼上',
    empty: '還沒有連線。可以匯入電腦版的備份，或新增連線。',
    noMatch: '沒有符合的連線。',
    import: '匯入電腦版備份',
    importHint: '在電腦版的設定匯出備份，把 JSON 檔傳到這支手機。檔案不含密碼和私鑰。',
    imported: '已匯入 {n} 個連線、{f} 個收藏指令。',
    needKey: '其中 {n} 個連線使用私鑰，第一次開啟時請加入金鑰。',
    name: '名稱', host: '主機', port: '連接埠', user: '使用者', auth: '登入方式', password: '密碼', key: '私鑰',
    passphrase: '私鑰密碼', group: '資料夾', remember: '在這台裝置記住密碼',
    keepPassword: '已儲存，留空表示不變更',
    chooseKey: '選擇金鑰檔', keyReady: '已加入金鑰', keyMissing: '這個連線需要在手機上加入私鑰。',
    keyNote: '金鑰會以 Android Keystore 加密儲存。',
    viaCloudflare: '透過 Cloudflare Access 連線',
    proxyUnsupported: '這個連線使用手機無法執行的 ProxyCommand：{c}',
    hostRequired: '請填寫主機和使用者。',
    confirmDelete: '要刪除「{n}」嗎？已儲存的密碼也會一併刪除。',
    connecting: '正在連線到 {n}…',
    accessWait: '請在瀏覽器完成 Cloudflare 登入，再回到這裡。',
    accessReopen: '重新開啟登入頁',
    unknownHost: '要信任這台伺服器嗎？',
    unknownHostText: '第一次連線到 {h}。請確認指紋與伺服器相符：',
    trust: '信任並連線',
    changedHost: '伺服器的金鑰已變更',
    changedHostText: '{h} 出示了不同的金鑰。連線可能遭到攔截，也可能是伺服器重裝過。確定原因後才取代金鑰。',
    oldKey: '原本的金鑰', newKey: '新的金鑰', replaceKey: '取代金鑰並連線',
    ended: '連線已結束', confirmClose: '要關閉「{n}」嗎？連線會中斷。',
    history: '指令歷史', noHistory: '還沒有指令。在這裡執行過的指令會依機器列出。',
    historyHint: '點一下會輸入指令，再由你按 Enter 執行。開頭加一個空格的指令不會記錄。',
    pin: '加入收藏', unpin: '取消收藏', clearHistory: '清除', keepsFavorites: '要清除這台機器的歷史嗎？收藏會保留。', screenText: '畫面文字',
    fontSize: '終端機字型大小', language: '語言', version: '版本',
    latin: '鍵盤：英數（立即輸入）', ime: '鍵盤：輸入法（中文等）',
}

export type Key = keyof typeof en
export type T = (key: Key, vars?: Record<string, string | number>) => string

export function translator(lang: Lang): T {
    const dict = lang === 'zh-TW' ? zhTW : en
    return (key, vars) => dict[key].replace(/\{(\w+)\}/g, (m, k) => String(vars?.[k] ?? m))
}
