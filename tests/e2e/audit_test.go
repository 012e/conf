//go:build e2e

package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"conf/internal/audit"
)

func TestAuditLifecycleAndFiltering(t *testing.T) {
	t.Parallel()
	_, base := isolatedConfigOpts(t)
	home := t.TempDir()
	env := append(append([]envOption(nil), base...), withEnv("HOME", home))

	// audit path returns XDG_STATE_HOME/conf/audit.jsonl.
	pathRes := mustRunConf(t, []string{"--json", "audit", "path"}, env...)
	pathInfo := mustJSON[struct {
		Path    string `json:"path"`
		Enabled bool   `json:"enabled"`
	}](t, pathRes.Stdout)
	if !pathInfo.Enabled || !strings.HasSuffix(pathInfo.Path, filepath.Join("conf", "audit.jsonl")) {
		t.Fatalf("unexpected audit path info: %+v", pathInfo)
	}

	// Empty audit list returns [].
	emptyList := mustJSON[[]audit.Entry](t, mustRunConf(t, []string{"--json", "audit", "list"}, env...).Stdout)
	if len(emptyList) != 0 {
		t.Fatalf("expected 0 entries initially, got %d", len(emptyList))
	}

	dlDir := filepath.Join(home, "dl-audit")
	mustRunConf(t, []string{"default-dirs", "--backend", "user-dirs", "set", "download", dlDir, "--mkdir"}, env...)
	mustRunConf(t, []string{"default-dirs", "--backend", "user-dirs", "get", "download"}, env...)
	mustRunConf(t, []string{"default-dirs", "--backend", "user-dirs", "set", "documents", filepath.Join(home, "docs"), "--dry-run"}, env...)
	if r := runConf(t, []string{"default-dirs", "--backend", "user-dirs", "set", "unknown_dir", dlDir}, env...); r.Code != 1 {
		t.Fatalf("expected invalid dir key to exit 1, got %d", r.Code)
	}
	mustRunConf(t, []string{"default-dirs", "--backend", "user-dirs", "unset", "download"}, env...)

	// Default audit list has 3 mutating entries (set, failed set, unset), newest-first.
	entries := mustJSON[[]audit.Entry](t, mustRunConf(t, []string{"--json", "audit", "list"}, env...).Stdout)
	if len(entries) != 3 {
		t.Fatalf("expected 3 audit entries, got %d: %+v", len(entries), entries)
	}
	if entries[0].Command != "default-dirs unset" || entries[1].Status != "error" || entries[2].Command != "default-dirs set" {
		t.Fatalf("unexpected audit entries order/status: %+v", entries)
	}
	if entries[0].Domain != "default-dirs" || entries[0].Backend != "user-dirs" {
		t.Errorf("unexpected domain/backend on entry 0: %+v", entries[0])
	}

	// Filters: --status, --domain, --backend, --command, --limit, --oldest, --since.
	errEntries := mustJSON[[]audit.Entry](t, mustRunConf(t, []string{"--json", "audit", "list", "--status", "error", "--domain", "default-dirs"}, env...).Stdout)
	if len(errEntries) != 1 || errEntries[0].ExitCode != 1 {
		t.Fatalf("unexpected filtered error entries: %+v", errEntries)
	}

	limited := mustJSON[[]audit.Entry](t, mustRunConf(t, []string{"--json", "audit", "list", "--backend", "user-dirs", "--command", "dirs set", "--limit", "1", "--oldest", "--since", "1h"}, env...).Stdout)
	if len(limited) != 1 || limited[0].Command != "default-dirs set" {
		t.Fatalf("unexpected limited/oldest entries: %+v", limited)
	}

	// Text table output.
	tableOut := mustRunConf(t, []string{"--color=never", "audit", "list"}, env...).Stdout
	if !strings.Contains(tableOut, "COMMAND") || !strings.Contains(tableOut, "default-dirs unset") {
		t.Errorf("unexpected audit list table:\n%s", tableOut)
	}

	// Invalid filter flags exit 2.
	for _, bad := range [][]string{
		{"audit", "list", "--status", "bad"},
		{"audit", "list", "--limit", "-1"},
		{"audit", "list", "--since", "bogus"},
	} {
		if r := runConf(t, bad, env...); r.Code != 2 {
			t.Errorf("conf %v exited %d, want 2 (stderr: %s)", bad, r.Code, r.Stderr)
		}
	}

	// Clear removes all entries.
	clearRes := mustJSON[struct {
		Cleared int `json:"cleared"`
	}](t, mustRunConf(t, []string{"--json", "audit", "clear"}, env...).Stdout)
	if clearRes.Cleared != 3 {
		t.Fatalf("cleared = %d, want 3", clearRes.Cleared)
	}
	afterClear := mustJSON[[]audit.Entry](t, mustRunConf(t, []string{"--json", "audit", "list"}, env...).Stdout)
	if len(afterClear) != 0 {
		t.Fatalf("expected 0 entries after clear, got %d", len(afterClear))
	}
}

func TestAuditConfigAndEnvOverrides(t *testing.T) {
	t.Parallel()
	xdg, base := isolatedConfigOpts(t)
	home := t.TempDir()
	customLog := filepath.Join(t.TempDir(), "custom", "audit.jsonl")

	confDir := filepath.Join(xdg, "conf")
	if err := os.MkdirAll(confDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgTOML := fmt.Sprintf("[audit]\nenabled = true\npath = %q\ninclude_reads = true\nmax_entries = 3\n", customLog)
	if err := os.WriteFile(filepath.Join(confDir, "config.toml"), []byte(cfgTOML), 0o600); err != nil {
		t.Fatal(err)
	}

	env := append(append([]envOption(nil), base...), withEnv("HOME", home))

	// Run 5 commands: read-only + mutating; rotation keeps last 3.
	mustRunConf(t, []string{"default-dirs", "--backend", "user-dirs", "list"}, env...)
	mustRunConf(t, []string{"default-dirs", "--backend", "user-dirs", "get", "download"}, env...)
	mustRunConf(t, []string{"default-dirs", "--backend", "user-dirs", "set", "download", filepath.Join(home, "d1"), "--mkdir"}, env...)
	mustRunConf(t, []string{"default-dirs", "--backend", "user-dirs", "set", "documents", filepath.Join(home, "d2"), "--mkdir"}, env...)
	mustRunConf(t, []string{"default-dirs", "--backend", "user-dirs", "unset", "documents"}, env...)

	// Audit, help, and completion are never logged even with include_reads = true.
	mustRunConf(t, []string{"audit", "list"}, env...)
	mustRunConf(t, []string{"help"}, env...)
	mustRunConf(t, []string{"completion", "bash"}, env...)

	entries := mustJSON[[]audit.Entry](t, mustRunConf(t, []string{"--json", "audit", "list"}, env...).Stdout)
	if len(entries) != 3 {
		t.Fatalf("expected 3 rotated entries, got %d: %+v", len(entries), entries)
	}
	if entries[0].Command != "default-dirs unset" || entries[2].Command != "default-dirs set" {
		t.Fatalf("unexpected rotated entries: %+v", entries)
	}

	// CONF_AUDIT_ENABLED=false suppresses logging even for config init (which skips config.toml).
	envDisabled := append(append([]envOption(nil), env...), withEnv("CONF_AUDIT_ENABLED", "false"))
	cfg2 := filepath.Join(t.TempDir(), "c2.toml")
	mustRunConf(t, []string{"--config", cfg2, "config", "init"}, envDisabled...)

	afterInit := mustJSON[[]audit.Entry](t, mustRunConf(t, []string{"--json", "audit", "list"}, env...).Stdout)
	for _, e := range afterInit {
		if e.Command == "config init" {
			t.Fatalf("expected config init not logged when CONF_AUDIT_ENABLED=false")
		}
	}
}

func TestAuditUnwritablePathDoesNotBreakCommand(t *testing.T) {
	t.Parallel()
	_, base := isolatedConfigOpts(t)
	home := t.TempDir()
	blockingFile := filepath.Join(t.TempDir(), "file-not-dir")
	if err := os.WriteFile(blockingFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	env := append(append([]envOption(nil), base...),
		withEnv("HOME", home),
		withEnv("CONF_AUDIT_PATH", filepath.Join(blockingFile, "audit.jsonl")),
	)

	res := mustRunConf(t, []string{"--json", "default-dirs", "--backend", "user-dirs", "set", "download", filepath.Join(home, "dl"), "--mkdir"}, env...)
	var decoded map[string]any
	if err := json.Unmarshal([]byte(res.Stdout), &decoded); err != nil {
		t.Fatalf("expected clean JSON stdout despite unwritable audit path, got %q (%v)", res.Stdout, err)
	}
	if res.Stderr != "" {
		t.Errorf("expected empty stderr in --json mode, got %q", res.Stderr)
	}
}

func TestAuditConcurrentInvocations(t *testing.T) {
	t.Parallel()
	_, base := isolatedConfigOpts(t)
	home := t.TempDir()
	auditPath := filepath.Join(t.TempDir(), "concurrent-audit.jsonl")
	env := append(append([]envOption(nil), base...),
		withEnv("HOME", home),
		withEnv("CONF_AUDIT_PATH", auditPath),
		withEnv("CONF_AUDIT_MAX_ENTRIES", "100"),
	)

	const workers = 6
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			target := filepath.Join(home, fmt.Sprintf("dl-%d", idx))
			res := runConf(t, []string{"default-dirs", "--backend", "user-dirs", "set", "download", target, "--mkdir"}, env...)
			if res.Code != 0 {
				errs <- fmt.Errorf("worker %d exited %d: %s", idx, res.Code, res.Stderr)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	entries := mustJSON[[]audit.Entry](t, mustRunConf(t, []string{"--json", "audit", "list", "--limit", "0"}, env...).Stdout)
	if len(entries) != workers {
		t.Fatalf("expected %d concurrent audit entries, got %d", workers, len(entries))
	}
}
