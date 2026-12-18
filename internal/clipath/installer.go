package clipath

import (
	"fmt"
	"runtime"
)

// RunInstallerCommand handles the hidden flags the Windows installer and
// uninstaller pass to ternterm.exe, so PATH editing uses the same tested Go
// code instead of NSIS string handling:
//
//	ternterm.exe --path-add <dir>      add <dir> to the user's PATH
//	ternterm.exe --path-remove <dir>   remove <dir>, and the PATH copy from Settings
//
// It reports whether args was such a command and the exit code to use.
func RunInstallerCommand(args []string) (handled bool, code int) {
	if len(args) != 2 || (args[0] != "--path-add" && args[0] != "--path-remove") {
		return false, 0
	}
	env := userPathEnv{}
	if !env.CanSet() {
		return true, 2
	}
	if err := editPath(env, args[0] == "--path-add", args[1], runtime.GOOS); err != nil {
		return true, 1
	}
	if args[0] == "--path-remove" {
		// Uninstalling also undoes Settings > "Add ternterm-cli to PATH".
		if _, err := New().Disable(); err != nil {
			return true, 1
		}
	}
	return true, 0
}

func editPath(env pathEnv, add bool, dir, goos string) error {
	if dir == "" {
		return fmt.Errorf("empty folder")
	}
	p, err := env.Get()
	if err != nil {
		return err
	}
	has := containsEntry(p, dir, goos)
	switch {
	case add && !has:
		return env.Set(addEntry(p, dir, goos))
	case !add && has:
		return env.Set(removeEntry(p, dir, goos))
	}
	return nil
}
