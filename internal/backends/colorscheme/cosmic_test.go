package colorscheme_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"conf/internal/backends/colorscheme"
	"conf/internal/domain"
)

type cosmicTestRunner struct{}

func (cosmicTestRunner) Run(string, ...string) (string, error) { return "", errors.New("no portal") }
func (cosmicTestRunner) LookPath(name string) (string, error)  { return name, nil }

func TestCosmic(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	env := map[string]string{"HOME": home, "XDG_DATA_DIRS": t.TempDir(), "XDG_CURRENT_DESKTOP": "COSMIC"}
	f := colorscheme.CosmicFactoryWithEnv(cosmicTestRunner{}, func(k string) string { return env[k] }, func(time.Duration) {})
	if res := f.Probe(); !res.OK {
		t.Fatalf("Probe = %+v", res)
	}
	b, err := f.New()
	if err != nil {
		t.Fatal(err)
	}
	if st, err := b.GetColorScheme(); err != nil || st.Scheme != domain.ColorSchemeDark {
		t.Fatalf("default = %+v, %v", st, err)
	}
	st, err := b.SetColorScheme(domain.ColorSchemeLight)
	// The portal is missing, so exactly that warning is expected.
	if err != nil || st.Scheme != domain.ColorSchemeLight || len(st.Warnings) != 1 {
		t.Fatalf("Set light = %+v, %v", st, err)
	}
	if err := os.WriteFile(filepath.Join(home, ".config/cosmic/com.system76.CosmicTheme.Mode/v1/auto_switch"), []byte("true"), 0o644); err != nil {
		t.Fatal(err)
	}
	if st, err = b.SetColorScheme(domain.ColorSchemeDark); err != nil || st.Scheme != domain.ColorSchemeDark || len(st.Warnings) != 2 {
		t.Fatalf("Set dark = %+v, %v", st, err)
	}
	for _, pref := range []domain.ColorSchemePreference{domain.ColorSchemeDefault, "blue"} {
		if _, err := b.SetColorScheme(pref); err == nil {
			t.Errorf("Set %q succeeded", pref)
		}
	}
}
