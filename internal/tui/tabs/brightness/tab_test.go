package brightness_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"conf/internal/cli"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/registry"
	"conf/internal/term"
	"conf/internal/tui"
	"conf/internal/tui/tabs/brightness"
)

// fakeBacklight clamps to 1-100% as the real backends do.
type fakeBacklight struct {
	percent   int
	getErr    error
	adjustErr error
	deltas    []int
}

func (f *fakeBacklight) state() domain.BrightnessState {
	return domain.BrightnessState{Device: "intel_backlight", Percent: f.percent, Raw: f.percent, Max: 100}
}

func (f *fakeBacklight) GetBrightness() (domain.BrightnessState, error) {
	return f.state(), f.getErr
}

func (f *fakeBacklight) SetBrightness(int) (domain.BrightnessState, error) {
	return f.state(), errors.New("the tab only adjusts")
}

func (f *fakeBacklight) AdjustBrightness(delta int) (domain.BrightnessState, error) {
	f.deltas = append(f.deltas, delta)
	if f.adjustErr != nil {
		return domain.BrightnessState{}, f.adjustErr
	}
	f.percent = min(max(f.percent+delta, domain.MinBrightnessPercent), domain.MaxBrightnessPercent)
	return f.state(), nil
}

// newTab builds a tab whose only backend passes or fails probe with res.
func newTab(b domain.Backlight, res registry.ProbeResult) tui.Tab {
	reg := registry.New[domain.Backlight](domain.DomainBacklight)
	reg.Register(registry.Factory[domain.Backlight]{
		Name:  "fake",
		Probe: func() registry.ProbeResult { return res },
		New:   func() (domain.Backlight, error) { return b, nil },
	})
	return brightness.New(&cli.Env{Config: config.Default(), Backlight: reg}, term.Plain())
}

// run delivers the message of cmd to tab and returns the follow-up command.
func run(tab tui.Tab, cmd tea.Cmd) tea.Cmd {
	_, next := tab.Update(cmd())
	return next
}

// messages flattens a batched command.
func messages(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		var out []tea.Msg
		for _, c := range msg {
			out = append(out, messages(c)...)
		}
		return out
	default:
		return []tea.Msg{msg}
	}
}

func loaded(t *testing.T, b *fakeBacklight) tui.Tab {
	t.Helper()
	tab := newTab(b, registry.OK("ready"))
	run(tab, tab.Init())
	return tab
}

func key(r rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: r, Text: string(r)} }

func TestLoad(t *testing.T) {
	t.Parallel()
	tab := newTab(&fakeBacklight{percent: 50}, registry.OK("ready"))
	cmd := tab.Init()
	if view := tab.View(60, 20); !strings.Contains(view, "loading") {
		t.Errorf("view before the read = %q, want loading", view)
	}
	run(tab, cmd)
	view := tab.View(60, 20)
	if !strings.Contains(view, "50%") || strings.Contains(view, "intel_backlight") {
		t.Errorf("view = %q, want the percentage without the device", view)
	}
}

func TestKeys(t *testing.T) {
	t.Parallel()
	tests := []struct {
		key  tea.KeyPressMsg
		want int
	}{
		{key('h'), -5},
		{key('-'), -5},
		{tea.KeyPressMsg{Code: tea.KeyLeft}, -5},
		{key('l'), 5},
		{key('+'), 5},
		{key('='), 5},
		{tea.KeyPressMsg{Code: tea.KeyRight}, 5},
		{key('H'), -10},
		{key('['), -10},
		{key('L'), 10},
		{key(']'), 10},
	}
	for _, tt := range tests {
		t.Run(tt.key.String(), func(t *testing.T) {
			t.Parallel()
			b := &fakeBacklight{percent: 50}
			tab := loaded(t, b)
			_, cmd := tab.Update(tt.key)
			if cmd == nil || len(b.deltas) != 0 {
				t.Fatalf("want an asynchronous command, got cmd=%v deltas=%v", cmd != nil, b.deltas)
			}
			msgs := messages(run(tab, cmd))
			if !slices.Equal(b.deltas, []int{tt.want}) {
				t.Errorf("deltas = %v, want [%d]", b.deltas, tt.want)
			}
			if !slices.Contains(msgs, tea.Msg(tui.MutatedMsg{Domain: domain.DomainBacklight, Action: "brightness"})) {
				t.Errorf("no mutation event in %#v", msgs)
			}
			var note tui.Notification
			for _, m := range msgs {
				if n, ok := m.(tui.NotificationMsg); ok {
					note = n.Notification
				}
			}
			if note.Kind != tui.NotificationSuccess || !strings.HasPrefix(note.Text, "brightness: ") {
				t.Errorf("notification = %+v", note)
			}
		})
	}

	t.Run("unbound", func(t *testing.T) {
		t.Parallel()
		if _, cmd := loaded(t, &fakeBacklight{percent: 50}).Update(key('x')); cmd != nil {
			t.Error("unbound key returned a command")
		}
	})
}

func TestLimits(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name  string
		start int
		key   rune
		want  string
	}{
		{"minimum", 3, 'H', "1%"},
		{"maximum", 97, 'L', "100%"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tab := loaded(t, &fakeBacklight{percent: tt.start})
			for range 2 {
				_, cmd := tab.Update(key(tt.key))
				run(tab, cmd)
			}
			if view := tab.View(60, 20); !strings.Contains(view, " "+tt.want) {
				t.Errorf("view = %q, want %s", view, tt.want)
			}
		})
	}
}

func TestNoBackend(t *testing.T) {
	t.Parallel()
	tab := newTab(&fakeBacklight{}, registry.NotApplicable("no backlight devices found"))
	run(tab, tab.Init())
	view := tab.View(60, 20)
	for _, want := range []string{"No usable backlight", "no available backend", "conf doctor"} {
		if !strings.Contains(view, want) {
			t.Errorf("view missing %q:\n%s", want, view)
		}
	}
	if _, cmd := tab.Update(key('l')); cmd != nil || tab.ShortHelp() != "" {
		t.Errorf("keys must do nothing without a backlight (help %q)", tab.ShortHelp())
	}
}

func TestErrors(t *testing.T) {
	t.Parallel()

	t.Run("read", func(t *testing.T) {
		t.Parallel()
		tab := loaded(t, &fakeBacklight{getErr: errors.New("read failed")})
		if view := tab.View(60, 20); !strings.Contains(view, "read failed") {
			t.Errorf("view = %q", view)
		}
		if _, cmd := tab.Update(key('l')); cmd != nil {
			t.Error("adjusted a backlight that cannot be read")
		}
	})

	t.Run("adjust then refresh", func(t *testing.T) {
		t.Parallel()
		b := &fakeBacklight{percent: 50, adjustErr: errors.New("write denied")}
		tab := loaded(t, b)
		_, cmd := tab.Update(key('l'))
		msgs := messages(run(tab, cmd))
		want := tea.Msg(tui.NotificationMsg{Notification: tui.Notification{Text: "write denied", Kind: tui.NotificationError}})
		if !slices.Equal(msgs, []tea.Msg{want}) {
			t.Errorf("messages = %#v, want only the error notification", msgs)
		}
		view := tab.View(60, 20)
		if !strings.Contains(view, "50%") || !strings.Contains(view, "write denied") {
			t.Errorf("view = %q, want the last level and the error", view)
		}

		refresh, ok := tab.(tui.RefreshableTab)
		if !ok {
			t.Fatal("tab is not refreshable")
		}
		b.percent = 80
		run(tab, refresh.Refresh())
		view = tab.View(60, 20)
		if !strings.Contains(view, "80%") || strings.Contains(view, "write denied") {
			t.Errorf("view after refresh = %q", view)
		}
	})
}
