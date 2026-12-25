package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"ternterm/internal/adb"
	"ternterm/internal/backup"
	"ternterm/internal/clipath"
	"ternterm/internal/config"
	"ternterm/internal/device"
	"ternterm/internal/history"
	"ternterm/internal/llm"
	"ternterm/internal/localshell"
	"ternterm/internal/mcp"
	"ternterm/internal/module"
	"ternterm/internal/osutil"
	"ternterm/internal/plugin"
	"ternterm/internal/scripts"
	"ternterm/internal/secrets"
	"ternterm/internal/serialconsole"
	"ternterm/internal/sessionlog"
	"ternterm/internal/sftpfs"
	"ternterm/internal/sshfwd"
	"ternterm/internal/sshterm"
	"ternterm/internal/sysmon"
	"ternterm/internal/terminal"
	"ternterm/internal/textfile"
	"ternterm/internal/updater"
	"ternterm/internal/version"
	"ternterm/internal/wailsevents"
	"ternterm/internal/xfer"

	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// App is the bridge the frontend calls (methods are exposed via Wails bindings
// in frontend/wailsjs/go/main/App). Keep it thin: real logic lives in internal/.
type App struct {
	ctx        context.Context
	emit       *wailsevents.Emitter
	store      *config.Store
	modules    *module.Manager
	terms      *terminal.Manager
	devices    *device.Registry
	local      *localshell.Module
	serial     *serialconsole.Module
	adb        *adb.Module
	ssh        *sshterm.Module
	sshfwd     *sshfwd.Module
	sysmon     *sysmon.Module
	sftp       *sftpfs.Module
	secrets    *secrets.Auto
	plugins    *plugin.Module
	history    *history.Module
	sessionlog *sessionlog.Module
	scripts    *scripts.Module
	mcp        *mcp.Module
	backup     *backup.Service
	updater    *updater.Updater
	clipath    *clipath.Manager
	llm        *llm.Client
}

func NewApp(store *config.Store, bundledPlugins fs.FS) *App {
	emit := &wailsevents.Emitter{}
	terms := terminal.NewManager(emit)
	devices := device.NewRegistry(emit)
	a := &App{
		emit:    emit,
		store:   store,
		terms:   terms,
		devices: devices,
		local:   localshell.New(terms, store, emit),
		serial:  serialconsole.New(devices, terms),
		adb:     adb.New(devices, terms, emit),
	}
	// OS keychain when available, else the master-password vault.
	a.secrets = secrets.NewAuto(filepath.Join(store.Dir(), "vault.json"), secrets.Keychain{})
	a.ssh = sshterm.New(terms, store, a.secrets)
	a.sshfwd = sshfwd.New(a.ssh, emit)
	a.sysmon = sysmon.New(a.ssh)
	a.ssh.OnSessionClose(a.sshfwd.CloseSession)
	a.ssh.OnSessionClose(a.sysmon.ForgetSession)
	a.sftp = sftpfs.New(a.ssh, emit)
	a.sftp.SetOpener(osutil.OpenDefault)
	a.llm = llm.New(store, a.secrets, emit)
	a.updater = updater.New(emit)
	a.clipath = clipath.New()
	a.plugins = plugin.New(bundledPlugins, filepath.Join(store.Dir(), "plugins"), filepath.Join(store.Dir(), "plugin-data"), store)
	a.plugins.OnStop(a.llm.CancelAll)
	a.history = history.New(filepath.Join(store.Dir(), "history.json"), emit)
	a.sessionlog = sessionlog.New(terms, emit)
	a.scripts = scripts.New(filepath.Join(store.Dir(), "scripts"), terms, emit)
	a.modules = module.NewManager(store)
	a.mcp = mcp.New(mcp.Deps{
		ConfigDir:       store.Dir(),
		Store:           store,
		Terms:           terms,
		Devices:         devices,
		Local:           a.local,
		SSH:             a.ssh,
		SSHFwd:          a.sshfwd,
		SysMon:          a.sysmon,
		SFTP:            a.sftp,
		Serial:          a.serial,
		ADB:             a.adb,
		Scripts:         a.scripts,
		Emit:            emit,
		IsModuleEnabled: a.modules.Enabled,
	})
	a.backup = backup.New(store, a.history)
	a.modules.Register(a.local, a.ssh, a.sshfwd, a.sysmon, a.sftp, a.serial, a.adb, a.history, a.sessionlog, a.scripts, a.mcp, a.plugins)
	return a
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.emit.Bind(ctx)
	a.modules.StartEnabled(ctx)
	go func() {
		updater.CleanupOldBinaries()
		// Refresh the PATH copy of ternterm-cli after a move or an update.
		_ = a.clipath.Sync()
	}()
}

func (a *App) shutdown(context.Context) {
	a.modules.StopAll()
}

func (a *App) onSecondInstanceLaunch(_ options.SecondInstanceData) {
	if a.ctx == nil {
		return
	}
	runtime.WindowUnminimise(a.ctx)
	runtime.WindowShow(a.ctx)
	runtime.Show(a.ctx)
}

// --- version & updates ---

func (a *App) AppVersion() version.Info { return version.Current() }

func (a *App) CheckForUpdate() (updater.CheckResult, error) {
	return a.updater.Check(a.ctx)
}

func (a *App) ApplyUpdate(res updater.CheckResult) error {
	if err := a.updater.Apply(a.ctx, res); err != nil {
		return err
	}
	go func() {
		time.Sleep(150 * time.Millisecond)
		runtime.Quit(a.ctx)
	}()
	return nil
}

// --- ternterm-cli on PATH ---

func (a *App) CLIPathStatus() clipath.Status { return a.clipath.Status() }

func (a *App) EnableCLIPath() (clipath.Status, error) { return a.clipath.Enable() }

func (a *App) DisableCLIPath() (clipath.Status, error) { return a.clipath.Disable() }

// --- terminals ---

func (a *App) OpenLocalShell(cols, rows int) (terminal.Info, error) {
	return a.local.Open(cols, rows)
}

// --- local files (sessionID is "local:<termID>") ---

func (a *App) LocalHome() (string, error)                       { return a.local.Home() }
func (a *App) LocalHostname() (string, error)                   { return a.local.Hostname() }
func (a *App) LocalList(dir string) ([]localshell.Entry, error) { return a.local.List(dir) }
func (a *App) LocalMkdir(p string) error                        { return a.local.Mkdir(p) }
func (a *App) LocalRename(from, to string) error                { return a.local.Rename(from, to) }
func (a *App) LocalRemove(p string) error                       { return a.local.Remove(p) }
func (a *App) LocalOpenExternal(p string) error                 { return a.local.OpenExternal(p) }

func (a *App) LocalReadText(p string) (textfile.TextFile, error) {
	return a.local.ReadText(p)
}

func (a *App) LocalReadBinary(p string) (textfile.BinaryFile, error) {
	return a.local.ReadBinary(p)
}

func (a *App) LocalWriteText(tf textfile.TextFile, force bool) (textfile.TextFile, error) {
	return a.local.WriteText(tf, force)
}

func (a *App) LocalUpload(sessionID string, localPaths []string, dstDir string) ([]string, error) {
	return a.local.CopyIn(sessionID, localPaths, dstDir)
}

func (a *App) LocalUploadPick(sessionID, dstDir string) ([]string, error) {
	files, err := runtime.OpenMultipleFilesDialog(a.ctx, runtime.OpenDialogOptions{Title: "Copy files to " + dstDir})
	if err != nil || len(files) == 0 {
		return nil, err
	}
	return a.local.CopyIn(sessionID, files, dstDir)
}

func (a *App) LocalDownloadPick(sessionID string, srcPaths []string) ([]string, error) {
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "Copy to folder"})
	if err != nil || dir == "" {
		return nil, err
	}
	return a.local.CopyOut(sessionID, srcPaths, dir)
}

func (a *App) LocalTransfers() []xfer.Transfer { return a.local.Transfers() }
func (a *App) LocalCancelTransfer(id string)   { a.local.CancelTransfer(id) }
func (a *App) LocalClearFinished()             { a.local.ClearFinished() }

func (a *App) TermWrite(id, data string) error { return a.terms.Write(id, data) }

// TermWriteBytes sends base64-encoded bytes as-is (hex send on serial tabs).
func (a *App) TermWriteBytes(id, b64 string) error {
	data, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return err
	}
	return a.terms.WriteBytes(id, data)
}
func (a *App) TermResize(id string, cols, rows int) error { return a.terms.Resize(id, cols, rows) }
func (a *App) TermClose(id string) error                  { return a.terms.Close(id) }

// --- command history (per machine, see terminal.Info.Machine) ---

func (a *App) HistoryList(machine string) ([]history.Entry, error) { return a.history.List(machine) }
func (a *App) HistoryAdd(machine, cmd string) error                { return a.history.Add(machine, cmd) }
func (a *App) HistorySetFavorite(machine, cmd string, fav bool) error {
	return a.history.SetFavorite(machine, cmd, fav)
}
func (a *App) HistoryMoveFavorite(machine, cmd string, to int) error {
	return a.history.MoveFavorite(machine, cmd, to)
}
func (a *App) HistoryDelete(machine, cmd string) error { return a.history.Delete(machine, cmd) }
func (a *App) HistoryClear(machine string) error       { return a.history.Clear(machine) }

// --- session logging & export ---

func (a *App) SessionLogStartPick(sessionID, defaultName string, stripANSI, timestamps bool) (sessionlog.Status, error) {
	if defaultName == "" {
		defaultName = "session.log"
	}
	p, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           "Record terminal output to log file",
		DefaultFilename: defaultName,
		Filters:         []runtime.FileFilter{{DisplayName: "Log files (*.log, *.txt)", Pattern: "*.log;*.txt"}, {DisplayName: "All files (*.*)", Pattern: "*.*"}},
	})
	if err != nil || p == "" {
		return sessionlog.Status{}, err
	}
	return a.sessionlog.StartRecording(sessionID, sessionlog.Options{
		Path:       p,
		StripANSI:  stripANSI,
		Timestamps: timestamps,
	})
}

func (a *App) SessionLogStop(sessionID string) error { return a.sessionlog.StopRecording(sessionID) }
func (a *App) SessionLogList() []sessionlog.Status   { return a.sessionlog.List() }

func (a *App) SessionExportText(defaultName, content string) (string, error) {
	if defaultName == "" {
		defaultName = "terminal-output.log"
	}
	p, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           "Export terminal output",
		DefaultFilename: defaultName,
		Filters:         []runtime.FileFilter{{DisplayName: "Log files (*.log, *.txt)", Pattern: "*.log;*.txt"}, {DisplayName: "All files (*.*)", Pattern: "*.*"}},
	})
	if err != nil || p == "" {
		return "", err
	}
	return p, os.WriteFile(p, []byte(content), 0o644)
}

// --- scripts (programmatic automation) ---

func (a *App) ScriptsDir() string                                    { return a.scripts.Dir() }
func (a *App) ScriptsList() ([]scripts.ScriptFile, error)            { return a.scripts.List() }
func (a *App) ScriptsCreate(name string) (scripts.ScriptFile, error) { return a.scripts.Create(name) }
func (a *App) ScriptsDelete(name string) error                       { return a.scripts.Delete(name) }
func (a *App) ScriptsRuns() []scripts.RunStatus                      { return a.scripts.Runs() }
func (a *App) ScriptsClearFinished()                                 { a.scripts.ClearFinished() }
func (a *App) ScriptsRun(sessionID, scriptName, mode string) (scripts.RunStatus, error) {
	return a.scripts.Run(sessionID, scriptName, mode)
}
func (a *App) ScriptsStop(runID string) error { return a.scripts.StopRun(runID) }
func (a *App) ScriptsOpenFolder() error {
	if err := os.MkdirAll(a.scripts.Dir(), 0o755); err != nil {
		return err
	}
	return osutil.OpenFolder(a.scripts.Dir())
}

// --- MCP server & Agent visibility ---

func (a *App) MCPStatus() mcp.StatusSnapshot            { return a.mcp.Status() }
func (a *App) MCPActivity() mcp.ActivitySnapshot        { return a.mcp.Activity() }
func (a *App) MCPSetMode(mode string) error             { return a.mcp.SetMode(mode) }
func (a *App) MCPSetPaused(paused bool)                 { a.mcp.SetPaused(paused) }
func (a *App) MCPClearActivity()                        { a.mcp.ClearActivity() }
func (a *App) MCPRegenerateToken() (string, error)      { return a.mcp.RegenerateToken() }
func (a *App) MCPSetSensitivePatterns(p []string) error { return a.mcp.SetSensitivePatterns(p) }
func (a *App) MCPResolveApproval(id, decision, note string) error {
	return a.mcp.ResolveApproval(id, decision, note)
}
func (a *App) MCPExecutablePath() string {
	p, err := os.Executable()
	if err != nil {
		return "ternterm"
	}
	return p
}

// --- serial ---

func (a *App) SerialDefaults(port string) serialconsole.Options { return serialconsole.Defaults(port) }

func (a *App) CheckSerialPort(port string) serialconsole.PortStatus { return a.serial.CheckPort(port) }

func (a *App) SerialPreset(key string) *config.SerialPreset {
	p, ok := a.store.SerialPreset(key)
	if !ok {
		return nil
	}
	return &p
}

func (a *App) SaveSerialPreset(key string, p config.SerialPreset) error {
	return a.store.SaveSerialPreset(key, p)
}

func (a *App) OpenSerial(o serialconsole.Options) (terminal.Info, error) { return a.serial.Open(o) }

// --- adb ---

func (a *App) OpenADBShell(serial string, cols, rows int) (terminal.Info, error) {
	return a.adb.OpenShell(serial, cols, rows)
}

// --- adb files (serial is the device serial; transfers are tagged "adb:<serial>") ---

func (a *App) ADBHome(serial string) (string, error)           { return a.adb.Home(serial) }
func (a *App) ADBHostname(serial string) (string, error)       { return a.adb.Hostname(serial) }
func (a *App) ADBList(serial, dir string) ([]adb.Entry, error) { return a.adb.List(serial, dir) }
func (a *App) ADBMkdir(serial, p string) error                 { return a.adb.Mkdir(serial, p) }
func (a *App) ADBRename(serial, from, to string) error         { return a.adb.Rename(serial, from, to) }
func (a *App) ADBRemove(serial, p string) error                { return a.adb.Remove(serial, p) }
func (a *App) ADBReadText(serial, p string) (textfile.TextFile, error) {
	return a.adb.ReadText(serial, p)
}

func (a *App) ADBReadBinary(serial, p string) (textfile.BinaryFile, error) {
	return a.adb.ReadBinary(serial, p)
}

func (a *App) ADBWriteText(serial string, tf textfile.TextFile, force bool) (textfile.TextFile, error) {
	return a.adb.WriteText(serial, tf, force)
}

func (a *App) ADBUpload(serial string, localPaths []string, remoteDir string) ([]string, error) {
	return a.adb.Upload(serial, localPaths, remoteDir)
}

func (a *App) ADBUploadPick(serial, remoteDir string) ([]string, error) {
	files, err := runtime.OpenMultipleFilesDialog(a.ctx, runtime.OpenDialogOptions{Title: "Upload files to " + remoteDir})
	if err != nil || len(files) == 0 {
		return nil, err
	}
	return a.adb.Upload(serial, files, remoteDir)
}

func (a *App) ADBDownloadPick(serial string, remotePaths []string) ([]string, error) {
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "Download to folder"})
	if err != nil || dir == "" {
		return nil, err
	}
	return a.adb.Download(serial, remotePaths, dir)
}

func (a *App) ADBTransfers() []xfer.Transfer { return a.adb.Transfers() }
func (a *App) ADBCancelTransfer(id string)   { a.adb.CancelTransfer(id) }
func (a *App) ADBClearFinished()             { a.adb.ClearFinished() }

// --- ssh ---

func (a *App) SSHConnect(o sshterm.Options) (sshterm.ConnectResult, error) { return a.ssh.Connect(o) }

func (a *App) ListSSHProfiles() []config.SSHProfile { return a.store.SSHProfiles() }

// SaveSSHProfile saves the connection; with remember, the password goes to
// the OS keychain (an empty password keeps the one already saved).
func (a *App) SaveSSHProfile(p config.SSHProfile, password string, remember bool) (config.SSHProfile, error) {
	return a.ssh.SaveProfile(p, password, remember)
}

func (a *App) DeleteSSHProfile(id string) error { return a.ssh.DeleteProfile(id) }

func (a *App) SSHConfigPreview() ([]config.SSHProfile, error) {
	return sshterm.ReadDefaultSSHConfig()
}

// SSHKeyFiles lists the private keys found in ~/.ssh, for the key-file picker.
func (a *App) SSHKeyFiles() []string { return sshterm.FindKeys(sshterm.DefaultSSHDir()) }

// PickSSHKeyFile opens the OS file dialog in ~/.ssh; "" means cancelled.
func (a *App) PickSSHKeyFile() (string, error) {
	opts := runtime.OpenDialogOptions{Title: "Choose a private key"}
	if d := sshterm.DefaultSSHDir(); d != "" {
		if st, err := os.Stat(d); err == nil && st.IsDir() {
			opts.DefaultDirectory = d
		}
	}
	return runtime.OpenFileDialog(a.ctx, opts)
}

func (a *App) SSHConfigImport(profiles []config.SSHProfile, group string, overwrite bool) (int, error) {
	return a.ssh.ImportProfiles(profiles, group, overwrite)
}

// SSHDraft returns the unfinished "new SSH session" form, or nil.
func (a *App) SSHDraft() *config.SSHProfile {
	p, ok := a.store.SSHDraft()
	if !ok {
		return nil
	}
	return &p
}

// SaveSSHDraft keeps an unfinished "new SSH session" form (no password).
func (a *App) SaveSSHDraft(p config.SSHProfile) error { return a.store.SetSSHDraft(p) }

func (a *App) ClearSSHDraft() error { return a.store.ClearSSHDraft() }

// --- ssh port forwarding ---

func (a *App) SSHForwardAdd(sessionID string, rule config.ForwardRule) (sshfwd.TunnelStatus, error) {
	return a.sshfwd.Add(sessionID, rule)
}
func (a *App) SSHForwardRemove(id string) error                      { return a.sshfwd.Remove(id) }
func (a *App) SSHForwardList(sessionID string) []sshfwd.TunnelStatus { return a.sshfwd.List(sessionID) }

// --- system monitor ---

func (a *App) SysMonSample(sessionID string) (sysmon.Snapshot, error) {
	return a.sysmon.Sample(sessionID)
}

// --- secrets ---

// SecretsStatus says whether passwords go to the OS keychain or the vault,
// and whether the vault still needs the master password.
func (a *App) SecretsStatus() secrets.Status { return a.secrets.Status() }

// UnlockSecrets opens the vault with the master password (creating it the
// first time).
func (a *App) UnlockSecrets(password string) error { return a.secrets.Unlock(password) }

// --- remote editing ---

func (a *App) SFTPReadText(sessionID, p string) (sftpfs.TextFile, error) {
	return a.sftp.ReadText(sessionID, p)
}

func (a *App) SFTPReadBinary(sessionID, p string) (textfile.BinaryFile, error) {
	return a.sftp.ReadBinary(sessionID, p)
}

// SFTPReadTextSudo / SFTPWriteTextSudo do the same as root through sudo.
// password "" tries without one; then "sudo: password required" asks the
// UI for it. The password is used for this call only, never stored.
func (a *App) SFTPReadTextSudo(sessionID, p, password string) (sftpfs.TextFile, error) {
	return a.sftp.ReadTextSudo(sessionID, p, password)
}
func (a *App) SFTPWriteTextSudo(sessionID string, tf sftpfs.TextFile, force bool, password string) (sftpfs.TextFile, error) {
	return a.sftp.WriteTextSudo(sessionID, tf, force, password)
}

// SFTPWriteText saves; fails with "conflict: ..." if the server copy changed,
// unless force.
func (a *App) SFTPWriteText(sessionID string, tf sftpfs.TextFile, force bool) (sftpfs.TextFile, error) {
	return a.sftp.WriteText(sessionID, tf, force)
}

func (a *App) SFTPEditExternal(sessionID, p string) (sftpfs.ExternalEdit, error) {
	return a.sftp.EditExternal(sessionID, p)
}

func (a *App) SFTPResolveExternal(id, action string) error { return a.sftp.ResolveExternal(id, action) }
func (a *App) SFTPStopExternal(id string)                  { a.sftp.StopExternal(id) }
func (a *App) SFTPExternalEdits() []sftpfs.ExternalEdit    { return a.sftp.ExternalEdits() }

// --- sftp (sessionID is the SSH terminal tab's ID) ---

func (a *App) SFTPHome(sessionID string) (string, error)     { return a.sftp.Home(sessionID) }
func (a *App) SFTPHostname(sessionID string) (string, error) { return a.sftp.Hostname(sessionID) }

func (a *App) SFTPList(sessionID, dir string) ([]sftpfs.Entry, error) {
	return a.sftp.List(sessionID, dir)
}

func (a *App) SFTPMkdir(sessionID, p string) error         { return a.sftp.Mkdir(sessionID, p) }
func (a *App) SFTPRename(sessionID, from, to string) error { return a.sftp.Rename(sessionID, from, to) }
func (a *App) SFTPRemove(sessionID, p string) error        { return a.sftp.Remove(sessionID, p) }

// SFTPUpload uploads local paths (e.g. dropped files) into remoteDir.
func (a *App) SFTPUpload(sessionID string, localPaths []string, remoteDir string) ([]string, error) {
	return a.sftp.Upload(sessionID, localPaths, remoteDir)
}

// SFTPUploadPick asks for local files with the OS dialog, then uploads them.
func (a *App) SFTPUploadPick(sessionID, remoteDir string) ([]string, error) {
	files, err := runtime.OpenMultipleFilesDialog(a.ctx, runtime.OpenDialogOptions{Title: "Upload files to " + remoteDir})
	if err != nil || len(files) == 0 {
		return nil, err
	}
	return a.sftp.Upload(sessionID, files, remoteDir)
}

// SFTPDownloadPick asks for a local folder with the OS dialog, then downloads into it.
func (a *App) SFTPDownloadPick(sessionID string, remotePaths []string) ([]string, error) {
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "Download to folder"})
	if err != nil || dir == "" {
		return nil, err
	}
	return a.sftp.Download(sessionID, remotePaths, dir)
}

func (a *App) SFTPTransfers() []sftpfs.Transfer { return a.sftp.Transfers() }
func (a *App) SFTPCancelTransfer(id string)     { a.sftp.CancelTransfer(id) }
func (a *App) SFTPClearFinished()               { a.sftp.ClearFinished() }

// RevealPath shows a downloaded file in the OS file manager.
func (a *App) RevealPath(p string) error { return osutil.Reveal(p) }

// --- plugins (the UI's plugin host checks permissions before calling these) ---

func (a *App) ListPlugins() []plugin.Info                  { return a.plugins.List() }
func (a *App) PluginPermissions() map[string]string        { return plugin.Permissions }
func (a *App) LoadPlugin(id string) (plugin.Bundle, error) { return a.plugins.Load(id) }
func (a *App) DisablePlugin(id string) error               { return a.plugins.Disable(id) }

// EnablePlugin turns a plugin on with the permissions the user approved.
func (a *App) EnablePlugin(id string, grant []string) (plugin.Info, error) {
	return a.plugins.Enable(id, grant)
}

// OpenPluginFolder opens the folder for the user's own plugins.
func (a *App) OpenPluginFolder() error {
	if err := os.MkdirAll(a.plugins.UserDir(), 0o755); err != nil {
		return err
	}
	return osutil.OpenFolder(a.plugins.UserDir())
}

// PluginStorageGet returns a plugin's saved values as JSON text by key.
func (a *App) PluginStorageGet(id string) (map[string]json.RawMessage, error) {
	return a.plugins.StorageGet(id)
}

// PluginStorageSet saves one JSON value ("null" deletes it).
func (a *App) PluginStorageSet(id, key, valueJSON string) error {
	return a.plugins.StorageSet(id, key, json.RawMessage(valueJSON))
}

// PluginSaveFile lets the user save text a plugin produced (e.g. a script).
func (a *App) PluginSaveFile(id, name, content string) (string, error) {
	if err := a.plugins.CheckSave(id); err != nil {
		return "", err
	}
	p, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{Title: "Save file", DefaultFilename: name})
	if err != nil || p == "" {
		return "", err
	}
	return p, os.WriteFile(p, []byte(content), 0o644)
}

// --- local LLM ---

func (a *App) LLMSettings() llm.Settings { return a.llm.Settings() }

func (a *App) SetLLMSettings(s llm.Settings, apiKey string, clearKey bool) error {
	return a.llm.SetSettings(s, apiKey, clearKey)
}

func (a *App) LLMModels() ([]string, error) { return a.llm.Models(a.ctx) }

// LLMChat streams a reply as llm:chunk / llm:done events tagged reqID.
func (a *App) LLMChat(pluginID, reqID string, r llm.ChatRequest) error {
	if err := a.plugins.CheckLLM(pluginID); err != nil {
		return err
	}
	return a.llm.Chat(a.ctx, reqID, r)
}

func (a *App) LLMCancel(reqID string) { a.llm.Cancel(reqID) }

// --- devices ---

func (a *App) ListDevices() []device.Device { return a.devices.All() }

// --- modules ---

func (a *App) ListModules() []module.Info { return a.modules.List() }

func (a *App) SetModuleEnabled(id string, on bool) ([]module.Info, error) {
	if err := a.modules.SetEnabled(id, on); err != nil {
		return nil, err
	}
	a.mcp.NotifyToolsChanged()
	return a.modules.List(), nil
}

// --- ui preferences & backup ---

func (a *App) UISettings() config.UIConfig { return a.store.UI() }

func (a *App) SetUISettings(c config.UIConfig) error { return a.store.SetUI(c) }

func (a *App) BackupExportPick() (string, error) {
	name := "ternterm-backup-" + time.Now().Format("20060102") + ".json"
	p, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           "Export Ternterm settings & profiles",
		DefaultFilename: name,
		Filters:         []runtime.FileFilter{{DisplayName: "JSON (*.json)", Pattern: "*.json"}},
	})
	if err != nil || p == "" {
		return "", err
	}
	return p, a.backup.ExportToFile(p)
}

func (a *App) BackupImportPick(merge bool) (backup.Summary, error) {
	p, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title:   "Import Ternterm settings & profiles",
		Filters: []runtime.FileFilter{{DisplayName: "JSON (*.json)", Pattern: "*.json"}},
	})
	if err != nil || p == "" {
		return backup.Summary{}, err
	}
	return a.backup.ImportFromFile(p, merge)
}
