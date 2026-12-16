//go:build !windows

package mcp

// AttachParentConsole is a no-op outside Windows.
func AttachParentConsole() {}
