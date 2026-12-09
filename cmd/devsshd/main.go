// Command devsshd runs a throwaway local SSH + SFTP server for trying out
// Ternterm without a real Linux machine:
//
//	go run ./cmd/devsshd                 # 127.0.0.1:2222, user dev / password dev
//	go run ./cmd/devsshd -root D:\tmp    # serve another folder over SFTP
//
// To try features that need a POSIX shell (the file panel's folder sync),
// use Git Bash and serve its install folder, so both see the same paths:
//
//	go run ./cmd/devsshd -addr 127.0.0.1:2223 -shell "C:\Program Files\Git\bin\bash.exe" -root "C:\Program Files\Git"
//
// With -shell, "exec" requests also run there (shell -c cmd), and a fake
// `sudo -n|-S` asks for the -pass password (it runs the command as you,
// it can't elevate) so the editor's sudo prompt can be tried.
//
// The shell is this computer's local shell; SFTP serves -root. It listens on
// localhost only. Its host key is kept in <UserConfigDir>/Ternterm/devsshd_ed25519
// so Ternterm only asks you to trust it once. Never expose it to a network.
package main

import (
	"bufio"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"flag"
	"io"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"

	pty "github.com/aymanbagabas/go-pty"
	"golang.org/x/crypto/ssh"

	"ternterm/internal/localshell"
	"ternterm/internal/testsshd"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:2222", "listen address (keep it on localhost)")
	user := flag.String("user", "dev", "user name")
	pass := flag.String("pass", "dev", "password")
	root := flag.String("root", filepath.Join(os.TempDir(), "ternterm-devsshd"), "folder served over SFTP")
	shell := flag.String("shell", "", "shell program for sessions and exec (default: the local shell)")
	flag.Parse()
	if *shell != "" {
		shellPath = *shell
	}

	if err := os.MkdirAll(*root, 0o755); err != nil {
		log.Fatal(err)
	}
	abs, _ := filepath.Abs(*root)
	key, err := loadHostKey()
	if err != nil {
		log.Fatalf("host key: %v", err)
	}
	srv, err := testsshd.Start(testsshd.Config{
		Addr: *addr, User: *user, Password: *pass, SFTPRoot: abs, Shell: localShell, HostKey: key, Exec: fakeSudo(*pass, execFunc(*shell)),
	})
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("dev SSH/SFTP server on %s  user=%s password=%s", srv.Addr(), *user, *pass)
	log.Printf("SFTP folder: %s", abs)
	log.Printf("host key %s", ssh.FingerprintSHA256(srv.HostKey))
	log.Print("Ctrl+C to stop")

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	<-stop
	srv.Close()
}

// loadHostKey reads the persisted host key, creating it on first run.
func loadHostKey() (ssh.Signer, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	p := filepath.Join(dir, "Ternterm", "devsshd_ed25519")
	if b, err := os.ReadFile(p); err == nil {
		return ssh.ParsePrivateKey(b)
	}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	blk, err := ssh.MarshalPrivateKey(priv, "ternterm devsshd")
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(p, pem.EncodeToMemory(blk), 0o600); err != nil {
		return nil, err
	}
	return ssh.NewSignerFromKey(priv)
}

var shellPath = localshell.DefaultShell()

// execFunc runs exec requests as `shell -c cmd` when a POSIX shell was given.
func execFunc(shell string) testsshd.ExecFunc {
	if shell == "" {
		return nil
	}
	return func(cmd string, stdin io.Reader, stdout, stderr io.Writer) int {
		c := exec.Command(shell, "-c", cmd)
		c.Stdin, c.Stdout, c.Stderr = stdin, stdout, stderr
		if err := c.Run(); err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				return ee.ExitCode()
			}
			io.WriteString(stderr, err.Error()+"\n")
			return 127
		}
		return 0
	}
}

// fakeSudo handles "sudo -n -- cmd" / "sudo -S -p ” -- cmd" like a sudo
// that always wants a password: -n fails, -S checks the first stdin line
// against password and then runs cmd (as the same user).
func fakeSudo(password string, next testsshd.ExecFunc) testsshd.ExecFunc {
	if next == nil {
		return nil
	}
	re := regexp.MustCompile(`(?s)^sudo (-n|-S -p '') -- (.*)$`)
	return func(cmd string, stdin io.Reader, stdout, stderr io.Writer) int {
		m := re.FindStringSubmatch(cmd)
		if m == nil {
			return next(cmd, stdin, stdout, stderr)
		}
		if m[1] == "-n" {
			io.WriteString(stderr, "sudo: a password is required\n")
			return 1
		}
		in := bufio.NewReader(stdin)
		line, _ := in.ReadString('\n')
		if strings.TrimRight(line, "\r\n") != password {
			io.WriteString(stderr, "Sorry, try again.\nsudo: 1 incorrect password attempt\n")
			return 1
		}
		// Git's sh wants C:/x, the SFTP side uses /C:/x.
		inner := regexp.MustCompile(`'/([A-Za-z]:/)`).ReplaceAllString(m[2], "'$1")
		return next(inner, in, stdout, stderr)
	}
}

// localShell attaches the SSH channel to a real local shell in a PTY.
func localShell(ch ssh.Channel, cols, rows int, resize <-chan [2]int) {
	defer ch.Close()
	p, err := pty.New()
	if err != nil {
		io.WriteString(ch, "pty: "+err.Error()+"\r\n")
		return
	}
	defer p.Close()
	p.Resize(cols, rows)
	cmd := p.Command(shellPath)
	if err := cmd.Start(); err != nil {
		io.WriteString(ch, "shell: "+err.Error()+"\r\n")
		return
	}
	go io.Copy(p, ch)
	go io.Copy(ch, p)
	go func() {
		for sz := range resize {
			p.Resize(sz[0], sz[1])
		}
	}()
	code := uint32(0)
	if err := cmd.Wait(); err != nil {
		code = 1
	}
	ch.SendRequest("exit-status", false, ssh.Marshal(struct{ C uint32 }{code}))
}
