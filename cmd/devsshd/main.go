// Command devsshd runs a throwaway local SSH + SFTP server for trying out
// FreeXtern without a real Linux machine:
//
//	go run ./cmd/devsshd                 # 127.0.0.1:2222, user dev / password dev
//	go run ./cmd/devsshd -root D:\tmp    # serve another folder over SFTP
//
// The shell is this computer's local shell; SFTP serves -root. It listens on
// localhost only. Its host key is kept in <UserConfigDir>/FreeXtern/devsshd_ed25519
// so FreeXtern only asks you to trust it once. Never expose it to a network.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"flag"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"

	pty "github.com/aymanbagabas/go-pty"
	"golang.org/x/crypto/ssh"

	"freextern/internal/localshell"
	"freextern/internal/testsshd"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:2222", "listen address (keep it on localhost)")
	user := flag.String("user", "dev", "user name")
	pass := flag.String("pass", "dev", "password")
	root := flag.String("root", filepath.Join(os.TempDir(), "freextern-devsshd"), "folder served over SFTP")
	flag.Parse()

	if err := os.MkdirAll(*root, 0o755); err != nil {
		log.Fatal(err)
	}
	abs, _ := filepath.Abs(*root)
	key, err := loadHostKey()
	if err != nil {
		log.Fatalf("host key: %v", err)
	}
	srv, err := testsshd.Start(testsshd.Config{
		Addr: *addr, User: *user, Password: *pass, SFTPRoot: abs, Shell: localShell, HostKey: key,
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
	p := filepath.Join(dir, "FreeXtern", "devsshd_ed25519")
	if b, err := os.ReadFile(p); err == nil {
		return ssh.ParsePrivateKey(b)
	}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	blk, err := ssh.MarshalPrivateKey(priv, "freextern devsshd")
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
	cmd := p.Command(localshell.DefaultShell())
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
