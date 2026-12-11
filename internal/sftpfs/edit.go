package sftpfs

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"ternterm/internal/textfile"
)

// MaxEditSize is the largest file the built-in editor opens.
const MaxEditSize = textfile.MaxEditSize

// ErrConflict means the remote file changed since it was opened.
var ErrConflict = textfile.ErrConflict

// TextFile is a remote text file opened in the built-in editor.
type TextFile = textfile.TextFile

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
			textfile.Human(st.Size()), textfile.Human(MaxEditSize))
	}
	f, err := c.Open(p)
	if err != nil {
		return TextFile{}, permErr(err, p)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, MaxEditSize+1))
	if err != nil {
		return TextFile{}, err
	}
	return textfile.Decode(p, b, st.Size(), st.ModTime().Unix())
}

// ReadBinary loads a remote file (e.g. an image) for the built-in preview tab.
func (m *Module) ReadBinary(sessionID, p string) (textfile.BinaryFile, error) {
	c, err := m.client(sessionID)
	if err != nil {
		return textfile.BinaryFile{}, err
	}
	st, err := c.Stat(p)
	if err != nil {
		return textfile.BinaryFile{}, err
	}
	if st.IsDir() {
		return textfile.BinaryFile{}, fmt.Errorf("%s is a folder", p)
	}
	if st.Size() > textfile.MaxPreviewSize {
		return textfile.BinaryFile{}, fmt.Errorf("file is %s, too large to preview (max %s)",
			textfile.Human(st.Size()), textfile.Human(textfile.MaxPreviewSize))
	}
	f, err := c.Open(p)
	if err != nil {
		return textfile.BinaryFile{}, permErr(err, p)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, textfile.MaxPreviewSize+1))
	if err != nil {
		return textfile.BinaryFile{}, err
	}
	return textfile.EncodeBinary(p, b), nil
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
	data := textfile.Encode(tf)
	f, err := c.OpenFile(tf.Path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return tf, permErr(err, tf.Path)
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

// permErr marks "not allowed as this user" so the editor can offer sudo
// (the message starts with "permission denied").
func permErr(err error, p string) error {
	// Servers on Windows send a generic failure with "Access is denied".
	msg := strings.ToLower(err.Error())
	if errors.Is(err, os.ErrPermission) || strings.Contains(msg, "permission denied") || strings.Contains(msg, "access is denied") {
		return fmt.Errorf("%w: %s", ErrPermission, p)
	}
	return err
}
