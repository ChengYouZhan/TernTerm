package sftpfs

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"
)

// MaxEditSize is the largest file the built-in editor opens.
const MaxEditSize = 5 << 20

// ErrConflict means the remote file changed since it was opened.
var ErrConflict = errors.New("conflict: the file changed on the server since you opened it")

// TextFile is a remote text file opened in the built-in editor.
//
// Content always uses "\n" line endings; CRLF and BOM record what the file
// had so saving writes it back the same way.
type TextFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
	CRLF    bool   `json:"crlf"`
	BOM     bool   `json:"bom"`
	// Size and ModTime are the server's values when loaded/saved; used to
	// detect someone else changing the file in between.
	Size    int64 `json:"size"`
	ModTime int64 `json:"modTime"`
}

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// ReadText loads a remote file for the built-in editor. Binary, non-UTF-8 or
// very large files are refused with an error that suggests the external editor.
func (m *Module) ReadText(sessionID, p string) (TextFile, error) {
	c, err := m.client(sessionID)
	if err != nil {
		return TextFile{}, err
	}
	st, err := c.Stat(p)
	if err != nil {
		return TextFile{}, err
	}
	if st.IsDir() {
		return TextFile{}, fmt.Errorf("%s is a folder", p)
	}
	if st.Size() > MaxEditSize {
		return TextFile{}, fmt.Errorf("file is %s, too large for the built-in editor (max %s): use \"Edit in external app\"",
			human(st.Size()), human(MaxEditSize))
	}
	f, err := c.Open(p)
	if err != nil {
		return TextFile{}, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, MaxEditSize+1))
	if err != nil {
		return TextFile{}, err
	}
	return decodeText(p, b, st.Size(), st.ModTime().Unix())
}

func decodeText(p string, b []byte, size, mtime int64) (TextFile, error) {
	head := b
	if len(head) > 8000 {
		head = head[:8000]
	}
	if bytes.IndexByte(head, 0) >= 0 {
		return TextFile{}, errors.New("this looks like a binary file: use \"Edit in external app\" or download it")
	}
	tf := TextFile{Path: p, Size: size, ModTime: mtime}
	if bytes.HasPrefix(b, utf8BOM) {
		tf.BOM = true
		b = b[len(utf8BOM):]
	}
	if !utf8.Valid(b) {
		return TextFile{}, errors.New("file is not UTF-8 text (maybe Big5/GBK): use \"Edit in external app\"")
	}
	s := string(b)
	if strings.Contains(s, "\r\n") {
		tf.CRLF = true
		s = strings.ReplaceAll(s, "\r\n", "\n")
	}
	tf.Content = s
	return tf, nil
}

func encodeText(tf TextFile) []byte {
	s := tf.Content
	if tf.CRLF {
		s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\n", "\r\n")
	}
	if tf.BOM {
		return append(append([]byte{}, utf8BOM...), s...)
	}
	return []byte(s)
}

// WriteText saves the editor's content. Unless force is set it first checks
// that the server copy is still the one that was loaded (ErrConflict).
//
// The file is rewritten in place (not write-temp-then-rename) so its owner,
// permissions and hard links stay as they were — important for config files
// on embedded devices.
func (m *Module) WriteText(sessionID string, tf TextFile, force bool) (TextFile, error) {
	c, err := m.client(sessionID)
	if err != nil {
		return tf, err
	}
	if !force {
		st, err := c.Stat(tf.Path)
		switch {
		case errors.Is(err, os.ErrNotExist):
			// Deleted meanwhile: saving recreates it, the user asked for that.
		case err != nil:
			return tf, err
		case st.Size() != tf.Size || st.ModTime().Unix() != tf.ModTime:
			return tf, ErrConflict
		}
	}
	data := encodeText(tf)
	f, err := c.OpenFile(tf.Path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return tf, err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return tf, err
	}
	if err := f.Close(); err != nil {
		return tf, err
	}
	st, err := c.Stat(tf.Path)
	if err != nil {
		return tf, err
	}
	tf.Size, tf.ModTime = st.Size(), st.ModTime().Unix()
	return tf, nil
}

func human(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}
