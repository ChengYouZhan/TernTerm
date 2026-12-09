package sftpfs

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strconv"
	"strings"

	"ternterm/internal/textfile"
	"ternterm/internal/xfer"
)

// Editing files the SSH user can't write (/etc/...) through sudo.
//
// Safety of the password: it is only ever sent as sudo's stdin and never
// stored. The commands sudo runs never read their stdin (file contents go
// through a temp file), so when sudo doesn't ask (NOPASSWD rule, cached
// login) the unread password line can't end up in a file. Every call first
// tries `sudo -n` with no password at all; the UI asks for one only after
// ErrSudoPassword.

var (
	// ErrPermission prefixes "can't write/read as the SSH user" errors so
	// the editor can offer sudo.
	ErrPermission = errors.New("permission denied")
	// ErrSudoPassword: sudo needs a password and none was given.
	ErrSudoPassword = errors.New("sudo: password required")
	// ErrSudoWrongPassword: sudo refused the password.
	ErrSudoWrongPassword = errors.New("sudo: wrong password")
)

// Scripts run as `sudo sh -c <script> _ args...`. They print "size mtime"
// of the file first so the editor's change detection keeps working.
const (
	sudoReadScript = `stat -c '%s %Y' -- "$1" && exec cat -- "$1"`
	// $1 temp file, $2 target, $3 expected "size mtime" ("" = don't check).
	// Exit 3 = the file changed since it was loaded. `cat >` rewrites the
	// file in place, so owner and mode stay as they were.
	sudoWriteScript = `if [ -n "$3" ] && cur=$(stat -c '%s %Y' -- "$2" 2>/dev/null) && [ "$cur" != "$3" ]; then exit 3; fi
cat -- "$1" > "$2" && stat -c '%s %Y' -- "$2"`
)

// sudoCommand builds the remote command line. password == "" uses -n
// (never prompt); otherwise -S reads the password from stdin and -p ”
// keeps the prompt text out of stderr.
func sudoCommand(script string, password string, args ...string) string {
	flags := "-n"
	if password != "" {
		flags = "-S -p ''"
	}
	q := make([]string, len(args))
	for i, a := range args {
		q[i] = xfer.ShQuote(a)
	}
	return fmt.Sprintf("sudo %s -- sh -c %s _ %s", flags, xfer.ShQuote(script), strings.Join(q, " "))
}

// sudoError turns sudo's stderr into one of the errors above.
func sudoError(stderr string, err error) error {
	s := strings.ToLower(stderr)
	switch {
	case strings.Contains(s, "a password is required") || strings.Contains(s, "a terminal is required"):
		return ErrSudoPassword
	case strings.Contains(s, "incorrect password") || strings.Contains(s, "sorry, try again") ||
		strings.Contains(s, "no password was provided") || strings.Contains(s, "authentication failure"):
		return ErrSudoWrongPassword
	case strings.Contains(s, "not in the sudoers") || strings.Contains(s, "is not allowed to run sudo") ||
		strings.Contains(s, "may not run sudo"):
		return errors.New("sudo: this user is not allowed to use sudo")
	case strings.Contains(s, "command not found") && strings.Contains(s, "sudo"):
		return errors.New("sudo is not installed on the server")
	}
	if msg := strings.TrimSpace(stderr); msg != "" {
		return fmt.Errorf("sudo: %s", msg)
	}
	return fmt.Errorf("sudo: %w", err)
}

// sudoRun runs cmd (from sudoCommand) on the session's SSH connection.
func (m *Module) sudoRun(sessionID, cmd, password string) (stdout []byte, exit int, err error) {
	c, err := m.conn(sessionID)
	if err != nil {
		return nil, 0, err
	}
	s, err := c.ssh.NewSession()
	if err != nil {
		return nil, 0, err
	}
	defer s.Close()
	var out, errb bytes.Buffer
	s.Stdout, s.Stderr = &out, &errb
	if password != "" {
		s.Stdin = strings.NewReader(password + "\n")
	}
	runErr := s.Run(cmd)
	if runErr == nil {
		return out.Bytes(), 0, nil
	}
	var ee interface{ ExitStatus() int }
	if errors.As(runErr, &ee) {
		exit = ee.ExitStatus()
	}
	// Exit codes of our scripts are reported by the caller; sudo's own
	// failures (exit 1 with a message) become sudo errors.
	if exit == 3 {
		return out.Bytes(), exit, nil
	}
	return out.Bytes(), exit, sudoError(errb.String(), runErr)
}

// parseStat reads the "size mtime" line our scripts print first.
func parseStat(r *bufio.Reader) (size, mtime int64, err error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return 0, 0, errors.New("sudo: unexpected reply from the server")
	}
	f := strings.Fields(line)
	if len(f) != 2 {
		return 0, 0, fmt.Errorf("sudo: unexpected reply %q", strings.TrimSpace(line))
	}
	size, err1 := strconv.ParseInt(f[0], 10, 64)
	mtime, err2 := strconv.ParseInt(f[1], 10, 64)
	if err1 != nil || err2 != nil {
		return 0, 0, fmt.Errorf("sudo: unexpected reply %q", strings.TrimSpace(line))
	}
	return size, mtime, nil
}

// ReadTextSudo opens a file for the built-in editor as root.
func (m *Module) ReadTextSudo(sessionID, p, password string) (TextFile, error) {
	out, _, err := m.sudoRun(sessionID, sudoCommand(sudoReadScript, password, p), password)
	if err != nil {
		return TextFile{}, err
	}
	r := bufio.NewReader(bytes.NewReader(out))
	size, mtime, err := parseStat(r)
	if err != nil {
		return TextFile{}, err
	}
	if size > MaxEditSize {
		return TextFile{}, fmt.Errorf("file is %s, too large for the built-in editor (max %s)",
			textfile.Human(size), textfile.Human(MaxEditSize))
	}
	b, _ := io.ReadAll(r)
	return textfile.Decode(p, b, size, mtime)
}

// WriteTextSudo saves the editor's content as root (see the package note
// above for how the password is kept out of the file).
func (m *Module) WriteTextSudo(sessionID string, tf TextFile, force bool, password string) (TextFile, error) {
	c, err := m.client(sessionID)
	if err != nil {
		return tf, err
	}
	tmp, err := m.writeTemp(sessionID, textfile.Encode(tf))
	if err != nil {
		return tf, err
	}
	defer c.Remove(tmp)

	expect := ""
	if !force {
		expect = fmt.Sprintf("%d %d", tf.Size, tf.ModTime)
	}
	out, exit, err := m.sudoRun(sessionID, sudoCommand(sudoWriteScript, password, tmp, tf.Path, expect), password)
	if err != nil {
		return tf, err
	}
	if exit == 3 {
		return tf, ErrConflict
	}
	size, mtime, err := parseStat(bufio.NewReader(bytes.NewReader(out)))
	if err != nil {
		return tf, err
	}
	tf.Size, tf.ModTime = size, mtime
	return tf, nil
}

// writeTemp puts data in a new private (0600) file in /tmp, or in the home
// folder when /tmp isn't writable, and returns its path.
func (m *Module) writeTemp(sessionID string, data []byte) (string, error) {
	c, err := m.client(sessionID)
	if err != nil {
		return "", err
	}
	var rnd [8]byte
	rand.Read(rnd[:])
	name := ".ternterm-sudo-" + hex.EncodeToString(rnd[:])
	dirs := []string{m.sudoTmp}
	if home, err := c.Getwd(); err == nil {
		dirs = append(dirs, home)
	}
	var lastErr error
	for _, d := range dirs {
		p := path.Join(d, name)
		f, err := c.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
		if err != nil {
			lastErr = err
			continue
		}
		_ = f.Chmod(0o600)
		_, werr := f.Write(data)
		cerr := f.Close()
		if werr != nil || cerr != nil {
			c.Remove(p)
			return "", errors.Join(werr, cerr)
		}
		return p, nil
	}
	return "", fmt.Errorf("can't create a temp file for sudo: %w", lastErr)
}
