package paths

import "testing"

func TestTildeShortensOnlyTheHomeFolder(t *testing.T) {
	for _, c := range []struct{ home, in, want string }{
		{"/Users/me", "/Users/me/code/app", "~/code/app"},
		{"/Users/me", "/tmp/x", "/tmp/x"},
		{"", "/Users/me/code", "/Users/me/code"},
	} {
		if got := Tilde(c.home, c.in); got != c.want {
			t.Errorf("Tilde(%q, %q) = %q, want %q", c.home, c.in, got, c.want)
		}
	}
}
