// Package fakesh is a test helper: it answers the handful of POSIX shell
// commands Ternterm sends to remote machines (tool probe, du, tar, rm,
// mkdir, mv) against a local folder, the way a Linux/Android shell would.
// Only tests import it.
package fakesh

import (
	"archive/tar"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"ternterm/internal/xfer"
)

// Shell runs commands; Local maps a remote path to a local one.
type Shell struct {
	Local func(remote string) string
	// Tools lists the commands the probe reports (default: tar rm du).
	Tools []string
	// Hostname is what "hostname" prints (default "fakehost").
	Hostname string

	mu   sync.Mutex
	cmds []string
}

// Ran reports whether a command starting with prefix was run.
func (s *Shell) Ran(prefix string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.cmds {
		if strings.HasPrefix(c, prefix) {
			return true
		}
	}
	return false
}

// Run executes cmd and returns its exit status.
func (s *Shell) Run(cmd string, stdin io.Reader, stdout, stderr io.Writer) int {
	s.mu.Lock()
	s.cmds = append(s.cmds, cmd)
	s.mu.Unlock()
	if strings.Contains(cmd, "command -v") {
		tools := s.Tools
		if tools == nil {
			tools = []string{"tar", "rm", "du"}
		}
		for _, t := range tools {
			if strings.Contains(cmd, " "+t+" ") || strings.Contains(cmd, " "+t+";") {
				fmt.Fprintf(stdout, "has:%s\n", t)
			}
		}
		return 0
	}
	if strings.HasPrefix(cmd, "hostname") {
		h := s.Hostname
		if h == "" {
			h = "fakehost"
		}
		fmt.Fprintln(stdout, h)
		return 0
	}
	a := Split(cmd)
	fail := func(err error) int {
		fmt.Fprintln(stderr, a[0]+":", err)
		return 1
	}
	switch {
	case len(a) == 3 && a[0] == "du" && a[1] == "-sk":
		fmt.Fprintf(stdout, "%d\t%s\n", (xfer.LocalSize(s.Local(a[2]))+1023)/1024, a[2])
	case len(a) == 3 && a[0] == "rm" && a[1] == "-rf":
		os.RemoveAll(s.Local(a[2]))
	case len(a) == 3 && a[0] == "mkdir" && a[1] == "-p":
		if err := os.MkdirAll(s.Local(a[2]), 0o755); err != nil {
			return fail(err)
		}
	case len(a) == 2 && a[0] == "mkdir":
		if err := os.Mkdir(s.Local(a[1]), 0o755); err != nil {
			return fail(err)
		}
	case len(a) == 3 && a[0] == "mv":
		if err := os.Rename(s.Local(a[1]), s.Local(a[2])); err != nil {
			return fail(err)
		}
	case len(a) == 6 && a[0] == "tar" && a[3] == "-cf" && a[4] == "-":
		if err := tarCreate(stdout, s.Local(a[2]), a[5]); err != nil {
			return fail(err)
		}
	case len(a) == 5 && a[0] == "tar" && a[3] == "-xf" && a[4] == "-":
		if _, err := xfer.ExtractTar(context.Background(), stdin, s.Local(a[2])); err != nil {
			return fail(err)
		}
	default:
		fmt.Fprintln(stderr, "sh: unknown command:", cmd)
		return 127
	}
	return 0
}

func tarCreate(w io.Writer, dir, name string) error {
	tw := tar.NewWriter(w)
	root := filepath.Join(dir, filepath.FromSlash(name))
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		fi, _ := d.Info()
		h, _ := tar.FileInfoHeader(fi, "")
		h.Name = filepath.ToSlash(rel)
		if d.IsDir() {
			h.Name += "/"
		}
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		if d.Type().IsRegular() {
			b, _ := os.ReadFile(p)
			tw.Write(b)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	// Real tar pads to a 10 KB record; clients must cope with the extra zeros.
	_, err = w.Write(make([]byte, 10240))
	return err
}

// Split splits a command line the way sh does for xfer.ShQuote's quoting.
func Split(s string) []string {
	var out []string
	var cur strings.Builder
	in, quoted := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case in && c == '\'':
			in = false
		case in:
			cur.WriteByte(c)
		case c == '\'':
			in, quoted = true, true
		case c == '\\' && i+1 < len(s):
			i++
			cur.WriteByte(s[i])
		case c == ' ':
			if cur.Len() > 0 || quoted {
				out = append(out, cur.String())
			}
			cur.Reset()
			quoted = false
		default:
			cur.WriteByte(c)
		}
	}
	if cur.Len() > 0 || quoted {
		out = append(out, cur.String())
	}
	return out
}
