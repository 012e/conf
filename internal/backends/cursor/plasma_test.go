package cursor

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"conf/internal/domain"
	"conf/internal/registry"
)

// fakePlasma emulates the KConfig tools, plasma-apply-cursortheme and busctl.
type fakePlasma struct {
	missing   string
	store     map[string]string
	applyErr  error
	emitErr   error
	help      string // plasma-apply-cursortheme --help
	ignore    bool   // writes succeed without changing anything
	mutations []string
}

func (f *fakePlasma) LookPath(name string) (string, error) {
	if name == f.missing {
		return "", errors.New("not found")
	}
	return "/usr/bin/" + name, nil
}

func (f *fakePlasma) Run(name string, args ...string) (string, error) {
	value := func(flag string) string { return args[slices.Index(args, flag)+1] }
	switch name {
	case "kreadconfig5", "kreadconfig6":
		if v, ok := f.store[value("--key")]; ok {
			return v + "\n", nil
		}
		return value("--default") + "\n", nil
	case "kwriteconfig5", "kwriteconfig6":
		f.mutations = append(f.mutations, value("--key")+"="+args[len(args)-1])
		if !f.ignore {
			f.store[value("--key")] = args[len(args)-1]
		}
		return "", nil
	case "plasma-apply-cursortheme":
		if args[0] == "--help" {
			return f.help, nil
		}
		f.mutations = append(f.mutations, "apply "+strings.Join(args, " "))
		if f.applyErr == nil && !f.ignore {
			f.store["cursorTheme"] = args[len(args)-1]
		}
		return "", f.applyErr
	case "busctl":
		f.mutations = append(f.mutations, "emit")
		return "", f.emitErr
	}
	return "", fmt.Errorf("unexpected command: %s %v", name, args)
}

func plasmaEnv(version string) func(string) string {
	return func(k string) string {
		return map[string]string{"XDG_CURRENT_DESKTOP": "KDE", "KDE_SESSION_VERSION": version}[k]
	}
}

func TestPlasmaProbe(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		version, missing string
		want             registry.FailKind
	}{
		"plasma 6":        {"6", "", ""},
		"plasma 5":        {"5", "", ""},
		"plasma 5 tools":  {"5", "kwriteconfig5", registry.KindMissing},
		"plasma 4":        {"4", "", registry.KindNotApplicable},
		"no kconfig":      {"6", "kwriteconfig6", registry.KindMissing},
		"no apply tool":   {"6", "plasma-apply-cursortheme", registry.KindMissing},
		"no busctl":       {"6", "busctl", registry.KindMissing},
		"unknown version": {"", "", ""},
	} {
		res := PlasmaFactoryWithEnv(&fakePlasma{missing: tc.missing}, plasmaEnv(tc.version), nil).Probe()
		if res.OK != (tc.want == "") || res.Kind != tc.want {
			t.Errorf("%s: probe = %+v, want kind %q", name, res, tc.want)
		}
	}
}

func TestPlasmaSetCursor(t *testing.T) {
	t.Parallel()
	const emit = "emit"
	for name, tc := range map[string]struct {
		fake      fakePlasma
		opts      domain.CursorSetOptions
		theme     string
		size      int
		mutations []string
		wantErr   string
	}{
		"theme": {
			opts: domain.CursorSetOptions{Theme: "Oxygen"}, theme: "Oxygen", size: 24,
			mutations: []string{"apply --size 24 Oxygen"},
		},
		"theme and size": {
			opts: domain.CursorSetOptions{Theme: "Oxygen", Size: 48}, theme: "Oxygen", size: 48,
			mutations: []string{"cursorSize=48", emit, "apply --size 48 Oxygen"},
		},
		"size only": {
			opts: domain.CursorSetOptions{Size: 36}, theme: "breeze_cursors", size: 36,
			mutations: []string{"cursorSize=36", emit, emit},
		},
		"dry run": {
			opts: domain.CursorSetOptions{Theme: "Oxygen", Size: 48, DryRun: true}, theme: "Oxygen", size: 48,
		},
		"flag-like theme": {opts: domain.CursorSetOptions{Theme: "--help"}, wantErr: "invalid argument"},
		"path theme":      {opts: domain.CursorSetOptions{Theme: "a/b"}, wantErr: "invalid argument"},
		"bad size":        {opts: domain.CursorSetOptions{Size: 600}, wantErr: "invalid argument"},
		"tool failure restores size": {
			fake: fakePlasma{applyErr: errors.New("exit status 255")},
			opts: domain.CursorSetOptions{Theme: "Nope", Size: 48}, wantErr: "could not apply",
			mutations: []string{"cursorSize=48", emit, "apply --size 48 Nope", "cursorSize=24", emit},
		},
		"reload failure": {
			fake: fakePlasma{emitErr: errors.New("no bus")},
			opts: domain.CursorSetOptions{Size: 36}, wantErr: "not told to reload",
			mutations: []string{"cursorSize=36", emit},
		},
		"ignored write": {
			fake: fakePlasma{ignore: true},
			opts: domain.CursorSetOptions{Theme: "Oxygen"}, wantErr: "not applied",
			mutations: []string{"apply --size 24 Oxygen"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := tc.fake
			f.store = map[string]string{}
			b, err := PlasmaFactoryWithEnv(&f, plasmaEnv("6"), nil).New()
			if err != nil {
				t.Fatal(err)
			}
			st, err := b.SetCursor(tc.opts)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
			} else if err != nil || st.Theme != tc.theme || st.Size != tc.size || st.Backend != "plasma" {
				t.Fatalf("state = %+v, %v; want %s %d", st, err, tc.theme, tc.size)
			}
			if !slices.Equal(f.mutations, tc.mutations) {
				t.Errorf("mutations = %q, want %q", f.mutations, tc.mutations)
			}
		})
	}
}

// plasma-apply-cursortheme gained --size after Plasma 5.24.
func TestPlasma5SetCursor(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		help, apply string
	}{
		"5.24": {"Options:\n  --list-themes", "apply Oxygen"},
		"5.27": {"Options:\n  --list-themes\n  --size <size>", "apply --size 48 Oxygen"},
	} {
		f := &fakePlasma{store: map[string]string{}, help: tc.help}
		b, err := PlasmaFactoryWithEnv(f, plasmaEnv("5"), nil).New()
		if err != nil {
			t.Fatal(err)
		}
		st, err := b.SetCursor(domain.CursorSetOptions{Theme: "Oxygen", Size: 48})
		if err != nil || st.Theme != "Oxygen" || st.Size != 48 {
			t.Fatalf("%s: state = %+v, %v", name, st, err)
		}
		// The emit is the KConfig reload signal that kwriteconfig5 cannot send.
		if want := []string{"cursorSize=48", "emit", tc.apply}; !slices.Equal(f.mutations, want) {
			t.Errorf("%s: mutations = %q, want %q", name, f.mutations, want)
		}
	}
}

func TestPlasmaListThemes(t *testing.T) {
	t.Parallel()
	_, _, dataHome, getenv, homeFn := setupCursorEnv(t)
	createTheme(t, filepath.Join(dataHome, "icons"), "breeze_cursors", "Breeze", "")
	b, err := PlasmaFactoryWithEnv(&fakePlasma{store: map[string]string{}}, getenv, homeFn).New()
	if err != nil {
		t.Fatal(err)
	}
	themes, err := b.(domain.CursorThemeCatalog).ListCursorThemes()
	if err != nil || len(themes) != 1 || !themes[0].Active {
		t.Fatalf("themes = %+v, %v", themes, err)
	}
}
