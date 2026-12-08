// Package textfile holds the text handling shared by every built-in editor
// backend (SFTP, ADB): line-ending/BOM detection and the conflict error.
package textfile

import (
	"bytes"
	"errors"
	"fmt"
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

// Decode turns raw file bytes into a TextFile, refusing binary and non-UTF-8 data.
func Decode(p string, b []byte, size, mtime int64) (TextFile, error) {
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

// Encode turns the editor content back into the file's original format.
func Encode(tf TextFile) []byte {
	s := tf.Content
	if tf.CRLF {
		s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\n", "\r\n")
	}
	if tf.BOM {
		return append(append([]byte{}, utf8BOM...), s...)
	}
	return []byte(s)
}

// Human formats a byte count for messages.
func Human(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}
