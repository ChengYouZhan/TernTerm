//go:build !windows

package localshell

// listRootEntries is only used on Windows; on Unix "/" is a normal directory.
func listRootEntries() ([]Entry, error) {
	return nil, nil
}
