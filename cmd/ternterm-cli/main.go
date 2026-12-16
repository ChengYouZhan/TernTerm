// Command ternterm-cli is a lightweight console-subsystem CLI client for a
// running Ternterm instance's MCP server. On Windows, prefer this binary (or
// rename/alias it) for synchronous shell scripting since Wails builds
// ternterm.exe with the Windows GUI subsystem.
package main

import (
	"os"

	"ternterm/internal/mcp"
)

func main() {
	os.Exit(mcp.RunCLI(mcp.DefaultConfigDir(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
