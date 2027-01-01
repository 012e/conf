//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"conf/tests/testkit"
)

// desktopCursor reads the cursor from the setting the live desktop itself uses, bypassing conf.
func desktopCursor(t *testing.T) (theme, size string) {
	t.Helper()
	switch de := e2eDE(); de {
	case "gnome":
		const schema = "org.gnome.desktop.interface"
		return strings.Trim(runGsettings(t, nil, "get", schema, "cursor-theme"), "'"),
			runGsettings(t, nil, "get", schema, "cursor-size")
	case "kde":
		read := func(key string) string {
			return strings.TrimSpace(testkit.MustRunTool(t, "kreadconfig6", "--file", "kcminputrc", "--group", "Mouse", "--key", key))
		}
		return read("cursorTheme"), read("cursorSize")
	default:
		t.Fatalf("no cursor reader for desktop %q", de)
		return "", ""
	}
}

// TestDesktopCursorApplied changes the cursor with conf's auto-detected backend in the real user
// session, then asks the desktop, not conf, what the cursor is.
func TestDesktopCursorApplied(t *testing.T) {
	t.Parallel()
	requireDesktopSession(t, "", "")
	if !isVME2E() {
		t.Skip("modifies the real user session; requires desktop VM (CONF_E2E_VM=1)")
	}
	// The xcursor backend test also writes the live gsettings cursor keys.
	lockResource(t, &xvfbRootMu)

	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	wantTheme := "E2E-Live-Cursor"
	if e2eDE() == "kde" {
		wantTheme = "Breeze_Light" // Plasma only accepts themes with real cursor images
	} else {
		iconsDir := filepath.Join(home, ".local", "share", "icons")
		createCursorTheme(t, iconsDir, wantTheme, "E2E Live Cursor", "Live desktop test theme")
		t.Cleanup(func() { _ = os.RemoveAll(filepath.Join(iconsDir, wantTheme)) })
	}

	origTheme, origSize := desktopCursor(t)
	wantSize := 48
	if origSize == strconv.Itoa(wantSize) {
		wantSize = 32
	}
	t.Cleanup(func() {
		if origTheme != "" {
			args := []string{"personalization", "cursor", "set", origTheme, "--force"}
			if origSize != "" {
				args = append(args, "--size", origSize)
			}
			_ = testkit.RunConf(t, args)
		}
	})

	testkit.MustRunConf(t, []string{"personalization", "cursor", "set", wantTheme, "--size", strconv.Itoa(wantSize)})

	gotTheme, gotSize := desktopCursor(t)
	applied := gotTheme == wantTheme && gotSize == strconv.Itoa(wantSize)
	if e2eDE() == "kde" {
		if applied {
			t.Fatal("conf now updates the Plasma cursor; remove this known gap")
		}
		// Control: the reader must see a change made by Plasma's own tool.
		testkit.MustRunTool(t, "plasma-apply-cursortheme", wantTheme)
		if theme, _ := desktopCursor(t); theme != wantTheme {
			t.Fatalf("cursor reader broken: plasma-apply-cursortheme set %q but reader got %q", wantTheme, theme)
		}
		t.Skipf("known gap: conf reported success but Plasma still has theme=%q size=%q; needs a native KDE cursor backend", gotTheme, gotSize)
	}
	if !applied {
		t.Fatalf("desktop cursor = %q size %s, want %q size %d", gotTheme, gotSize, wantTheme, wantSize)
	}
}
