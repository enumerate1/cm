// Package paths formats file paths for display. Data keeps absolute paths; only what is shown is
// shortened, so safety checks always see the real path.
package paths

import "strings"

// Tilde shows home as ~: /Users/me/code becomes ~/code.
func Tilde(home, p string) string {
	if home != "" && strings.HasPrefix(p, home) {
		return "~" + p[len(home):]
	}
	return p
}
