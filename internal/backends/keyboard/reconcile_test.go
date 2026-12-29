package keyboard

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type stubRunner struct {
	runFn func(name string, args ...string) (string, error)
}

func (s *stubRunner) LookPath(name string) (string, error) { return "/usr/bin/" + name, nil }
func (s *stubRunner) Run(name string, args ...string) (string, error) {
	return s.runFn(name, args...)
}

func TestReconcileLiveOptionsAndPreserveAcrossLayoutSet(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	xmlData := `<xkbConfigRegistry>
  <optionList>
    <group allowMultipleSelection="false">
      <configItem><name>caps</name><description>Caps Lock behavior</description></configItem>
      <option><configItem><name>caps:swapescape</name><description>Swap Esc and Caps Lock</description></configItem></option>
    </group>
    <group allowMultipleSelection="false">
      <configItem><name>altwin</name><description>Alt and Win behavior</description></configItem>
      <option><configItem><name>altwin:swap_lalt_lwin</name><description>Left Alt is swapped with Left Win</description></configItem></option>
    </group>
  </optionList>
</xkbConfigRegistry>`
	rules := `! option                         = symbols
  altwin:swap_lalt_lwin = +altwin(swap_lalt_lwin)
  caps:swapescape       = +capslock(swapescape)
`
	if err := os.WriteFile(filepath.Join(dir, "evdev.xml"), []byte(xmlData), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "evdev"), []byte(rules), 0o600); err != nil {
		t.Fatal(err)
	}

	var setCalls []string
	b := &setxkbmapBackend{
		rulesDir: dir,
		getenv:   func(k string) string { return map[string]string{"DISPLAY": ":0"}[k] },
		r: &stubRunner{
			runFn: func(name string, args ...string) (string, error) {
				if name == "setxkbmap" && len(args) == 1 && args[0] == "-query" {
					// Simulate stale _XKB_RULES_NAMES missing active options.
					return "rules: evdev\nmodel: pc105\nlayout: us\n", nil
				}
				if name == "xkbcomp" {
					return `xkb_keymap { xkb_symbols "pc+us+inet(evdev)+altwin(swap_lalt_lwin)+capslock(swapescape)" {}; };`, nil
				}
				if name == "setxkbmap" {
					setCalls = append(setCalls, name+" "+strings.Join(args, " "))
					return "", nil
				}
				return "", errors.New("unexpected: " + name)
			},
		},
	}

	opts, err := b.GetKeyboardOptions()
	if err != nil {
		t.Fatalf("GetKeyboardOptions: %v", err)
	}
	if !reflect.DeepEqual(opts, []string{"altwin:swap_lalt_lwin", "caps:swapescape"}) {
		t.Fatalf("Options = %#v, want [altwin:swap_lalt_lwin caps:swapescape]", opts)
	}

	if _, err := b.SetLayout("fr", ""); err != nil {
		t.Fatalf("SetLayout: %v", err)
	}
	want := []string{"setxkbmap -layout fr -option  -option altwin:swap_lalt_lwin -option caps:swapescape"}
	if !reflect.DeepEqual(setCalls, want) {
		t.Fatalf("setCalls = %#v, want %#v", setCalls, want)
	}

	catOpts, err := b.ListKeyboardOptions()
	if err != nil {
		t.Fatalf("ListKeyboardOptions: %v", err)
	}
	if len(catOpts) != 2 || !catOpts[0].Active || !catOpts[1].Active {
		t.Fatalf("expected both live options marked active, got %+v", catOpts)
	}
}
