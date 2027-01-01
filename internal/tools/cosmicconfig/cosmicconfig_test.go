package cosmicconfig_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"conf/internal/tools/cosmicconfig"
)

func TestReadFallbackAndWrite(t *testing.T) {
	t.Parallel()
	home, data := t.TempDir(), t.TempDir()
	env := map[string]string{"HOME": home, "XDG_DATA_DIRS": data}
	c := cosmicconfig.Open(func(k string) string { return env[k] }, "com.example.Thing")

	if c.Exists() {
		t.Error("Exists before any directory")
	}
	if _, ok, err := c.Read("k"); ok || err != nil {
		t.Errorf("Read of unset key = %v, %v", ok, err)
	}
	dir := filepath.Join(data, "cosmic", "com.example.Thing", "v1")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "k"), []byte("true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := c.Read("k"); v != "true" || !ok || err != nil || !c.Exists() {
		t.Errorf("system default = %q, %v, %v", v, ok, err)
	}
	if err := c.Write("k", "false"); err != nil {
		t.Fatal(err)
	}
	if v, _, _ := c.Read("k"); v != "false" {
		t.Errorf("user value = %q", v)
	}
	got, err := os.ReadFile(filepath.Join(home, ".config", "cosmic", "com.example.Thing", "v1", "k"))
	if err != nil || string(got) != "false" {
		t.Errorf("user file = %q, %v", got, err)
	}
	if err := c.Write("../k", "1"); err == nil {
		t.Error("Write accepted a path")
	}
}

func TestStruct(t *testing.T) {
	t.Parallel()
	const entry = `Entry(
    output: "all", // the default
    source: Path("/a, (b)\".png"),
    /* a future field */ extra: Some({"x": [1, (2, 3)]}),
    raw: r#"),"#,
    flag: #true,
)`
	st, err := cosmicconfig.ParseStruct(entry)
	if err != nil {
		t.Fatal(err)
	}
	want := cosmicconfig.Struct{
		{"output", `"all"`},
		{"source", `Path("/a, (b)\".png")`},
		{"extra", `Some({"x": [1, (2, 3)]})`},
		{"raw", `r#"),"#`},
		{"flag", "#true"},
	}
	if !slices.Equal(st, want) {
		t.Fatalf("ParseStruct = %q", st)
	}
	changed := st.Set("output", `"DP-1"`)
	again, err := cosmicconfig.ParseStruct(changed.String())
	if err != nil || !slices.Equal(again, changed) || again.Get("output") != `"DP-1"` || st.Get("output") != `"all"` {
		t.Errorf("round trip = %q, %v", again, err)
	}
	for _, bad := range []string{"", "1", "(a: 1", "(a)", `(a: "x)`, "(a: ])"} {
		if _, err := cosmicconfig.ParseStruct(bad); err == nil {
			t.Errorf("ParseStruct(%q) succeeded", bad)
		}
	}
}

func TestStrings(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"", "plain", `q"uo\te`, "new\nline\x01", "ünï"} {
		got, err := cosmicconfig.Unquote(cosmicconfig.Quote(s))
		if err != nil || got != s {
			t.Errorf("round trip %q = %q, %v", s, got, err)
		}
	}
	if got, err := cosmicconfig.Unquote(`r#"a"b"#`); got != `a"b` || err != nil {
		t.Errorf("raw = %q, %v", got, err)
	}
	if _, err := cosmicconfig.Unquote("x"); err == nil {
		t.Error("Unquote accepted a bare word")
	}
	if v, ok := cosmicconfig.Unwrap("Some( 5 )", "Some"); v != "5" || !ok {
		t.Errorf("Unwrap = %q, %v", v, ok)
	}
	if list, err := cosmicconfig.List(`["a", "b",]`); err != nil || !slices.Equal(list, []string{`"a"`, `"b"`}) {
		t.Errorf("List = %q, %v", list, err)
	}
}
