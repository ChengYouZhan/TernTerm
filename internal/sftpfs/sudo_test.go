package sftpfs

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// fakeSudo answers `sudo -n|-S -p ” -- <cmd>` like the real one: a
// password is needed unless noPasswd, -S reads it as the first stdin line,
// and whatever stdin is left goes to the command, which runs in a real sh.
type fakeSudo struct {
	password string
	noPasswd bool
	ran      []string
}

var sudoPrefix = regexp.MustCompile(`(?s)^sudo (-n|-S -p '') -- (.*)$`)

// winPaths turns the server's "/C:/x" paths into "C:/x", which Git's sh on
// Windows understands.
var winPaths = regexp.MustCompile(`'/([A-Za-z]:/)`)

func (f *fakeSudo) Run(cmd string, stdin io.Reader, stdout, stderr io.Writer) int {
	f.ran = append(f.ran, cmd)
	m := sudoPrefix.FindStringSubmatch(cmd)
	if m == nil {
		fmt.Fprintln(stderr, "sh: unknown command:", cmd)
		return 127
	}
	in := bufio.NewReader(stdin)
	if !f.noPasswd {
		if m[1] == "-n" {
			fmt.Fprintln(stderr, "sudo: a password is required")
			return 1
		}
		line, _ := in.ReadString('\n')
		if strings.TrimSuffix(line, "\n") != f.password {
			fmt.Fprintln(stderr, "Sorry, try again.\nsudo: no password was provided\nsudo: 1 incorrect password attempt")
			return 1
		}
	}
	inner := m[2]
	if runtime.GOOS == "windows" {
		inner = winPaths.ReplaceAllString(inner, "'$1")
	}
	c := exec.Command("sh", "-c", inner)
	c.Stdin, c.Stdout, c.Stderr = in, stdout, stderr
	if err := c.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return ee.ExitCode()
		}
		fmt.Fprintln(stderr, err)
		return 127
	}
	return 0
}

func setupSudo(t *testing.T, f *fakeSudo) (*Module, string, string) {
	t.Helper()
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("needs a POSIX sh (on Windows: Git's usr\\bin on PATH)")
	}
	m, _, root := setupExec(t, f.Run)
	home, err := m.Home("s1")
	if err != nil {
		t.Fatal(err)
	}
	m.sudoTmp = home
	return m, root, home
}

func TestSudoReadAndWrite(t *testing.T) {
	f := &fakeSudo{password: "s3cret"}
	m, root, home := setupSudo(t, f)
	os.WriteFile(filepath.Join(root, "hosts"), []byte("127.0.0.1 localhost\n"), 0o644)
	p := home + "/hosts"

	if _, err := m.ReadTextSudo("s1", p, ""); !errors.Is(err, ErrSudoPassword) {
		t.Fatalf("without a password: %v, want ErrSudoPassword", err)
	}
	if _, err := m.ReadTextSudo("s1", p, "wrong"); !errors.Is(err, ErrSudoWrongPassword) {
		t.Fatalf("wrong password: %v, want ErrSudoWrongPassword", err)
	}
	tf, err := m.ReadTextSudo("s1", p, "s3cret")
	if err != nil {
		t.Fatal(err)
	}
	if tf.Content != "127.0.0.1 localhost\n" || tf.Size != 20 {
		t.Fatalf("read %+v", tf)
	}

	tf.Content += "10.0.0.2 nas\n"
	tf, err = m.WriteTextSudo("s1", tf, false, "s3cret")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(root, "hosts"))
	if string(got) != "127.0.0.1 localhost\n10.0.0.2 nas\n" {
		t.Fatalf("file = %q", got)
	}
	if tf.Size != int64(len(got)) {
		t.Errorf("size after save = %d, want %d", tf.Size, len(got))
	}
	if strings.Contains(strings.Join(f.ran, "\n"), "s3cret") {
		t.Error("the password appeared on a command line")
	}
	assertNoTempLeft(t, root)
}

// With NOPASSWD (or a cached sudo login) sudo never reads stdin: the
// password line must not reach the file.
func TestSudoPasswordNeverWrittenWhenNotAsked(t *testing.T) {
	m, root, home := setupSudo(t, &fakeSudo{noPasswd: true})
	os.WriteFile(filepath.Join(root, "conf"), []byte("a=1\n"), 0o644)
	tf, err := m.ReadTextSudo("s1", home+"/conf", "typed-anyway")
	if err != nil {
		t.Fatal(err)
	}
	tf.Content = "a=2\n"
	if _, err := m.WriteTextSudo("s1", tf, false, "typed-anyway"); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(root, "conf"))
	if string(got) != "a=2\n" {
		t.Fatalf("file = %q, the password leaked into it?", got)
	}
}

func TestSudoWriteDetectsConflict(t *testing.T) {
	m, root, home := setupSudo(t, &fakeSudo{noPasswd: true})
	local := filepath.Join(root, "motd")
	os.WriteFile(local, []byte("hello\n"), 0o644)
	tf, err := m.ReadTextSudo("s1", home+"/motd", "")
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(local, []byte("changed by someone else\n"), 0o644)
	tf.Content = "mine\n"
	if _, err := m.WriteTextSudo("s1", tf, false, ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("got %v, want ErrConflict", err)
	}
	if _, err := m.WriteTextSudo("s1", tf, true, ""); err != nil {
		t.Fatalf("force: %v", err)
	}
	if got, _ := os.ReadFile(local); string(got) != "mine\n" {
		t.Fatalf("file = %q", got)
	}
	assertNoTempLeft(t, root)
}

func assertNoTempLeft(t *testing.T, root string) {
	t.Helper()
	left, _ := filepath.Glob(filepath.Join(root, ".ternterm-sudo-*"))
	if len(left) > 0 {
		t.Errorf("temp files left behind: %v", left)
	}
}

// The plain editor marks permission errors so the UI can offer sudo.
func TestWriteTextPermissionDenied(t *testing.T) {
	m, _, root := setup(t)
	home, _ := m.Home("s1")
	p := filepath.Join(root, "ro.conf")
	os.WriteFile(p, []byte("x\n"), 0o444)
	t.Cleanup(func() { os.Chmod(p, 0o644) })
	if f, err := os.OpenFile(p, os.O_WRONLY, 0); err == nil {
		f.Close()
		t.Skip("running as a user who can write read-only files (root?)")
	}
	tf, err := m.ReadText("s1", home+"/ro.conf")
	if err != nil {
		t.Fatal(err)
	}
	tf.Content = "y\n"
	_, err = m.WriteText("s1", tf, false)
	if !errors.Is(err, ErrPermission) || !strings.HasPrefix(err.Error(), "permission denied") {
		t.Fatalf("got %v, want a permission denied error", err)
	}
}

func TestSudoErrorMessages(t *testing.T) {
	for stderr, want := range map[string]error{
		"sudo: a password is required\n":                          ErrSudoPassword,
		"Sorry, try again.\nsudo: 1 incorrect password attempt\n": ErrSudoWrongPassword,
	} {
		if got := sudoError(stderr, errors.New("exit 1")); !errors.Is(got, want) {
			t.Errorf("%q -> %v, want %v", stderr, got, want)
		}
	}
	if got := sudoError("u is not in the sudoers file.\n", nil); !strings.Contains(got.Error(), "not allowed") {
		t.Errorf("sudoers: %v", got)
	}
}
