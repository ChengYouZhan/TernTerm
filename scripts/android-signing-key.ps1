# Creates the key that signs the Android app (once), and helps to store it as
# GitHub secrets. keytool asks for the password; this script never sees it.
#
#   powershell -ExecutionPolicy Bypass -File scripts\android-signing-key.ps1
#
# Run it again to only repeat the GitHub part with the existing key.
$ErrorActionPreference = 'Stop'

$dir = Join-Path $env:USERPROFILE 'ternterm-signing'   # outside the repository
$key = Join-Path $dir 'ternterm-release.jks'

$keytool = @(
    $(if ($env:JAVA_HOME) { Join-Path $env:JAVA_HOME 'bin\keytool.exe' }),
    "$env:ProgramFiles\Android\Android Studio\jbr\bin\keytool.exe",
    $(Get-Command keytool -ErrorAction SilentlyContinue | ForEach-Object { $_.Source })
) | Where-Object { $_ -and (Test-Path $_) } | Select-Object -First 1
if (-not $keytool) { throw 'keytool was not found. Install Android Studio or a JDK first.' }

if (Test-Path $key) {
    Write-Host "Using the existing key: $key"
} else {
    New-Item -ItemType Directory -Force $dir | Out-Null
    Write-Host 'Choose a password for the signing key (at least 6 characters; it is not shown while you type).'
    & $keytool -genkeypair -keystore $key -storetype PKCS12 -alias ternterm -keyalg RSA -keysize 4096 -validity 10000 -dname 'CN=Ternterm'
    if ($LASTEXITCODE -ne 0 -or -not (Test-Path $key)) { throw 'The key was not created.' }
    Write-Host "Created $key"
}

[Convert]::ToBase64String([IO.File]::ReadAllBytes($key)) | Set-Clipboard
Start-Process 'https://github.com/ChengYouZhan/TernTerm/settings/secrets/actions/new'
Write-Host @"

The key is on the clipboard as text. On the GitHub page that just opened, add two secrets:

  1. ANDROID_KEYSTORE_BASE64     paste the clipboard (Ctrl+V)
  2. ANDROID_KEYSTORE_PASSWORD   the password you chose

Then BACK UP $key and its password somewhere safe.
Without them, nobody can update an installed app any more.
"@
[void](Read-Host 'Press Enter after pasting the key to clear the clipboard')
Set-Clipboard -Value ' '
