//go:build e2e

package e2e

import (
	"strconv"
	"testing"

	"conf/internal/domain"
	"conf/tests/testkit"
)

// TestDesktopCursor changes the cursor with conf's auto-detected backend in the real user
// session, then asks the desktop, not conf, what the cursor is.
func TestDesktopCursor(t *testing.T) {
	spec := requireLiveDesktop(t)
	read := spec.reader(t, setCursor)
	theme := spec.cursorTheme(t)

	orig := testkit.MustJSON[domain.CursorState](t, testkit.MustRunConf(t, []string{"--json", "personalization", "cursor", "get"}).Stdout)
	t.Cleanup(func() {
		if orig.Theme != "" {
			_ = testkit.RunConf(t, []string{
				"personalization", "cursor", "set", orig.Theme, "--force", "--size", strconv.Itoa(orig.Size),
			})
		}
	})

	size := 48
	if orig.Size == size {
		size = 32
	}
	testkit.MustRunConf(t, []string{"personalization", "cursor", "set", theme, "--size", strconv.Itoa(size)})
	waitDesktop(t, "cursor", read, equals(theme+" "+strconv.Itoa(size)))
}
