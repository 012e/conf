package inifile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEditKeepsEverythingElse(t *testing.T) {
	t.Parallel()
	const before = "# top\n[Mouse]\n; note\ncursor_size = 24\nunknown=1\n\n[Other]\ncursor_size=9\n"
	for _, tc := range []struct {
		name, section, key, value, want string
	}{
		{"replace", "Mouse", "cursor_size", "32", "# top\n[Mouse]\n; note\ncursor_size=32\nunknown=1\n\n[Other]\ncursor_size=9\n"},
		{"append key", "Mouse", "cursor_theme", "x", "# top\n[Mouse]\n; note\ncursor_size = 24\nunknown=1\ncursor_theme=x\n\n[Other]\ncursor_size=9\n"},
		{"append section", "New", "k", "v", before + "\n[New]\nk=v\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := Parse(before)
			f.Set(tc.section, tc.key, tc.value)
			path := filepath.Join(t.TempDir(), "sub", "f.conf")
			if err := f.Save(path); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(path)
			if err != nil || string(got) != tc.want {
				t.Errorf("content = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestStack(t *testing.T) {
	t.Parallel()
	user, system := t.TempDir(), t.TempDir()
	for path, content := range map[string]string{
		filepath.Join(user, "a.conf"):   "[S]\nx=user\n",
		filepath.Join(system, "a.conf"): "[S]\nx=system\ny=system\n",
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dirs, err := ConfigDirs(func(k string) string {
		return map[string]string{"XDG_CONFIG_HOME": user, "XDG_CONFIG_DIRS": system}[k]
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	s, err := LoadStack(dirs, "a.conf")
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"x": "user", "y": "system"} {
		if got, ok := s.Lookup("S", key); !ok || got != want {
			t.Errorf("Lookup(%s) = %q, %v; want %q", key, got, ok, want)
		}
	}
}

func TestQtCodec(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ value, raw string }{
		{"plain", "plain"},
		{"/home/u/привет.png", "/home/u/привет.png"},
		{`a\b"c`, `a\\b\"c`},
		{"a;b,c=d", `"a;b,c=d"`},
		{" pad ", `" pad "`},
		// QTime(0, 15) as Qt writes it.
		{"@Variant(\x00\x00\x00\x0f\x00\r\u00bb\u00a0)", `@Variant(\0\0\0\xf\0\r\xbb\xa0)`},
	} {
		if got := QtEncode(tc.value); got != tc.raw {
			t.Errorf("QtEncode(%q) = %q, want %q", tc.value, got, tc.raw)
		}
		if got := QtDecode(tc.raw); got != tc.value {
			t.Errorf("QtDecode(%q) = %q, want %q", tc.raw, got, tc.value)
		}
	}
	if got := QtDecode(QtString("@x")); got != "@x" {
		t.Errorf("leading @ round trip = %q", got)
	}
}
