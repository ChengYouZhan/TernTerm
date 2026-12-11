package textfile

import (
	"encoding/base64"
	"net/http"
	"path"
	"strings"
)

// MaxPreviewSize is the largest binary/image file loaded into the built-in preview tab.
const MaxPreviewSize = 20 << 20

// BinaryFile holds a base64-encoded file for in-app preview (e.g. images).
type BinaryFile struct {
	Path string `json:"path"`
	MIME string `json:"mime"`
	Data string `json:"data"`
	Size int64  `json:"size"`
}

// EncodeBinary builds a BinaryFile with MIME type inferred from extension or bytes.
func EncodeBinary(p string, b []byte) BinaryFile {
	return BinaryFile{
		Path: p,
		MIME: detectMIME(p, b),
		Data: base64.StdEncoding.EncodeToString(b),
		Size: int64(len(b)),
	}
}

func detectMIME(p string, b []byte) string {
	ext := strings.ToLower(path.Ext(strings.ReplaceAll(p, "\\", "/")))
	switch ext {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".bmp":
		return "image/bmp"
	case ".ico":
		return "image/x-icon"
	case ".svg":
		return "image/svg+xml"
	}
	if len(b) > 0 {
		return http.DetectContentType(b)
	}
	return "application/octet-stream"
}
