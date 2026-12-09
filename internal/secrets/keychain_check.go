package secrets

import "strings"

// parseDefaultKeychain extracts the path from the output of
// `security default-keychain -d user`, which prints it quoted and indented:
//
//	"/Users/me/Library/Keychains/login.keychain-db"
//
// It returns "" when the output holds no path.
func parseDefaultKeychain(out string) string {
	s := strings.TrimSpace(out)
	s = strings.Trim(s, `"`)
	if !strings.HasPrefix(s, "/") {
		return ""
	}
	return s
}
