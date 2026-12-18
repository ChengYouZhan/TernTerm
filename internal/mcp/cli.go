package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"ternterm/internal/version"
)

// IsCLISubcommand reports whether arg should dispatch to the CLI client
// instead of launching the Ternterm GUI.
func IsCLISubcommand(arg string) bool {
	switch arg {
	case "exec", "job", "upload", "download", "ls", "read", "write", "rm",
		"discover", "open", "close", "send", "output",
		"help", "-h", "--help", "version", "--version":
		return true
	default:
		return false
	}
}

type cliClient struct {
	endpoint string
	token    string
	http     *http.Client

	// warn receives a one-time warning when the running Ternterm reports a
	// different version than this CLI (see checkServerVersion).
	warn       io.Writer
	versionHit bool
}

// serverVersionHeader carries the running Ternterm's version on /api/call
// responses, so the CLI can tell when it is a stale copy.
const serverVersionHeader = "X-Ternterm-Version"

// checkServerVersion warns once when the server's version differs from the
// CLI's own. Servers older than 1.5.0 send no header and are not checked.
func (c *cliClient) checkServerVersion(server string) {
	if c.versionHit || c.warn == nil || server == "" {
		return
	}
	c.versionHit = true
	own := version.Current().Version
	if strings.TrimPrefix(server, "v") == strings.TrimPrefix(own, "v") {
		return
	}
	fmt.Fprintf(c.warn, "warning: ternterm-cli %s does not match Ternterm %s; use the ternterm-cli next to the running ternterm executable\n", own, server)
}

func newCLIClient(configDir, urlOverride, tokenOverride string) (*cliClient, error) {
	if configDir == "" {
		configDir = os.Getenv("TERNTERM_CONFIG_DIR")
	}
	if configDir == "" {
		configDir = DefaultConfigDir()
	}
	endpoint := strings.TrimSpace(urlOverride)
	if endpoint == "" {
		endpoint = strings.TrimSpace(os.Getenv("TERNTERM_MCP_URL"))
	}
	token := strings.TrimSpace(tokenOverride)
	if token == "" {
		token = strings.TrimSpace(os.Getenv("TERNTERM_MCP_TOKEN"))
	}

	if endpoint == "" || token == "" {
		s, err := loadBridgeSettingsReadOnly(filepath.Join(configDir, "mcp.json"))
		if err != nil && endpoint == "" {
			return nil, fmt.Errorf("cannot read %s: %w (open Ternterm and enable MCP Server)", filepath.Join(configDir, "mcp.json"), err)
		}
		if endpoint == "" {
			port := s.Port
			if port <= 0 {
				port = DefaultPort
			}
			endpoint = fmt.Sprintf("http://127.0.0.1:%d", port)
		}
		if token == "" {
			token = s.Token
		}
	}

	endpoint = strings.TrimRight(endpoint, "/")
	endpoint = strings.TrimSuffix(endpoint, "/mcp")
	endpoint = strings.TrimSuffix(endpoint, "/api/call")

	return &cliClient{
		endpoint: endpoint + "/api/call",
		token:    token,
		http:     &http.Client{Timeout: 0}, // commands may wait for user approval or long exec
	}, nil
}

func loadBridgeSettingsReadOnly(path string) (Settings, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Settings{Port: DefaultPort}, err
	}
	var s Settings
	if err := json.Unmarshal(raw, &s); err != nil {
		return Settings{Port: DefaultPort}, err
	}
	if s.Port <= 0 || s.Port > 65535 {
		s.Port = DefaultPort
	}
	return s, nil
}

type cliCallResult struct {
	OK    bool            `json:"ok"`
	Text  string          `json:"text"`
	Data  json.RawMessage `json:"data"`
	Error string          `json:"error"`
}

func (c *cliClient) call(tool string, args map[string]any) (cliCallResult, error) {
	return c.callContext(context.Background(), tool, args)
}

func (c *cliClient) callContext(ctx context.Context, tool string, args map[string]any) (cliCallResult, error) {
	rawArgs, err := json.Marshal(args)
	if err != nil {
		return cliCallResult{}, err
	}
	body := marshalJSONNoEscape(apiCallRequest{
		Tool:      tool,
		Arguments: rawArgs,
		Client:    "ternterm-cli",
	}, false)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return cliCallResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return cliCallResult{}, fmt.Errorf("cannot reach Ternterm MCP server (%s): %w\nOpen Ternterm and enable the MCP Server module.", c.endpoint, err)
	}
	defer resp.Body.Close()
	c.checkServerVersion(resp.Header.Get(serverVersionHeader))
	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return cliCallResult{}, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return cliCallResult{}, errors.New("unauthorized: token mismatch with running Ternterm MCP server")
	}
	var out cliCallResult
	if err := json.Unmarshal(respBytes, &out); err != nil {
		return cliCallResult{}, fmt.Errorf("server returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}
	if !out.OK {
		msg := out.Error
		if msg == "" {
			msg = "command failed"
		}
		return out, errors.New(msg)
	}
	return out, nil
}

// RunCLI executes a ternterm CLI command against the running Ternterm MCP
// server and returns the process exit code.
func RunCLI(configDir string, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printCLIUsage(stdout)
		return 0
	}

	// Parse optional global flags before the subcommand.
	var urlFlag, tokenFlag, cfgFlag string
	var globalJSON bool
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		switch {
		case args[0] == "-h" || args[0] == "--help":
			printCLIUsage(stdout)
			return 0
		case args[0] == "--version":
			fmt.Fprintf(stdout, "ternterm %s\n", version.Current().Version)
			return 0
		case args[0] == "--json":
			globalJSON = true
			args = args[1:]
		case args[0] == "--url" && len(args) >= 2:
			urlFlag = args[1]
			args = args[2:]
		case args[0] == "--token" && len(args) >= 2:
			tokenFlag = args[1]
			args = args[2:]
		case args[0] == "--config-dir" && len(args) >= 2:
			cfgFlag = args[1]
			args = args[2:]
		default:
			fmt.Fprintf(stderr, "unknown flag: %s\n", args[0])
			return 2
		}
	}
	if len(args) == 0 {
		printCLIUsage(stdout)
		return 0
	}
	if cfgFlag != "" {
		configDir = cfgFlag
	}

	sub := args[0]
	rest := args[1:]

	switch sub {
	case "help":
		printCLIUsage(stdout)
		return 0
	case "version":
		fmt.Fprintf(stdout, "ternterm %s\n", version.Current().Version)
		return 0
	}

	client, err := newCLIClient(configDir, urlFlag, tokenFlag)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	client.warn = stderr

	switch sub {
	case "exec":
		return cliExec(client, rest, globalJSON, stdin, stdout, stderr)
	case "job":
		return cliJob(client, rest, globalJSON, stdout, stderr)
	case "upload":
		return cliTransfer(client, "upload", rest, globalJSON, stdout, stderr)
	case "download":
		return cliTransfer(client, "download", rest, globalJSON, stdout, stderr)
	case "ls":
		return cliLS(client, rest, globalJSON, stdout, stderr)
	case "read":
		return cliRead(client, rest, globalJSON, stdout, stderr)
	case "write":
		return cliWrite(client, rest, globalJSON, stdin, stdout, stderr)
	case "rm":
		return cliRM(client, rest, globalJSON, stdout, stderr)
	case "discover":
		return cliDiscover(client, rest, globalJSON, stdout, stderr)
	case "open":
		return cliOpen(client, rest, globalJSON, stdout, stderr)
	case "close":
		return cliClose(client, rest, globalJSON, stdout, stderr)
	case "send":
		return cliSend(client, rest, globalJSON, stdout, stderr)
	case "output":
		return cliOutput(client, rest, globalJSON, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "unknown subcommand %q (run 'ternterm help')\n", sub)
		return 2
	}
}

func printCLIUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: ternterm [global-flags] <command> [args...]

Commands:
  exec [-b] [--timeout MS] [--cwd DIR] [-f FILE | --stdin] [--raw-ansi] [--kill-on-timeout] <target> [command... | -]
      Run a command on 'local', 'adb:<serial>', a session ID, or a saved SSH
      profile name (auto-connects if not open). Writes raw stdout/stderr and
      exits with the remote exit code. Use -f FILE, --stdin, or '-' to pass a
      multi-line script without shell-quoting issues. If a sync command exceeds
      --timeout, it auto-detaches into a background job (exit 124) unless
      --kill-on-timeout is set. With -b, runs in background and prints jobId.

  job list [--all]
  job read <jobId> [--from-start] [--stdout-offset N] [--stderr-offset N] [--wait MS] [--raw-ansi]
  job wait <jobId> [--from-start] [--stdout-offset N] [--stderr-offset N] [--timeout MS] [--raw-ansi]
  job follow <jobId> [--from-start] [--raw-ansi]
  job kill <jobId>
      Inspect, wait for, or kill background exec jobs.

  upload <target> <localPath> <remotePath>
  download [--overwrite] <target> <remotePath> <localDir>
      Transfer files or folders with live progress in Ternterm. Use --overwrite
      on download to replace an existing file/folder instead of auto-renaming.

  ls [-l] <target> [path]
  read <target> <path>
  write <target> <path> [--content TEXT]   (reads stdin if --content omitted)
  rm <target> <path>
      Filesystem operations on 'local', 'adb:<serial>', or SSH profile/session.

  discover [all|sessions|profiles|devices]
  open <local|ssh|serial|adb> [target] [--baud N] [--host H] [--port N] [--user U] [--key PATH]
  close <target>
  send [--enter] [--hex] [--wait PATTERN] [--idle MS] [--timeout MS] <target> [text...]
  output [--lines N] [--since CURSOR] [--wait PATTERN] [--idle MS] [--timeout MS] <target>

Global flags:
  --json             Output structured JSON
  --url URL          Override MCP server URL (env: TERNTERM_MCP_URL)
  --token TOKEN      Override MCP bearer token (env: TERNTERM_MCP_TOKEN)
  --config-dir DIR   Override config directory (env: TERNTERM_CONFIG_DIR)

Note: for exec and send, ternterm flags must come before <target> (use -- after <target> to pass flags literally).

Exit codes:
  0..255  Remote command exit code
  1       CLI or server connection/API error
  2       Usage or flag error
  124     Command timed out or still running in background
  130     job follow interrupted with Ctrl+C (the job keeps running)
  137     Background job killed
`)
}

func newFlagSet(name string, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	return fs
}

// parseFlagsInterspersed parses flags even when they appear after positional
// arguments (e.g. `ternterm job read job1 --wait 2000`). Do not use for
// subcommands whose positional arguments may themselves contain flags (`exec`,
// `send`).
func parseFlagsInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		rest := fs.Args()
		if len(rest) == 0 {
			break
		}
		if rest[0] == "--" {
			pos = append(pos, rest[1:]...)
			break
		}
		pos = append(pos, rest[0])
		args = rest[1:]
	}
	return pos, nil
}

func printJSON(w io.Writer, raw json.RawMessage) {
	var buf bytes.Buffer
	if json.Indent(&buf, raw, "", "  ") == nil {
		_, _ = w.Write(buf.Bytes())
		_, _ = w.Write([]byte("\n"))
		return
	}
	_, _ = w.Write(raw)
	_, _ = w.Write([]byte("\n"))
}

// detectTrailingCLIFlags catches the common mistake of placing ternterm's own
// long flags after a quoted command/text (e.g. `exec local "echo hi" --timeout 5000`).
// A leading "--" after <target> disables the check and is stripped.
//
// The known flags come from fs itself (any long flag it defines), so a flag
// added to the subcommand is covered without updating a second list. The hint
// moves the flag *and its value* in front of the target, so the suggested
// command actually runs.
func detectTrailingCLIFlags(subcmd, target string, tokens []string, fs *flag.FlagSet) ([]string, string) {
	if len(tokens) > 0 && tokens[0] == "--" {
		return tokens[1:], ""
	}
	if len(tokens) < 2 || !strings.ContainsAny(tokens[0], " \t\r\n") {
		return tokens, ""
	}
	for i := 1; i < len(tokens); i++ {
		tok := tokens[i]
		if !strings.HasPrefix(tok, "--") {
			continue
		}
		name, _, hasValue := strings.Cut(strings.TrimPrefix(tok, "--"), "=")
		f := fs.Lookup(name)
		if len(name) < 2 || f == nil {
			continue
		}
		// A non-boolean flag written as "--timeout 5000" also owns the next token.
		end := i + 1
		if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); !hasValue && !(ok && bf.IsBoolFlag()) && end < len(tokens) {
			end++
		}
		flagPart := tokens[i:end]
		rest := append(append([]string{}, tokens[:i]...), tokens[end:]...)
		msg := fmt.Sprintf(
			"error: %q after the command is passed to the remote shell, not to ternterm.\n"+
				"Put ternterm flags before the target:  ternterm %s %s %s %s\n"+
				"Or use -- to send it literally:        ternterm %s %s -- %s",
			tok,
			subcmd, strings.Join(flagPart, " "), quoteHintArg(target), joinHintArgs(rest),
			subcmd, quoteHintArg(target), joinHintArgs(tokens),
		)
		return nil, msg
	}
	return tokens, ""
}

// quoteHintArg double-quotes an argument for display in a suggested command
// when it would otherwise split into several shell words.
func quoteHintArg(s string) string {
	if s == "" || strings.ContainsAny(s, " \t\r\n\"'") {
		return strconv.Quote(s)
	}
	return s
}

func joinHintArgs(args []string) string {
	out := make([]string, len(args))
	for i, a := range args {
		out[i] = quoteHintArg(a)
	}
	return strings.Join(out, " ")
}

func cliExec(c *cliClient, args []string, globalJSON bool, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := newFlagSet("exec", stderr)
	bg := fs.Bool("b", false, "run in background and print jobId")
	bgLong := fs.Bool("background", false, "run in background and print jobId")
	timeoutMs := fs.Int("timeout", 0, "timeout in milliseconds")
	maxBytes := fs.Int("max-bytes", 0, "max output bytes per stream")
	cwd := fs.String("cwd", "", "working directory (local only)")
	scriptFile := fs.String("f", "", "read command/script from local file")
	scriptFileLong := fs.String("file", "", "read command/script from local file")
	fromStdin := fs.Bool("stdin", false, "read command/script from stdin")
	keepCRLF := fs.Bool("keep-crlf", false, "keep CRLF line endings for -f/--stdin scripts")
	rawAnsi := fs.Bool("raw-ansi", false, "preserve raw ANSI escape sequences")
	killOnTimeout := fs.Bool("kill-on-timeout", false, "kill command on timeout instead of detaching")
	asJSON := fs.Bool("json", globalJSON, "output JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	pos := fs.Args()
	filePath := *scriptFile
	if filePath == "" {
		filePath = *scriptFileLong
	}
	if len(pos) < 1 {
		fmt.Fprintln(stderr, "usage: ternterm exec [-b] [--timeout MS] [-f FILE | --stdin] <target> [command... | -]")
		return 2
	}
	target := pos[0]
	restCmd := pos[1:]
	if len(restCmd) > 0 {
		var errMsg string
		restCmd, errMsg = detectTrailingCLIFlags("exec", target, restCmd, fs)
		if errMsg != "" {
			fmt.Fprintln(stderr, errMsg)
			return 2
		}
	}
	readStdin := *fromStdin || (len(restCmd) == 1 && restCmd[0] == "-")

	var command string
	switch {
	case filePath != "" && readStdin:
		fmt.Fprintln(stderr, "error: specify either -f/--file or --stdin/'-', not both")
		return 2
	case filePath != "":
		if len(restCmd) > 0 {
			fmt.Fprintln(stderr, "error: cannot pass both -f/--file and inline command arguments")
			return 2
		}
		b, err := os.ReadFile(filePath)
		if err != nil {
			fmt.Fprintf(stderr, "error: read script file: %v\n", err)
			return 1
		}
		command = string(b)
		if !isLocalTarget(target) && !*keepCRLF {
			command = strings.ReplaceAll(command, "\r\n", "\n")
		}
	case readStdin:
		if *fromStdin && len(restCmd) > 0 && !(len(restCmd) == 1 && restCmd[0] == "-") {
			fmt.Fprintln(stderr, "error: cannot pass both --stdin and inline command arguments")
			return 2
		}
		b, err := io.ReadAll(stdin)
		if err != nil {
			fmt.Fprintf(stderr, "error: read stdin: %v\n", err)
			return 1
		}
		command = string(b)
		if !isLocalTarget(target) && !*keepCRLF {
			command = strings.ReplaceAll(command, "\r\n", "\n")
		}
	default:
		if len(restCmd) < 1 {
			fmt.Fprintln(stderr, "usage: ternterm exec [-b] [--timeout MS] [-f FILE | --stdin] <target> [command... | -]")
			return 2
		}
		if err := checkMSYSCommandTokens(target, restCmd, stderr); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 2
		}
		command = joinCommandTokens(target, restCmd)
	}
	if strings.TrimSpace(command) == "" {
		fmt.Fprintln(stderr, "error: command is empty")
		return 2
	}
	isBg := *bg || *bgLong

	params := map[string]any{
		"target":  target,
		"command": command,
	}
	if isBg {
		params["background"] = true
	}
	if *timeoutMs > 0 {
		params["timeoutMs"] = *timeoutMs
	}
	if *maxBytes > 0 {
		params["maxBytes"] = *maxBytes
	}
	if *cwd != "" {
		if !isLocalTarget(target) {
			fmt.Fprintln(stderr, "error: --cwd is only supported for local target")
			return 2
		}
		params["cwd"] = absLocalPath(target, *cwd, false)
	} else if isLocalTarget(target) {
		if wd, err := os.Getwd(); err == nil && wd != "" {
			params["cwd"] = wd
		}
	}
	if *rawAnsi {
		params["rawAnsi"] = true
	}
	if *killOnTimeout {
		params["killOnTimeout"] = true
	}

	res, err := c.call("exec", params)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if isBg {
		if *asJSON {
			printJSON(stdout, res.Data)
			return 0
		}
		var data struct {
			JobID string `json:"jobId"`
		}
		if json.Unmarshal(res.Data, &data) == nil && data.JobID != "" {
			fmt.Fprintln(stdout, data.JobID)
			return 0
		}
		fmt.Fprintln(stdout, res.Text)
		return 0
	}

	var data struct {
		ExitCode         int    `json:"exitCode"`
		Stdout           string `json:"stdout"`
		Stderr           string `json:"stderr"`
		TimedOut         bool   `json:"timedOut"`
		Detached         bool   `json:"detached"`
		JobID            string `json:"jobId"`
		TimeoutClampedMs int    `json:"timeoutClampedMs"`
	}
	if err := json.Unmarshal(res.Data, &data); err != nil {
		if *asJSON {
			printJSON(stdout, res.Data)
		} else {
			fmt.Fprintln(stdout, res.Text)
		}
		return 0
	}
	if *asJSON {
		printJSON(stdout, res.Data)
		if data.Detached || data.TimedOut {
			return 124
		}
		return data.ExitCode
	}
	if data.TimeoutClampedMs > 0 {
		fmt.Fprintf(stderr, "ternterm: --timeout capped at %dms; use -b or 'job follow' for longer commands\n", data.TimeoutClampedMs)
	}
	if data.Stdout != "" {
		_, _ = io.WriteString(stdout, data.Stdout)
	}
	if data.Stderr != "" {
		_, _ = io.WriteString(stderr, data.Stderr)
	}
	if data.Detached && data.JobID != "" {
		fmt.Fprintf(stderr, "ternterm: command timed out; still running in background as jobId: %s (use 'job read/wait/kill %s')\n", data.JobID, data.JobID)
		return 124
	}
	if data.TimedOut {
		fmt.Fprintln(stderr, "ternterm: command timed out")
		return 124
	}
	return data.ExitCode
}

func cliJob(c *cliClient, args []string, globalJSON bool, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: ternterm job <list|read|wait|follow|kill> ...")
		return 2
	}
	action := args[0]
	rest := args[1:]

	switch action {
	case "list":
		fs := newFlagSet("job list", stderr)
		all := fs.Bool("all", false, "include in-flight sync exec jobs")
		asJSON := fs.Bool("json", globalJSON, "output JSON")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		params := map[string]any{"action": "list"}
		if *all {
			params["all"] = true
		}
		res, err := c.call("exec_job", params)
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		if *asJSON {
			printJSON(stdout, res.Data)
			return 0
		}
		fmt.Fprintln(stdout, res.Text)
		return 0

	case "read", "wait":
		fs := newFlagSet("job "+action, stderr)
		fromStart := fs.Bool("from-start", false, "read from byte 0 instead of resuming from last delivered offset")
		outOff := fs.Int("stdout-offset", 0, "stdout byte offset")
		errOff := fs.Int("stderr-offset", 0, "stderr byte offset")
		maxBytes := fs.Int("max-bytes", 0, "max bytes per stream")
		waitMs := fs.Int("wait", 0, "wait up to N ms (alias for --timeout)")
		timeoutMs := fs.Int("timeout", 0, "timeout in ms")
		rawAnsi := fs.Bool("raw-ansi", false, "preserve raw ANSI escape sequences")
		asJSON := fs.Bool("json", globalJSON, "output JSON")
		pos, err := parseFlagsInterspersed(fs, rest)
		if err != nil {
			return 2
		}
		if len(pos) < 1 {
			fmt.Fprintf(stderr, "usage: ternterm job %s <jobId> [flags]\n", action)
			return 2
		}
		explicitOutOff := false
		explicitErrOff := false
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "stdout-offset" {
				explicitOutOff = true
			}
			if f.Name == "stderr-offset" {
				explicitErrOff = true
			}
		})
		jobID := pos[0]
		params := map[string]any{
			"action": action,
			"jobId":  jobID,
		}
		if !*fromStart && !explicitOutOff && !explicitErrOff {
			params["fromLast"] = true
		}
		if *rawAnsi {
			params["rawAnsi"] = true
		}
		if *outOff > 0 {
			params["stdoutOffset"] = *outOff
		}
		if *errOff > 0 {
			params["stderrOffset"] = *errOff
		}
		if *maxBytes > 0 {
			params["maxBytes"] = *maxBytes
		}
		t := *timeoutMs
		if t == 0 {
			t = *waitMs
		}
		if t > 0 {
			params["timeoutMs"] = t
		}

		res, err := c.call("exec_job", params)
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		if action == "wait" {
			var data cliJobSnapshot
			if json.Unmarshal(res.Data, &data) == nil {
				if *asJSON {
					printJSON(stdout, res.Data)
				} else {
					data.write(stdout, stderr)
					if data.Done {
						// One response carries at most maxBytes per stream: keep
						// reading so a finished job's output is never cut short.
						if err := drainJobOutput(context.Background(), c, jobID, data, *maxBytes, *rawAnsi, stdout, stderr); err != nil {
							fmt.Fprintf(stderr, "error: %v\n", err)
							return 1
						}
					} else if data.hasMore() {
						fmt.Fprintf(stderr, "ternterm: job %s still running; more output buffered (run 'job read %s')\n", jobID, jobID)
					} else {
						fmt.Fprintf(stderr, "ternterm: job %s still running\n", jobID)
					}
					if data.Done && data.Error != "" {
						fmt.Fprintf(stderr, "ternterm: %s\n", data.Error)
					}
				}
				return data.exitCode()
			}
		}
		if *asJSON {
			printJSON(stdout, res.Data)
			return 0
		}
		fmt.Fprintln(stdout, res.Text)
		return 0

	case "follow":
		fs := newFlagSet("job follow", stderr)
		fromStart := fs.Bool("from-start", false, "stream from byte 0 instead of last delivered offset")
		rawAnsi := fs.Bool("raw-ansi", false, "preserve raw ANSI escape sequences")
		pos, err := parseFlagsInterspersed(fs, rest)
		if err != nil {
			return 2
		}
		if len(pos) < 1 {
			fmt.Fprintln(stderr, "usage: ternterm job follow <jobId> [--from-start] [--raw-ansi]")
			return 2
		}
		jobID := pos[0]
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		// The first read starts at the shared delivered offset (or byte 0 with
		// --from-start); later reads pass explicit offsets so another reader of
		// the same job cannot make this stream skip or repeat output.
		params := map[string]any{"action": "read", "jobId": jobID, "timeoutMs": 2000}
		if !*fromStart {
			params["fromLast"] = true
		}
		if *rawAnsi {
			params["rawAnsi"] = true
		}
		for {
			res, err := c.callContext(ctx, "exec_job", params)
			if err != nil {
				if ctx.Err() != nil {
					fmt.Fprintf(stderr, "\nternterm: stopped following; still running as %s\n", jobID)
					return 130
				}
				fmt.Fprintf(stderr, "error: %v\n", err)
				return 1
			}
			var data cliJobSnapshot
			if err := json.Unmarshal(res.Data, &data); err != nil {
				fmt.Fprintf(stderr, "error: invalid response: %v\n", err)
				return 1
			}
			data.write(stdout, stderr)
			if data.Done {
				if err := drainJobOutput(ctx, c, jobID, data, 0, *rawAnsi, stdout, stderr); err != nil {
					fmt.Fprintf(stderr, "error: %v\n", err)
					return 1
				}
				if data.Error != "" {
					fmt.Fprintf(stderr, "ternterm: %s\n", data.Error)
				}
				return data.exitCode()
			}
			delete(params, "fromLast")
			params["stdoutOffset"] = data.NextStdoutOffset
			params["stderrOffset"] = data.NextStderrOffset
		}

	case "kill":
		fs := newFlagSet("job kill", stderr)
		asJSON := fs.Bool("json", globalJSON, "output JSON")
		pos, err := parseFlagsInterspersed(fs, rest)
		if err != nil {
			return 2
		}
		if len(pos) < 1 {
			fmt.Fprintln(stderr, "usage: ternterm job kill <jobId>")
			return 2
		}
		res, err := c.call("exec_job", map[string]any{"action": "kill", "jobId": pos[0]})
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		if *asJSON {
			printJSON(stdout, res.Data)
			return 0
		}
		fmt.Fprintln(stdout, res.Text)
		return 0

	default:
		fmt.Fprintf(stderr, "unknown job action %q (expected list, read, wait, follow, or kill)\n", action)
		return 2
	}
}

// cliJobSnapshot is the subset of an exec_job read/wait response the CLI needs.
type cliJobSnapshot struct {
	Status           string `json:"status"`
	Done             bool   `json:"done"`
	ExitCode         int    `json:"exitCode"`
	Stdout           string `json:"stdout"`
	Stderr           string `json:"stderr"`
	Error            string `json:"error"`
	NextStdoutOffset int64  `json:"nextStdoutOffset"`
	NextStderrOffset int64  `json:"nextStderrOffset"`
	StdoutTotalBytes int64  `json:"stdoutTotalBytes"`
	StderrTotalBytes int64  `json:"stderrTotalBytes"`
}

func (s cliJobSnapshot) write(stdout, stderr io.Writer) {
	if s.Stdout != "" {
		_, _ = io.WriteString(stdout, s.Stdout)
	}
	if s.Stderr != "" {
		_, _ = io.WriteString(stderr, s.Stderr)
	}
}

// hasMore reports whether bytes past this response are already buffered.
func (s cliJobSnapshot) hasMore() bool {
	return s.NextStdoutOffset < s.StdoutTotalBytes || s.NextStderrOffset < s.StderrTotalBytes
}

// exitCode maps a job snapshot to the CLI exit-code contract.
func (s cliJobSnapshot) exitCode() int {
	switch {
	case !s.Done || s.Status == "timed_out":
		return 124
	case s.Status == "killed":
		return 137
	default:
		return s.ExitCode
	}
}

// drainJobOutput prints the rest of a finished job's buffered output, starting
// right after the snapshot last. It stops when a read makes no progress so a
// misbehaving server cannot make it spin forever.
func drainJobOutput(ctx context.Context, c *cliClient, jobID string, last cliJobSnapshot, maxBytes int, rawAnsi bool, stdout, stderr io.Writer) error {
	for last.hasMore() {
		params := map[string]any{
			"action":       "read",
			"jobId":        jobID,
			"stdoutOffset": last.NextStdoutOffset,
			"stderrOffset": last.NextStderrOffset,
		}
		if maxBytes > 0 {
			params["maxBytes"] = maxBytes
		}
		if rawAnsi {
			params["rawAnsi"] = true
		}
		res, err := c.callContext(ctx, "exec_job", params)
		if err != nil {
			return err
		}
		var next cliJobSnapshot
		if err := json.Unmarshal(res.Data, &next); err != nil {
			return fmt.Errorf("invalid response: %w", err)
		}
		next.write(stdout, stderr)
		if next.NextStdoutOffset <= last.NextStdoutOffset && next.NextStderrOffset <= last.NextStderrOffset {
			return nil
		}
		last = next
	}
	return nil
}

func isLocalTarget(target string) bool {
	return target == "local" || strings.HasPrefix(target, "local:")
}

// absLocalPath resolves relative paths against the caller's working directory
// when targeting the local filesystem. On Windows, "/" and "\" are preserved
// for drive-root listing when allowDriveRoot is true.
func absLocalPath(target, p string, allowDriveRoot bool) string {
	if !isLocalTarget(target) || p == "" {
		return p
	}
	if allowDriveRoot && runtime.GOOS == "windows" && (p == "/" || p == `\`) {
		return p
	}
	if !filepath.IsAbs(p) {
		if abs, err := filepath.Abs(p); err == nil {
			return abs
		}
	}
	return p
}

// joinCommandTokens joins multiple CLI command tokens while preserving
// quoting for any token that contains spaces or quotes. A single token is
// returned verbatim so pre-quoted shell commands pass through unchanged.
func joinCommandTokens(target string, tokens []string) string {
	if len(tokens) == 1 {
		return tokens[0]
	}
	winLocal := isLocalTarget(target) && runtime.GOOS == "windows"
	quoted := make([]string, len(tokens))
	for i, tok := range tokens {
		if strings.ContainsAny(tok, " \t\r\n'\"") {
			if winLocal {
				quoted[i] = "'" + strings.ReplaceAll(tok, "'", "''") + "'"
			} else {
				quoted[i] = "'" + strings.ReplaceAll(tok, "'", `'\''`) + "'"
			}
		} else {
			quoted[i] = tok
		}
	}
	return strings.Join(quoted, " ")
}

// msysPathPatterns are fragments that appear when Git Bash / MSYS2 rewrites a
// POSIX path into its default install location.
var msysPathPatterns = []string{
	"/program files/git/", "/program files (x86)/git/",
	"/git/usr/", "/git/tmp/", "/git/users/", "/git/home/", "/git/etc/", "/git/var/",
	"/msys64/", "/msys32/", "/mingw64/", "/mingw32/",
}

// msysRewriteRoots returns the Windows folders MSYS maps POSIX paths onto on
// this machine: the Git for Windows root (from EXEPATH, so non-default
// installs are caught too) and the temp folder that "/tmp" becomes. Paths are
// lower-case with forward slashes and no trailing slash.
func msysRewriteRoots() []string {
	norm := func(p string) string {
		return strings.TrimRight(strings.ToLower(strings.ReplaceAll(p, "\\", "/")), "/")
	}
	var roots []string
	if exe := os.Getenv("EXEPATH"); exe != "" {
		// Git Bash sets EXEPATH to <root>\bin; use the root itself.
		root := exe
		if strings.EqualFold(filepath.Base(exe), "bin") {
			root = filepath.Dir(exe)
		}
		roots = append(roots, norm(root))
	}
	if tmp := os.TempDir(); tmp != "" {
		roots = append(roots, norm(tmp))
	}
	return roots
}

// looksMSYSMangledPath reports whether s contains a Windows path that MSYS
// path conversion most likely produced from a POSIX path.
func looksMSYSMangledPath(s string) bool {
	norm := strings.ToLower(strings.ReplaceAll(s, "\\", "/"))
	for _, p := range msysPathPatterns {
		if strings.Contains(norm, p) {
			return true
		}
	}
	// A root counts only as a whole path segment: "/tmp" alone becomes the
	// bare temp folder with no trailing slash, which the patterns above miss.
	for _, root := range msysRewriteRoots() {
		if len(root) < 3 || root[1] != ':' {
			continue
		}
		for i := strings.Index(norm, root); i >= 0; {
			after := i + len(root)
			if after == len(norm) || norm[after] == '/' || norm[after] == ';' {
				return true
			}
			next := strings.Index(norm[after:], root)
			if next < 0 {
				break
			}
			i = after + next
		}
	}
	return false
}

// checkMSYSCommandTokens checks inline exec/send tokens when running under Git
// Bash / MSYS2 (MSYSTEM set). Remote targets fail fast with exit 2; local
// targets emit a warning to stderr since Windows paths may be intentional.
func checkMSYSCommandTokens(target string, tokens []string, stderr io.Writer) error {
	if os.Getenv("MSYSTEM") == "" {
		return nil
	}
	for _, tok := range tokens {
		if !looksMSYSMangledPath(tok) {
			continue
		}
		if isLocalTarget(target) {
			fmt.Fprintf(stderr, "warning: argument %q looks rewritten by Git Bash/MSYS2 path conversion; prefix with MSYS_NO_PATHCONV=1 or wrap the command in single quotes if unintended\n", tok)
			return nil
		}
		return fmt.Errorf("argument %q looks rewritten by Git Bash/MSYS2 path conversion; prefix with MSYS_NO_PATHCONV=1 or wrap the entire command in single quotes", tok)
	}
	return nil
}

// checkMSYSPathMangling detects remote POSIX paths that Git Bash / MSYS2 on
// Windows silently rewrote into Windows paths (e.g. "/Users/rd" ->
// "C:/Program Files/Git/Users/rd") and returns an actionable error instructing
// the caller to set MSYS_NO_PATHCONV=1.
func checkMSYSPathMangling(target, remotePath string) error {
	if target == "local" || strings.HasPrefix(target, "local:") {
		return nil
	}
	if len(remotePath) < 3 || remotePath[1] != ':' || (remotePath[2] != '/' && remotePath[2] != '\\') {
		return nil
	}
	drive := remotePath[0]
	if !((drive >= 'A' && drive <= 'Z') || (drive >= 'a' && drive <= 'z')) {
		return nil
	}
	looksMSYS := os.Getenv("MSYSTEM") != "" || looksMSYSMangledPath(remotePath)
	if !looksMSYS {
		return nil
	}
	return fmt.Errorf("remote path %q looks rewritten by Git Bash/MSYS2 path conversion; prefix the command with MSYS_NO_PATHCONV=1 (or export MSYS_NO_PATHCONV=1)", remotePath)
}

func cliTransfer(c *cliClient, direction string, args []string, globalJSON bool, stdout, stderr io.Writer) int {
	fs := newFlagSet(direction, stderr)
	overwrite := fs.Bool("overwrite", false, "overwrite existing destination file/folder on download")
	asJSON := fs.Bool("json", globalJSON, "output JSON")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		return 2
	}
	if len(pos) != 3 {
		if direction == "upload" {
			fmt.Fprintln(stderr, "usage: ternterm upload <target> <localPath> <remotePath>")
		} else {
			fmt.Fprintln(stderr, "usage: ternterm download [--overwrite] <target> <remotePath> <localDir>")
		}
		return 2
	}
	params := map[string]any{
		"fsId":      pos[0],
		"direction": direction,
	}
	if direction == "upload" {
		if err := checkMSYSPathMangling(pos[0], pos[2]); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 2
		}
		localPath := pos[1]
		if abs, err := filepath.Abs(localPath); err == nil {
			localPath = abs
		}
		params["localPath"] = localPath
		params["remotePath"] = pos[2]
	} else {
		if err := checkMSYSPathMangling(pos[0], pos[1]); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 2
		}
		localDir := pos[2]
		if abs, err := filepath.Abs(localDir); err == nil {
			localDir = abs
		}
		params["remotePath"] = pos[1]
		params["localPath"] = localDir
		if *overwrite {
			params["overwrite"] = true
		}
	}
	res, err := c.call("fs_transfer", params)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if *asJSON {
		printJSON(stdout, res.Data)
		return 0
	}
	fmt.Fprintln(stdout, res.Text)
	return 0
}

func cliLS(c *cliClient, args []string, globalJSON bool, stdout, stderr io.Writer) int {
	fs := newFlagSet("ls", stderr)
	long := fs.Bool("l", false, "long format (include permissions)")
	asJSON := fs.Bool("json", globalJSON, "output JSON")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		return 2
	}
	if len(pos) < 1 {
		fmt.Fprintln(stderr, "usage: ternterm ls [-l] <target> [path]")
		return 2
	}
	p := "."
	if len(pos) >= 2 {
		p = pos[1]
	}
	if err := checkMSYSPathMangling(pos[0], p); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 2
	}
	p = absLocalPath(pos[0], p, true)
	params := map[string]any{"fsId": pos[0], "action": "list", "path": p}
	if *long {
		params["long"] = true
	}
	res, err := c.call("fs_op", params)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if *asJSON {
		printJSON(stdout, res.Data)
		return 0
	}
	fmt.Fprintln(stdout, res.Text)
	return 0
}

func cliRead(c *cliClient, args []string, globalJSON bool, stdout, stderr io.Writer) int {
	fs := newFlagSet("read", stderr)
	asJSON := fs.Bool("json", globalJSON, "output JSON")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		return 2
	}
	if len(pos) != 2 {
		fmt.Fprintln(stderr, "usage: ternterm read <target> <path>")
		return 2
	}
	if err := checkMSYSPathMangling(pos[0], pos[1]); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 2
	}
	p := absLocalPath(pos[0], pos[1], false)
	res, err := c.call("fs_op", map[string]any{"fsId": pos[0], "action": "read", "path": p})
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if *asJSON {
		printJSON(stdout, res.Data)
		return 0
	}
	var tf struct {
		Content string `json:"content"`
	}
	if json.Unmarshal(res.Data, &tf) == nil {
		_, _ = io.WriteString(stdout, tf.Content)
		return 0
	}
	fmt.Fprintln(stdout, res.Text)
	return 0
}

func cliWrite(c *cliClient, args []string, globalJSON bool, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := newFlagSet("write", stderr)
	content := fs.String("content", "", "file content (reads stdin if omitted)")
	hasContent := false
	asJSON := fs.Bool("json", globalJSON, "output JSON")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		return 2
	}
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "content" {
			hasContent = true
		}
	})
	if len(pos) != 2 {
		fmt.Fprintln(stderr, "usage: ternterm write <target> <path> [--content TEXT]")
		return 2
	}
	if err := checkMSYSPathMangling(pos[0], pos[1]); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 2
	}
	body := *content
	if !hasContent {
		raw, err := io.ReadAll(stdin)
		if err != nil {
			fmt.Fprintf(stderr, "error reading stdin: %v\n", err)
			return 1
		}
		body = string(raw)
	}
	res, err := c.call("fs_op", map[string]any{"fsId": pos[0], "action": "write", "path": absLocalPath(pos[0], pos[1], false), "content": body})
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if *asJSON {
		printJSON(stdout, res.Data)
		return 0
	}
	fmt.Fprintln(stdout, res.Text)
	return 0
}

func cliRM(c *cliClient, args []string, globalJSON bool, stdout, stderr io.Writer) int {
	fs := newFlagSet("rm", stderr)
	asJSON := fs.Bool("json", globalJSON, "output JSON")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		return 2
	}
	if len(pos) != 2 {
		fmt.Fprintln(stderr, "usage: ternterm rm <target> <path>")
		return 2
	}
	if err := checkMSYSPathMangling(pos[0], pos[1]); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 2
	}
	res, err := c.call("fs_op", map[string]any{"fsId": pos[0], "action": "remove", "path": absLocalPath(pos[0], pos[1], false)})
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if *asJSON {
		printJSON(stdout, res.Data)
		return 0
	}
	fmt.Fprintln(stdout, res.Text)
	return 0
}

func cliDiscover(c *cliClient, args []string, globalJSON bool, stdout, stderr io.Writer) int {
	fs := newFlagSet("discover", stderr)
	asJSON := fs.Bool("json", globalJSON, "output JSON")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		return 2
	}
	scope := "all"
	if len(pos) >= 1 {
		scope = pos[0]
	}
	res, err := c.call("discover", map[string]any{"scope": scope})
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if *asJSON {
		printJSON(stdout, res.Data)
		return 0
	}
	fmt.Fprintln(stdout, res.Text)
	return 0
}

func cliOpen(c *cliClient, args []string, globalJSON bool, stdout, stderr io.Writer) int {
	fs := newFlagSet("open", stderr)
	baud := fs.Int("baud", 0, "serial baud rate")
	host := fs.String("host", "", "SSH host")
	port := fs.Int("port", 0, "SSH port")
	user := fs.String("user", "", "SSH user")
	key := fs.String("key", "", "SSH private key path")
	asJSON := fs.Bool("json", globalJSON, "output JSON")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		return 2
	}
	if len(pos) < 1 {
		fmt.Fprintln(stderr, "usage: ternterm open <local|ssh|serial|adb> [target] [flags]")
		return 2
	}
	params := map[string]any{"kind": pos[0]}
	if len(pos) >= 2 {
		params["target"] = pos[1]
	}
	if *baud > 0 {
		params["baud"] = *baud
	}
	if *host != "" {
		params["host"] = *host
	}
	if *port > 0 {
		params["sshPort"] = *port
	}
	if *user != "" {
		params["user"] = *user
	}
	if *key != "" {
		params["keyPath"] = *key
	}
	res, err := c.call("open_session", params)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if *asJSON {
		printJSON(stdout, res.Data)
		return 0
	}
	fmt.Fprintln(stdout, res.Text)
	return 0
}

func cliClose(c *cliClient, args []string, globalJSON bool, stdout, stderr io.Writer) int {
	fs := newFlagSet("close", stderr)
	asJSON := fs.Bool("json", globalJSON, "output JSON")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		return 2
	}
	if len(pos) != 1 {
		fmt.Fprintln(stderr, "usage: ternterm close <target>")
		return 2
	}
	res, err := c.call("close_session", map[string]any{"sessionId": pos[0]})
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if *asJSON {
		printJSON(stdout, res.Data)
		return 0
	}
	fmt.Fprintln(stdout, res.Text)
	return 0
}

func cliSend(c *cliClient, args []string, globalJSON bool, stdout, stderr io.Writer) int {
	fs := newFlagSet("send", stderr)
	enter := fs.Bool("enter", false, "press Enter after text")
	isHex := fs.Bool("hex", false, "send raw hex bytes")
	waitPat := fs.String("wait", "", "wait pattern after sending")
	idleMs := fs.Int("idle", 0, "wait until output stays idle for N ms")
	timeoutMs := fs.Int("timeout", 0, "wait timeout in ms")
	asJSON := fs.Bool("json", globalJSON, "output JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() < 1 {
		fmt.Fprintln(stderr, "usage: ternterm send [--enter] [--hex] [--wait PATTERN] [--idle MS] <target> [text...]")
		return 2
	}
	target := fs.Arg(0)
	restText, errMsg := detectTrailingCLIFlags("send", target, fs.Args()[1:], fs)
	if errMsg != "" {
		fmt.Fprintln(stderr, errMsg)
		return 2
	}
	if !*isHex {
		if err := checkMSYSCommandTokens(target, restText, stderr); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 2
		}
	}
	params := map[string]any{"sessionId": target}
	payload := strings.Join(restText, " ")
	if *isHex {
		params["hex"] = payload
	} else if payload != "" {
		params["text"] = payload
	}
	if *enter {
		params["enter"] = true
	}
	if *waitPat != "" {
		params["waitPattern"] = *waitPat
	}
	if *idleMs > 0 {
		params["idleMs"] = *idleMs
	}
	if *timeoutMs > 0 {
		params["timeoutMs"] = *timeoutMs
	}
	res, err := c.call("send_input", params)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if *asJSON {
		printJSON(stdout, res.Data)
		return 0
	}
	fmt.Fprintln(stdout, res.Text)
	return 0
}

func cliOutput(c *cliClient, args []string, globalJSON bool, stdout, stderr io.Writer) int {
	fs := newFlagSet("output", stderr)
	lines := fs.Int("lines", 50, "max lines")
	since := fs.Int64("since", -1, "since cursor")
	waitPat := fs.String("wait", "", "wait pattern")
	idleMs := fs.Int("idle", 0, "wait until output stays idle for N ms")
	timeoutMs := fs.Int("timeout", 0, "wait timeout in ms")
	asJSON := fs.Bool("json", globalJSON, "output JSON")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		return 2
	}
	if len(pos) != 1 {
		fmt.Fprintln(stderr, "usage: ternterm output [--lines N] [--since CURSOR] [--wait PATTERN] [--idle MS] <target>")
		return 2
	}
	params := map[string]any{
		"sessionId": pos[0],
		"lines":     *lines,
	}
	if *since >= 0 {
		params["sinceCursor"] = *since
	}
	if *waitPat != "" {
		params["waitPattern"] = *waitPat
	}
	if *idleMs > 0 {
		params["idleMs"] = *idleMs
	}
	if *timeoutMs > 0 {
		params["timeoutMs"] = *timeoutMs
	}
	res, err := c.call("read_output", params)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if *asJSON {
		printJSON(stdout, res.Data)
		return 0
	}
	fmt.Fprintln(stdout, res.Text)
	return 0
}
