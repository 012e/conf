package tui

import (
	"io"
	"strings"
	"testing"

	"conf/internal/term"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
)

type stubMsg struct {
	text string
}

type stubTab struct {
	id         string
	title      string
	help       string
	initCount  int
	refreshed  int
	focused    bool
	modal      bool
	originX    int
	originY    int
	lastSize   tea.WindowSizeMsg
	keys       []string
	asyncTexts []string
	mouseCalls int
	closed     int
}

func (t *stubTab) ID() string        { return t.id }
func (t *stubTab) Title() string     { return t.title }
func (t *stubTab) ShortHelp() string { return t.help }
func (t *stubTab) Init() tea.Cmd {
	t.initCount++
	return nil
}
func (t *stubTab) Update(msg tea.Msg) (Tab, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		t.lastSize = msg
	case tea.KeyMsg:
		t.keys = append(t.keys, msg.String())
	case tea.MouseMsg:
		t.mouseCalls++
	case stubMsg:
		t.asyncTexts = append(t.asyncTexts, msg.text)
	}
	return t, nil
}
func (t *stubTab) View(_, _ int) string {
	return "tab:" + t.id
}
func (t *stubTab) SetFocused(focused bool)    { t.focused = focused }
func (t *stubTab) CapturesKeys() bool         { return t.modal }
func (t *stubTab) Refresh() tea.Cmd           { t.refreshed++; return nil }
func (t *stubTab) SetContentOrigin(x, y int)  { t.originX = x; t.originY = y }
func (t *stubTab) Close() error               { t.closed++; return nil }

func keyMsg(s string) tea.KeyMsg {
	switch s {
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "tab":
		return tea.KeyMsg{Type: tea.KeyTab}
	case "up":
		return tea.KeyMsg{Type: tea.KeyUp}
	case "down":
		return tea.KeyMsg{Type: tea.KeyDown}
	case "left":
		return tea.KeyMsg{Type: tea.KeyLeft}
	case "right":
		return tea.KeyMsg{Type: tea.KeyRight}
	case "ctrl+c":
		return tea.KeyMsg{Type: tea.KeyCtrlC}
	default:
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
	}
}

func updateModel(t *testing.T, m Model, msg tea.Msg) (Model, tea.Cmd) {
	t.Helper()
	next, cmd := m.Update(msg)
	return next.(Model), cmd
}

func TestNewValidationAndInitialFocus(t *testing.T) {
	t.Parallel()
	t.Run("empty tabs", func(t *testing.T) {
		t.Parallel()
		if _, err := New(Config{}); err == nil {
			t.Fatal("expected error for empty tabs")
		}
	})

	t.Run("duplicate IDs", func(t *testing.T) {
		t.Parallel()
		_, err := New(Config{Tabs: []Tab{
			&stubTab{id: "a", title: "A"},
			&stubTab{id: "a", title: "A2"},
		}})
		if err == nil || !strings.Contains(err.Error(), "duplicate") {
			t.Fatalf("expected duplicate ID error, got %v", err)
		}
	})

	t.Run("empty ID", func(t *testing.T) {
		t.Parallel()
		_, err := New(Config{Tabs: []Tab{
			&stubTab{id: "", title: "Empty"},
		}})
		if err == nil {
			t.Fatal("expected error for empty tab ID")
		}
	})

	t.Run("unknown initial tab lists available IDs", func(t *testing.T) {
		t.Parallel()
		_, err := New(Config{
			Tabs: []Tab{
				&stubTab{id: "display", title: "Display"},
				&stubTab{id: "power", title: "Power"},
			},
			InitialTab: "missing",
		})
		if err == nil {
			t.Fatal("expected error for unknown initial tab")
		}
		got := err.Error()
		if !strings.Contains(got, "missing") || !strings.Contains(got, "display") || !strings.Contains(got, "power") {
			t.Fatalf("expected error to list missing and available IDs, got %q", got)
		}
	})

	t.Run("single tab starts focused in content", func(t *testing.T) {
		t.Parallel()
		tab := &stubTab{id: "only", title: "Only"}
		m, err := New(Config{Tabs: []Tab{tab}})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if m.FocusArea() != FocusContent {
			t.Fatalf("expected FocusContent, got %v", m.FocusArea())
		}
		if !tab.focused {
			t.Fatal("expected single tab SetFocused(true)")
		}
	})

	t.Run("initial tab starts focused in content", func(t *testing.T) {
		t.Parallel()
		t1 := &stubTab{id: "one", title: "One"}
		t2 := &stubTab{id: "two", title: "Two"}
		m, err := New(Config{Tabs: []Tab{t1, t2}, InitialTab: "two"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if m.ActiveIndex() != 1 || m.ActiveTab().ID() != "two" {
			t.Fatalf("expected active tab two (index 1), got %s (%d)", m.ActiveTab().ID(), m.ActiveIndex())
		}
		if m.FocusArea() != FocusContent || !t2.focused || t1.focused {
			t.Fatalf("expected focus on content tab two, got area=%v t1=%v t2=%v", m.FocusArea(), t1.focused, t2.focused)
		}
	})

	t.Run("multi tab without initial tab starts in sidebar", func(t *testing.T) {
		t.Parallel()
		t1 := &stubTab{id: "one", title: "One"}
		t2 := &stubTab{id: "two", title: "Two"}
		m, err := New(Config{Tabs: []Tab{t1, t2}})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if m.FocusArea() != FocusSidebar {
			t.Fatalf("expected FocusSidebar, got %v", m.FocusArea())
		}
		if t1.focused || t2.focused {
			t.Fatal("expected no tab focused when sidebar has focus")
		}
	})
}

func TestLazyInitAndTabSwitching(t *testing.T) {
	t.Parallel()
	t1 := &stubTab{id: "one", title: "One"}
	t2 := &stubTab{id: "two", title: "Two"}
	t3 := &stubTab{id: "three", title: "Three"}
	m, err := New(Config{Tabs: []Tab{t1, t2, t3}, Palette: term.Plain()})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	_ = m.Init()
	if t1.initCount != 1 || t2.initCount != 0 || t3.initCount != 0 {
		t.Fatalf("expected only tab 1 initialized, got %d/%d/%d", t1.initCount, t2.initCount, t3.initCount)
	}

	// Switch down with j -> tab 2 initialized lazily.
	m, _ = updateModel(t, m, keyMsg("j"))
	if m.ActiveIndex() != 1 || t2.initCount != 1 || t3.initCount != 0 {
		t.Fatalf("expected tab 2 active and initialized, got idx=%d inits=%d/%d/%d",
			m.ActiveIndex(), t1.initCount, t2.initCount, t3.initCount)
	}

	// Jump with '3' -> tab 3 initialized lazily.
	m, _ = updateModel(t, m, keyMsg("3"))
	if m.ActiveIndex() != 2 || t3.initCount != 1 {
		t.Fatalf("expected tab 3 active and initialized, got idx=%d t3.init=%d", m.ActiveIndex(), t3.initCount)
	}

	// Wrap forward with j -> back to tab 1, initCount stays 1.
	m, _ = updateModel(t, m, keyMsg("j"))
	if m.ActiveIndex() != 0 || t1.initCount != 1 {
		t.Fatalf("expected wrap to tab 1 without re-init, got idx=%d t1.init=%d", m.ActiveIndex(), t1.initCount)
	}

	// Wrap backward with k -> tab 3.
	m, _ = updateModel(t, m, keyMsg("k"))
	if m.ActiveIndex() != 2 {
		t.Fatalf("expected wrap back to tab 3, got idx=%d", m.ActiveIndex())
	}

	// Sidebar click on tab 2 (row 1 with no header) selects tab 2 in sidebar focus.
	m, _ = updateModel(t, m, tea.MouseMsg{X: 2, Y: 1, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if m.ActiveIndex() != 1 || m.FocusArea() != FocusSidebar {
		t.Fatalf("expected click to select tab 2 in sidebar, got idx=%d focus=%v", m.ActiveIndex(), m.FocusArea())
	}

	// Clicking the already active tab in sidebar focuses content.
	m, _ = updateModel(t, m, tea.MouseMsg{X: 2, Y: 1, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if m.ActiveIndex() != 1 || m.FocusArea() != FocusContent || !t2.focused {
		t.Fatalf("expected second click on active sidebar row to focus content, got idx=%d focus=%v t2.focused=%v",
			m.ActiveIndex(), m.FocusArea(), t2.focused)
	}
}

func TestFocusTransitions(t *testing.T) {
	t.Parallel()
	t1 := &stubTab{id: "one", title: "One"}
	t2 := &stubTab{id: "two", title: "Two"}
	m, err := New(Config{Tabs: []Tab{t1, t2}, Palette: term.Plain()})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	for _, enterKey := range []string{"enter", "l", "tab"} {
		m, _ = updateModel(t, m, keyMsg(enterKey))
		if m.FocusArea() != FocusContent || !t1.focused {
			t.Fatalf("expected %q to focus content, got focus=%v tab.focused=%v", enterKey, m.FocusArea(), t1.focused)
		}
		m, _ = updateModel(t, m, keyMsg("esc"))
		if m.FocusArea() != FocusSidebar || t1.focused {
			t.Fatalf("expected esc to focus sidebar, got focus=%v tab.focused=%v", m.FocusArea(), t1.focused)
		}
	}

	// Focus content then return via RequestSidebarFocusMsg.
	m, _ = updateModel(t, m, keyMsg("enter"))
	m, _ = updateModel(t, m, RequestSidebarFocusMsg{})
	if m.FocusArea() != FocusSidebar || t1.focused {
		t.Fatalf("expected RequestSidebarFocusMsg to focus sidebar, got focus=%v tab.focused=%v", m.FocusArea(), t1.focused)
	}

	// Click inside content pane focuses content and forwards mouse msg.
	m, _ = updateModel(t, m, tea.MouseMsg{X: 25, Y: 4, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if m.FocusArea() != FocusContent || t1.mouseCalls != 1 {
		t.Fatalf("expected content click to focus and forward, got focus=%v mouseCalls=%d", m.FocusArea(), t1.mouseCalls)
	}
}

func TestModalTabCapturesAllKeys(t *testing.T) {
	t.Parallel()
	tab := &stubTab{id: "one", title: "One", modal: true}
	m, err := New(Config{Tabs: []Tab{tab}, Palette: term.Plain()})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	for _, k := range []string{"esc", "q", "ctrl+c", "tab"} {
		var cmd tea.Cmd
		m, cmd = updateModel(t, m, keyMsg(k))
		if cmd != nil {
			t.Fatalf("expected modal tab key %q not to trigger quit cmd", k)
		}
		if m.FocusArea() != FocusContent {
			t.Fatalf("expected focus to stay in content during modal key %q", k)
		}
	}

	if got := strings.Join(tab.keys, ","); got != "esc,q,ctrl+c,tab" {
		t.Fatalf("expected modal tab to receive all keys, got %q", got)
	}
}

func TestRefreshableTabInSidebarAndContent(t *testing.T) {
	t.Parallel()
	tab := &stubTab{id: "one", title: "One"}
	t2 := &stubTab{id: "two", title: "Two"}
	m, err := New(Config{Tabs: []Tab{tab, t2}, Palette: term.Plain()})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	m, _ = updateModel(t, m, keyMsg("R"))
	if tab.refreshed != 1 {
		t.Fatalf("expected refresh in sidebar focus, got %d", tab.refreshed)
	}

	m, _ = updateModel(t, m, keyMsg("enter"))
	_, _ = updateModel(t, m, keyMsg("R"))
	if tab.refreshed != 2 {
		t.Fatalf("expected refresh in content focus, got %d", tab.refreshed)
	}
}

func TestMutatedMsgAndNotifications(t *testing.T) {
	t.Parallel()
	var got MutatedMsg
	var calls int
	tab := &stubTab{id: "one", title: "One"}
	m, err := New(Config{
		Tabs:    []Tab{tab},
		Palette: term.Plain(),
		OnMutate: func(msg MutatedMsg) {
			calls++
			got = msg
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	m, _ = updateModel(t, m, MutatedMsg{Domain: "display", Action: "set"})
	if !m.Mutated() || calls != 1 || got.Domain != "display" || got.Action != "set" {
		t.Fatalf("unexpected mutate state: mutated=%v calls=%d msg=%+v", m.Mutated(), calls, got)
	}

	// NotificationMsg updates footer line in View().
	m, _ = updateModel(t, m, NotifySuccess("saved successfully")())
	view := m.View()
	if !strings.Contains(view, "saved successfully") {
		t.Fatalf("expected View to contain notification text, got:\n%s", view)
	}
}

func TestNotificationStyles(t *testing.T) {
	t.Parallel()
	colorPal := term.NewPaletteWithProfile(io.Discard, termenv.TrueColor)
	tab := &stubTab{id: "one", title: "One"}
	m, err := New(Config{Tabs: []Tab{tab}, Palette: colorPal})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	_, _, baseH := m.contentRect()

	cases := []struct {
		name  string
		cmd   tea.Cmd
		style func(string) string
		text  string
	}{
		{name: "success", cmd: NotifySuccess("connected Headphones"), style: colorPal.OK, text: "connected Headphones"},
		{name: "info", cmd: NotifyInfo("no matching profile"), style: colorPal.Accent, text: "no matching profile"},
		{name: "error", cmd: NotifyError("couldn't connect"), style: colorPal.Err, text: "couldn't connect"},
	}

	for _, tc := range cases {
		m, _ = updateModel(t, m, tc.cmd())
		_, _, withNotifH := m.contentRect()
		if withNotifH != baseH-1 {
			t.Fatalf("%s: expected content height %d with notification bar, got %d", tc.name, baseH-1, withNotifH)
		}
		view := m.View()
		clipped := PadRight(Truncate(tc.text, m.width), m.width)
		if !strings.Contains(view, tc.style(clipped)) {
			t.Fatalf("%s: expected notification rendered with expected style in:\n%s", tc.name, view)
		}
	}

	// ClearNotification hides the bar and restores content height.
	m, _ = updateModel(t, m, ClearNotification()())
	_, _, clearedH := m.contentRect()
	if clearedH != baseH {
		t.Fatalf("expected content height restored to %d after ClearNotification, got %d", baseH, clearedH)
	}
	if view := m.View(); strings.Contains(view, "couldn't connect") {
		t.Fatalf("expected notification cleared from view:\n%s", view)
	}
}

func TestAsyncMessageDeliveredToInactiveInitializedTab(t *testing.T) {
	t.Parallel()
	t1 := &stubTab{id: "one", title: "One"}
	t2 := &stubTab{id: "two", title: "Two"}
	t3 := &stubTab{id: "three", title: "Three"}
	m, err := New(Config{Tabs: []Tab{t1, t2, t3}, Palette: term.Plain()})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	_ = m.Init()
	// Switch to tab 2 so tab 1 is initialized but inactive, tab 3 is uninitialized.
	m, _ = updateModel(t, m, keyMsg("j"))

	_, _ = updateModel(t, m, stubMsg{text: "bg-done"})
	if len(t1.asyncTexts) != 1 || t1.asyncTexts[0] != "bg-done" {
		t.Fatalf("expected inactive initialized tab 1 to receive async msg, got %v", t1.asyncTexts)
	}
	if len(t2.asyncTexts) != 1 || t2.asyncTexts[0] != "bg-done" {
		t.Fatalf("expected active initialized tab 2 to receive async msg, got %v", t2.asyncTexts)
	}
	if len(t3.asyncTexts) != 0 {
		t.Fatalf("expected uninitialized tab 3 not to receive async msg, got %v", t3.asyncTexts)
	}
}

func TestLayoutNarrowAndWide(t *testing.T) {
	t.Parallel()
	tab := &stubTab{id: "one", title: "One"}
	m, err := New(Config{Tabs: []Tab{tab}, Palette: term.Plain()})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	for _, size := range []struct {
		w, h    int
		originX int
	}{
		{w: 50, h: 12, originX: narrowSidebarW + 2},
		{w: 80, h: 24, originX: wideSidebarW + 2},
	} {
		m, _ = updateModel(t, m, tea.WindowSizeMsg{Width: size.w, Height: size.h})
		if tab.originX != size.originX || tab.originY != 0 {
			t.Fatalf("width=%d: expected origin (%d,%d), got (%d,%d)",
				size.w, size.originX, 0, tab.originX, tab.originY)
		}
		lines := strings.Split(m.View(), "\n")
		if len(lines) != size.h {
			t.Fatalf("width=%d height=%d: expected %d lines, got %d", size.w, size.h, size.h, len(lines))
		}
		if !strings.Contains(lines[0], "One") || !strings.Contains(lines[0], "tab:one") {
			t.Fatalf("width=%d: expected body to start on row 0 with sidebar and content, got %q", size.w, lines[0])
		}
		for i, line := range lines {
			if lw := lipgloss.Width(line); lw > size.w {
				t.Fatalf("width=%d line %d exceeds width: %d > %d (%q)", size.w, i, lw, size.w, line)
			}
		}
	}
}

func TestWidgets(t *testing.T) {
	t.Parallel()
	plain := term.Plain()

	if got := RenderProgressBar(50, 0, plain); got != "" {
		t.Fatalf("expected empty bar for width 0, got %q", got)
	}
	if got := RenderProgressBar(-20, 10, plain); got != strings.Repeat("░", 10) {
		t.Fatalf("expected clamped 0%% bar, got %q", got)
	}
	if got := RenderProgressBar(150, 10, plain); got != strings.Repeat("█", 10) {
		t.Fatalf("expected clamped 100%% bar, got %q", got)
	}
	if got := RenderProgressBar(50, 10, plain); got != "█████░░░░░" {
		t.Fatalf("expected 50%% bar, got %q", got)
	}

	// Colored palette produces ANSI-safe bar with expected cell width.
	colorPal := term.NewPaletteWithProfile(nil, termenv.TrueColor)
	if got := lipgloss.Width(RenderProgressBar(40, 10, colorPal)); got != 10 {
		t.Fatalf("expected colored progress bar width 10, got %d", got)
	}

	if got := Truncate("hello", 0); got != "" {
		t.Fatalf("expected empty string for width 0, got %q", got)
	}
	if got := Truncate("hello world", 6); lipgloss.Width(got) > 6 {
		t.Fatalf("expected truncated width <= 6, got %d (%q)", lipgloss.Width(got), got)
	}

	if got := PadRight("abc", 0); got != "" {
		t.Fatalf("expected empty string for width 0, got %q", got)
	}
	if got := PadRight("abc", 6); got != "abc   " {
		t.Fatalf("expected right-padded string, got %q", got)
	}
	if got := PadRight("abcdef", 4); got != "abcdef" {
		t.Fatalf("expected unclipped string when already wider, got %q", got)
	}
}

func TestCloseCallsOnlyInitializedTabs(t *testing.T) {
	t.Parallel()
	t1 := &stubTab{id: "one", title: "One"}
	t2 := &stubTab{id: "two", title: "Two"}
	t3 := &stubTab{id: "three", title: "Three"}
	m, err := New(Config{Tabs: []Tab{t1, t2, t3}, Palette: term.Plain()})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	_ = m.Init()
	m, _ = updateModel(t, m, keyMsg("j"))
	m.Close()

	if t1.closed != 1 || t2.closed != 1 || t3.closed != 0 {
		t.Fatalf("expected initialized tabs closed once (1/1/0), got %d/%d/%d",
			t1.closed, t2.closed, t3.closed)
	}
}

func TestRenderKeyHints(t *testing.T) {
	t.Parallel()
	plain := term.Plain()
	zero := term.Palette{}

	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty", in: "", want: ""},
		{name: "whitespace", in: "   \t  ", want: ""},
		{
			name: "middle dot separator",
			in:   "j/k move · enter/tab focus · q quit",
			want: "j/k move • enter/tab focus • q quit",
		},
		{
			name: "bullet separator",
			in:   "j/k move • R refresh • q quit",
			want: "j/k move • R refresh • q quit",
		},
		{
			name: "double space separator and multi-word desc",
			in:   "tab section  s stop scan  o toggle power  0-999999",
			want: "tab section • s stop scan • o toggle power • 0-999999",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := RenderKeyHints(tc.in, plain); got != tc.want {
				t.Fatalf("plain: got %q, want %q", got, tc.want)
			}
			if got := RenderKeyHints(tc.in, zero); got != tc.want {
				t.Fatalf("zero palette: got %q, want %q", got, tc.want)
			}
		})
	}

	colorPal := term.NewPaletteWithProfile(io.Discard, termenv.TrueColor)
	got := RenderKeyHints("j/k move · s stop scan  0-999999", colorPal)
	wantColored := colorPal.Accent("j/k") + colorPal.Dim(" move") +
		colorPal.Dim(" • ") +
		colorPal.Accent("s") + colorPal.Dim(" stop scan") +
		colorPal.Dim(" • ") +
		colorPal.Accent("0-999999")
	if got != wantColored {
		t.Fatalf("colored mismatch:\ngot:  %q\nwant: %q", got, wantColored)
	}
	if stripped := ansi.Strip(got); stripped != "j/k move • s stop scan • 0-999999" {
		t.Fatalf("stripped mismatch: got %q", stripped)
	}
	if colorPal.Accent("j/k") == colorPal.Dim("j/k") {
		t.Fatal("expected Accent and Dim styles to be distinct in TrueColor")
	}
}

func TestHelpLineColorsAndFallback(t *testing.T) {
	t.Parallel()
	colorPal := term.NewPaletteWithProfile(io.Discard, termenv.TrueColor)
	t1 := &stubTab{id: "one", title: "One"}
	t2 := &stubTab{id: "two", title: "Two"}
	m, err := New(Config{Tabs: []Tab{t1, t2}, Palette: colorPal})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	for _, w := range []int{50, 80} {
		m, _ = updateModel(t, m, tea.WindowSizeMsg{Width: w, Height: 12})
		lines := strings.Split(m.View(), "\n")
		helpLine := lines[len(lines)-1]
		if lw := lipgloss.Width(helpLine); lw > w {
			t.Fatalf("width=%d: help line width %d exceeds %d", w, lw, w)
		}
		if !strings.Contains(helpLine, colorPal.Accent("j/k")) {
			t.Fatalf("width=%d: expected Accent-styled key in help line %q", w, helpLine)
		}
		if !strings.Contains(helpLine, colorPal.Dim(" move")) {
			t.Fatalf("width=%d: expected Dim-styled desc in help line %q", w, helpLine)
		}
	}

	modalTab := &stubTab{id: "modal", title: "Modal", modal: true, help: ""}
	mm, err := New(Config{Tabs: []Tab{modalTab}, Palette: colorPal})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	lines := strings.Split(mm.View(), "\n")
	helpLine := lines[len(lines)-1]
	if strings.Contains(helpLine, colorPal.Accent("modal")) {
		t.Fatalf("expected fallback 'modal active' not to highlight 'modal' as a key: %q", helpLine)
	}
	if !strings.Contains(helpLine, colorPal.Dim("modal active")) && !strings.Contains(ansi.Strip(helpLine), "modal active") {
		t.Fatalf("expected 'modal active' in fallback help line: %q", helpLine)
	}
	if !strings.Contains(helpLine, colorPal.Dim(PadRight("modal active", mm.width))) {
		t.Fatalf("expected fallback 'modal active' rendered with Dim: %q", helpLine)
	}
}

func TestSidebarFocusColors(t *testing.T) {
	t.Parallel()
	colorPal := term.NewPaletteWithProfile(io.Discard, termenv.TrueColor)
	t1 := &stubTab{id: "display", title: "Display"}
	t2 := &stubTab{id: "bluetooth", title: "Bluetooth"}
	m, err := New(Config{Tabs: []Tab{t1, t2}, Palette: colorPal})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	m, _ = updateModel(t, m, tea.WindowSizeMsg{Width: 80, Height: 12})

	activeContent := PadRight(Truncate("▸ Display", m.sidebarWidth()), m.sidebarWidth())

	// Initially FocusSidebar: active row is AccentBold.
	sidebarRow := func(model Model) string {
		lines := strings.Split(model.View(), "\n")
		return lines[0]
	}
	if row := sidebarRow(m); !strings.Contains(row, colorPal.AccentBold(activeContent)) {
		t.Fatalf("FocusSidebar: expected active row AccentBold(%q) in %q", activeContent, row)
	}

	// Move to FocusContent: active row keeps ▸ and is Dim (not AccentBold).
	m, _ = updateModel(t, m, keyMsg("enter"))
	if row := sidebarRow(m); !strings.Contains(row, colorPal.Dim(activeContent)) {
		t.Fatalf("FocusContent: expected active row Dim(%q) in %q", activeContent, row)
	} else if strings.Contains(row, colorPal.AccentBold(activeContent)) {
		t.Fatalf("FocusContent: expected active row not to be AccentBold in %q", row)
	}

	// Return to FocusSidebar: active row returns to AccentBold.
	m, _ = updateModel(t, m, keyMsg("esc"))
	if row := sidebarRow(m); !strings.Contains(row, colorPal.AccentBold(activeContent)) {
		t.Fatalf("FocusSidebar (restored): expected active row AccentBold(%q) in %q", activeContent, row)
	}
}

func TestSelectionWidgets(t *testing.T) {
	t.Parallel()
	colorPal := term.NewPaletteWithProfile(io.Discard, termenv.TrueColor)
	plain := term.Plain()
	zero := term.Palette{}

	// StyleFocus
	if got := StyleFocus("item", true, colorPal); got != colorPal.AccentBold("item") {
		t.Fatalf("StyleFocus focused: got %q, want %q", got, colorPal.AccentBold("item"))
	}
	if got := StyleFocus("item", false, colorPal); got != colorPal.Dim("item") {
		t.Fatalf("StyleFocus unfocused: got %q, want %q", got, colorPal.Dim("item"))
	}
	for name, p := range map[string]term.Palette{"plain": plain, "zero": zero} {
		if got := StyleFocus("item", true, p); got != "item" {
			t.Fatalf("StyleFocus(%s, true): got %q, want %q", name, got, "item")
		}
		if got := StyleFocus("item", false, p); got != "item" {
			t.Fatalf("StyleFocus(%s, false): got %q, want %q", name, got, "item")
		}
	}

	// SelectionCursor
	if got := SelectionCursor(false, true, colorPal); got != "  " {
		t.Fatalf("SelectionCursor unselected: got %q, want %q", got, "  ")
	}
	if got := SelectionCursor(true, true, colorPal); got != colorPal.AccentBold("▸ ") {
		t.Fatalf("SelectionCursor focused: got %q, want %q", got, colorPal.AccentBold("▸ "))
	}
	if got := SelectionCursor(true, false, colorPal); got != colorPal.Dim("▸ ") {
		t.Fatalf("SelectionCursor unfocused: got %q, want %q", got, colorPal.Dim("▸ "))
	}
	if got := SelectionCursor(true, false, zero); got != "▸ " {
		t.Fatalf("SelectionCursor zero: got %q, want %q", got, "▸ ")
	}

	// StyleSelected
	if got := StyleSelected("name", false, true, colorPal); got != "name" {
		t.Fatalf("StyleSelected unselected: got %q, want %q", got, "name")
	}
	if got := StyleSelected("name", true, true, colorPal); got != colorPal.AccentBold("name") {
		t.Fatalf("StyleSelected focused: got %q, want %q", got, colorPal.AccentBold("name"))
	}
	if got := StyleSelected("name", true, false, colorPal); got != colorPal.Dim("name") {
		t.Fatalf("StyleSelected unfocused: got %q, want %q", got, colorPal.Dim("name"))
	}
	if got := StyleSelected("name", true, false, plain); got != "name" {
		t.Fatalf("StyleSelected plain: got %q, want %q", got, "name")
	}

	// RenderSelectable
	if got := RenderSelectable("row", false, true, colorPal); got != "  row" {
		t.Fatalf("RenderSelectable unselected: got %q, want %q", got, "  row")
	}
	if got := RenderSelectable("row", true, true, colorPal); got != colorPal.AccentBold("▸ row") {
		t.Fatalf("RenderSelectable focused: got %q, want %q", got, colorPal.AccentBold("▸ row"))
	}
	if got := RenderSelectable("row", true, false, colorPal); got != colorPal.Dim("▸ row") {
		t.Fatalf("RenderSelectable unfocused: got %q, want %q", got, colorPal.Dim("▸ row"))
	}
	if got := RenderSelectable("row", true, false, zero); got != "▸ row" {
		t.Fatalf("RenderSelectable zero: got %q, want %q", got, "▸ row")
	}

	// RenderSectionHeader
	if got := RenderSectionHeader("Paired", true, true, colorPal); got != colorPal.AccentBold("▸ Paired") {
		t.Fatalf("RenderSectionHeader active+focused: got %q, want %q", got, colorPal.AccentBold("▸ Paired"))
	}
	if got := RenderSectionHeader("Paired", true, false, colorPal); got != colorPal.Dim("▸ Paired") {
		t.Fatalf("RenderSectionHeader active+unfocused: got %q, want %q", got, colorPal.Dim("▸ Paired"))
	}
	if got := RenderSectionHeader("Paired", false, true, colorPal); got != colorPal.Dim("  Paired") {
		t.Fatalf("RenderSectionHeader inactive: got %q, want %q", got, colorPal.Dim("  Paired"))
	}
	for name, p := range map[string]term.Palette{"plain": plain, "zero": zero} {
		if got := RenderSectionHeader("Paired", true, false, p); got != "▸ Paired" {
			t.Fatalf("RenderSectionHeader(%s, active): got %q, want %q", name, got, "▸ Paired")
		}
		if got := RenderSectionHeader("Paired", false, true, p); got != "  Paired" {
			t.Fatalf("RenderSectionHeader(%s, inactive): got %q, want %q", name, got, "  Paired")
		}
	}
}
