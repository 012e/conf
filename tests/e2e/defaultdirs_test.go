//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"conf/internal/domain"
	"conf/tests/testkit"
)

func TestDefaultDirsXdgUserDirsBackend(t *testing.T) {
	t.Parallel()
	skipInVM(t)
	requireTool(t, "xdg-user-dir")
	requireTool(t, "xdg-user-dirs-update")
	_, base := testkit.IsolatedConfigOpts(t)
	home := t.TempDir()
	env := testkit.ExtendEnv(base, testkit.WithEnv("HOME", home))

	dlDir := filepath.Join(home, "xdg-dl")
	if err := os.MkdirAll(dlDir, 0o755); err != nil {
		t.Fatal(err)
	}

	testkit.MustRunConf(t, []string{"default-dirs", "--backend", "xdg-user-dirs", "set", "download", dlDir}, env...)

	xdgEnv := testkit.ExtendEnv(env, testkit.WithEnv("CONF_BACKENDS_DEFAULT_DIRS", "xdg-user-dirs"))
	got := testkit.MustJSON[domain.UserDir](t, testkit.MustRunConf(t, []string{"--json", "default-dirs", "get", "download"}, xdgEnv...).Stdout)
	if got.Path != dlDir || got.Source != "xdg-user-dir" {
		t.Fatalf("xdg-user-dirs get download = %+v, want path=%s source=xdg-user-dir", got, dlDir)
	}

	list := testkit.MustJSON[[]domain.UserDir](t, testkit.MustRunConf(t, []string{"--json", "default-dirs", "list"}, xdgEnv...).Stdout)
	if len(list) != 8 {
		t.Fatalf("expected 8 dirs from xdg-user-dirs list, got %d", len(list))
	}

	// unset requires DefaultDirsManager and fails cleanly with guidance.
	res := testkit.RunConf(t, []string{"default-dirs", "--backend", "xdg-user-dirs", "unset", "download"}, env...)
	if res.Code == 0 {
		t.Fatalf("expected unset on xdg-user-dirs backend to fail")
	}
	if !strings.Contains(res.Stderr, "user-dirs") {
		t.Errorf("expected stderr to mention user-dirs, got: %s", res.Stderr)
	}
}
