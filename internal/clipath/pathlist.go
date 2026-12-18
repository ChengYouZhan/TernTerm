package clipath

import (
	"os"
	"path/filepath"
	"strings"
)

// PATH list helpers. Windows compares case-insensitively, ignores trailing
// separators and expands %VAR% references (the registry value may hold
// REG_EXPAND_SZ entries such as %USERPROFILE%\bin).

func listSep(goos string) string {
	if goos == "windows" {
		return ";"
	}
	return ":"
}

func normEntry(e, goos string) string {
	e = strings.TrimSpace(e)
	if goos == "windows" {
		e = expandPercentVars(e)
		e = strings.ReplaceAll(e, "/", `\`)
		e = strings.TrimRight(e, `\`)
		return strings.ToLower(e)
	}
	return strings.TrimRight(filepath.Clean(e), "/")
}

// expandPercentVars expands %NAME% the way Windows does for REG_EXPAND_SZ;
// unknown names are left as they are.
func expandPercentVars(s string) string {
	var b strings.Builder
	for {
		i := strings.IndexByte(s, '%')
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		j := strings.IndexByte(s[i+1:], '%')
		if j < 0 {
			b.WriteString(s)
			return b.String()
		}
		name := s[i+1 : i+1+j]
		b.WriteString(s[:i])
		if v, ok := os.LookupEnv(name); ok && name != "" {
			b.WriteString(v)
		} else {
			b.WriteString(s[i : i+2+j])
		}
		s = s[i+2+j:]
	}
}

func containsEntry(list, dir, goos string) bool {
	want := normEntry(dir, goos)
	for _, e := range strings.Split(list, listSep(goos)) {
		if strings.TrimSpace(e) != "" && normEntry(e, goos) == want {
			return true
		}
	}
	return false
}

// addEntry appends dir to list, keeping every existing entry as written.
func addEntry(list, dir, goos string) string {
	sep := listSep(goos)
	list = strings.TrimRight(list, sep)
	if list == "" {
		return dir
	}
	return list + sep + dir
}

// removeEntry drops every entry equal to dir and keeps the rest as written.
func removeEntry(list, dir, goos string) string {
	sep := listSep(goos)
	want := normEntry(dir, goos)
	var keep []string
	for _, e := range strings.Split(list, sep) {
		if strings.TrimSpace(e) == "" || normEntry(e, goos) == want {
			continue
		}
		keep = append(keep, e)
	}
	return strings.Join(keep, sep)
}
