package mcp

import (
	"testing"
)

// Discarding output is harmless; writing to any other device is not.
func TestDevNullRedirectIsNotSensitive(t *testing.T) {
	for cmd, want := range map[string]bool{
		`find . -name "config.yaml" 2>/dev/null`:  false,
		`make >/dev/null 2>/dev/null && echo ok`:  false,
		`sh -c "ls &>> /dev/null"`:                false,
		`echo hi >/dev/stderr`:                    false,
		`cat img > /dev/sda`:                      true,
		`cat img >/dev/null; cat img > /dev/sda1`: true,
		`cat img >/dev/null/../sda`:               true,
		`echo x >/dev/ttyUSB0`:                    true,
		`rm -rf app 2>/dev/null`:                  true,
	} {
		if got, reason := matchesSensitiveCommand(cmd, nil); got != want {
			t.Errorf("%s: sensitive = %v (%s), want %v", cmd, got, reason, want)
		}
	}
	if got, _ := matchesSensitiveCommand("ls 2>/dev/null", []string{"/dev/null"}); !got {
		t.Error("a user's own pattern must still match")
	}
}
