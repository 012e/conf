package layoutcanvas

import (
	"io"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/muesli/termenv"

	"conf/internal/domain"
	"conf/internal/term"
)

type fakeArranger struct {
	screens []domain.DisplayScreen
	applied [][]domain.DisplayScreen
}

func (f *fakeArranger) GetLayout(bool) ([]domain.DisplayScreen, error) {
	return CloneScreens(f.screens), nil
}

func (f *fakeArranger) ApplyLayout(screens []domain.DisplayScreen, _ bool) error {
	f.applied = append(f.applied, CloneScreens(screens))
	return nil
}

func sampleScreens() []domain.DisplayScreen {
	return []domain.DisplayScreen{
		{Name: "eDP-1", Enabled: true, Primary: true, X: 0, Y: 360, Width: 1920, Height: 1080, Rotate: "normal"},
		{Name: "DP-1", Enabled: true, Primary: false, X: 1920, Y: 0, Width: 2560, Height: 1440, Rotate: "normal"},
		{Name: "HDMI-1", Enabled: false, Primary: false, X: 0, Y: 0, Width: 1920, Height: 1080, Rotate: "normal"},
	}
}

func TestRenderStaticAndSnap(t *testing.T) {
	t.Parallel()
	screens := sampleScreens()
	out := RenderStatic(screens, 76, term.Plain())
	for _, want := range []string{"eDP-1 *", "DP-1", "1920x1080", "2560x1440", "off: HDMI-1"} {
		if !strings.Contains(out, want) {
			t.Errorf("static layout missing %q:\n%s", want, out)
		}
	}

	// Snap near sibling edge.
	screens[1].X = 1950
	screens[1].Y = 390
	SnapScreen(screens, 1, DefaultSnap)
	if screens[1].X != 1920 || screens[1].Y != 360 {
		t.Fatalf("expected DP-1 to snap to (1920, 360), got (%d, %d)", screens[1].X, screens[1].Y)
	}
}

func TestStandaloneConfirmAndRevert(t *testing.T) {
	t.Parallel()
	arr := &fakeArranger{screens: sampleScreens()}
	m := New(arr, arr.screens, term.Plain(), Options{ShowHeader: true, ShowHelp: true})

	// Rotate eDP-1, apply, then revert via 'n'.
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	m = updated.(Model)
	if m.screens[0].Rotate != "right" {
		t.Fatalf("expected eDP-1 rotate right, got %q", m.screens[0].Rotate)
	}

	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	if !m.InConfirm() {
		t.Fatalf("expected InConfirm() after enter")
	}
	if len(arr.applied) != 1 {
		t.Fatalf("expected 1 apply call, got %d", len(arr.applied))
	}

	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	m = updated.(Model)
	if m.InConfirm() {
		t.Fatalf("expected exit confirm after revert")
	}
	if len(arr.applied) != 2 {
		t.Fatalf("expected revert apply call, got %d total", len(arr.applied))
	}
	if arr.applied[1][0].Rotate != "normal" {
		t.Fatalf("expected original layout reverted, got %+v", arr.applied[1][0])
	}

	// Apply again and confirm with 'y'.
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	m = updated.(Model)
	if !m.Applied() || cmd == nil {
		t.Fatalf("expected applied=true and quit cmd on 'y'")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatalf("expected tea.QuitMsg in standalone mode, got %T", cmd())
	}
}

func TestStandaloneExitQuits(t *testing.T) {
	t.Parallel()
	arr := &fakeArranger{screens: sampleScreens()}
	m := New(arr, arr.screens, term.Plain(), Options{ShowHeader: true, ShowHelp: true})
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}})
	if cmd == nil {
		t.Fatalf("expected quit cmd on 'q'")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatalf("expected tea.QuitMsg on 'q', got %T", cmd())
	}
	if !strings.Contains(m.HelpLine(), "q quit") {
		t.Fatalf("unexpected standalone HelpLine: %q", m.HelpLine())
	}
}

func TestStandaloneMouseSelectDragAndOffTray(t *testing.T) {
	t.Parallel()
	arr := &fakeArranger{screens: sampleScreens()}
	m := New(arr, arr.screens, term.Plain(), Options{ShowHeader: true, ShowHelp: true})

	// Render once to ensure layout stays consistent with hit zones.
	_ = m.View()

	var dpBox boxRect
	for _, b := range m.proj.boxes {
		if b.idx == 1 {
			dpBox = b
		}
	}
	startX := dpBox.x + dpBox.w/2 + 1
	startY := dpBox.y + dpBox.h/2 + 2

	updated, _ := m.Update(tea.MouseMsg{X: startX, Y: startY, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	m = updated.(Model)
	if m.selected != 1 || !m.IsDragging() {
		t.Fatalf("expected DP-1 selected and dragging, got sel=%d dragging=%v", m.selected, m.IsDragging())
	}

	// Drag down a few rows.
	updated, _ = m.Update(tea.MouseMsg{X: startX, Y: startY + 2, Action: tea.MouseActionMotion, Button: tea.MouseButtonLeft})
	m = updated.(Model)
	if m.screens[1].Y == 0 {
		t.Fatalf("expected DP-1 Y to change on drag, still 0")
	}

	updated, _ = m.Update(tea.MouseMsg{X: startX, Y: startY + 2, Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft})
	m = updated.(Model)
	if m.IsDragging() {
		t.Fatalf("expected dragging=false after release")
	}

	// Click disabled HDMI-1 in the off tray.
	if len(m.offTrayHits) != 1 {
		t.Fatalf("expected 1 off tray hit, got %+v", m.offTrayHits)
	}
	hit := m.offTrayHits[0]
	updated, _ = m.Update(tea.MouseMsg{X: hit.start, Y: m.offTrayRow, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	m = updated.(Model)
	if m.selected != 2 {
		t.Fatalf("expected HDMI-1 (idx 2) selected from off tray, got %d", m.selected)
	}
}

func TestNudgeMovesPastEdge(t *testing.T) {
	t.Parallel()
	arr := &fakeArranger{screens: sampleScreens()}
	m := New(arr, arr.screens, term.Plain(), Options{ShowHeader: true, ShowHelp: true})

	// Select DP-1 (flush against eDP-1's right edge at X=1920).
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m = updated.(Model)
	if m.selected != 1 {
		t.Fatalf("expected DP-1 (idx 1) selected, got %d", m.selected)
	}

	// Nudge left by moveStep (80px): must move to X=1840 and flag overlap,
	// rather than snapping back to 1920.
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'h'}})
	m = updated.(Model)
	if m.screens[1].X != 1840 {
		t.Fatalf("expected DP-1 X=1840 after left nudge, got %d", m.screens[1].X)
	}
	if len(m.proj.overlap) == 0 {
		t.Fatalf("expected overlap detected after nudging DP-1 into eDP-1")
	}

	// Nudge right by moveStep (80px): returns to X=1920 with no overlap.
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'l'}})
	m = updated.(Model)
	if m.screens[1].X != 1920 {
		t.Fatalf("expected DP-1 X=1920 after right nudge, got %d", m.screens[1].X)
	}
	if len(m.proj.overlap) != 0 {
		t.Fatalf("expected no overlap after returning DP-1 to X=1920, got %v", m.proj.overlap)
	}
}

func TestConfirmTimeoutReverts(t *testing.T) {
	t.Parallel()
	arr := &fakeArranger{screens: sampleScreens()}
	m := New(arr, arr.screens, term.Plain(), Options{ShowHeader: true, ShowHelp: true})

	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	for range ConfirmSeconds {
		updated, _ = m.Update(tickMsg{})
		m = updated.(Model)
	}
	if m.InConfirm() || len(arr.applied) != 2 || !strings.Contains(m.status, "reverted") {
		t.Fatalf("expected timeout revert: inConfirm=%v applied=%d status=%q", m.InConfirm(), len(arr.applied), m.status)
	}
}

func TestEmbeddedAppliedAndExitMsgs(t *testing.T) {
	t.Parallel()
	arr := &fakeArranger{screens: sampleScreens()}
	m := New(arr, arr.screens, term.Plain(), Options{Embedded: true, ShowHeader: false, ShowHelp: false})

	if !strings.Contains(m.HelpLine(), "esc back") {
		t.Fatalf("unexpected embedded HelpLine: %q", m.HelpLine())
	}

	// Exit in edit mode emits ExitMsg, never QuitMsg.
	for _, key := range []tea.KeyMsg{
		{Type: tea.KeyEsc},
		{Type: tea.KeyRunes, Runes: []rune{'q'}},
		{Type: tea.KeyCtrlC},
	} {
		_, cmd := m.Update(key)
		if cmd == nil {
			t.Fatalf("expected ExitMsg cmd for %q", key.String())
		}
		if _, ok := cmd().(ExitMsg); !ok {
			t.Fatalf("expected ExitMsg for %q, got %T", key.String(), cmd())
		}
	}

	// Rotate, apply, confirm emits AppliedMsg and resets modeEdit.
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	m = updated.(Model)
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	if !m.InConfirm() {
		t.Fatalf("expected InConfirm() after enter")
	}

	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	m = updated.(Model)
	if m.InConfirm() || !m.Applied() || m.status != "applied display layout" || m.isErr {
		t.Fatalf("unexpected state after embedded confirm: inConfirm=%v applied=%v status=%q isErr=%v",
			m.InConfirm(), m.Applied(), m.status, m.isErr)
	}
	if cmd == nil {
		t.Fatalf("expected AppliedMsg cmd")
	}
	msg, ok := cmd().(AppliedMsg)
	if !ok {
		t.Fatalf("expected AppliedMsg, got %T", cmd())
	}
	if len(msg.Screens) != 3 || msg.Screens[0].Rotate != "right" {
		t.Fatalf("unexpected AppliedMsg screens: %+v", msg.Screens)
	}
	// Original should now be updated to the applied layout so a subsequent revert restores it.
	if m.original[0].Rotate != "right" {
		t.Fatalf("expected original updated after embedded apply, got %q", m.original[0].Rotate)
	}

	// Verify View omits header and help when ShowHeader/ShowHelp are false.
	view := m.View()
	if strings.Contains(view, "display arrange") {
		t.Fatalf("expected header omitted when ShowHeader=false:\n%s", view)
	}
	if strings.Contains(view, "drag/hjkl move") {
		t.Fatalf("expected help omitted when ShowHelp=false:\n%s", view)
	}
}

func TestEmbeddedSetOriginMouseOffset(t *testing.T) {
	t.Parallel()
	arr := &fakeArranger{screens: sampleScreens()}
	m := New(arr, arr.screens, term.Plain(), Options{Embedded: true, ShowHeader: false, ShowHelp: false})
	m.SetSize(78, 22)
	m.SetOrigin(4, 3)

	var dpBox boxRect
	for _, b := range m.proj.boxes {
		if b.idx == 1 {
			dpBox = b
		}
	}
	// With ShowHeader=false (headerOffset=0), canvas interior starts at originX+1, originY+1.
	startX := 4 + 1 + dpBox.x + dpBox.w/2
	startY := 3 + 1 + dpBox.y + dpBox.h/2

	updated, _ := m.Update(tea.MouseMsg{X: startX, Y: startY, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	m = updated.(Model)
	if m.selected != 1 || !m.IsDragging() {
		t.Fatalf("expected DP-1 selected and dragging with origin offset, got sel=%d dragging=%v", m.selected, m.IsDragging())
	}

	updated, _ = m.Update(tea.MouseMsg{X: startX, Y: startY, Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft})
	m = updated.(Model)
	if m.IsDragging() {
		t.Fatalf("expected dragging=false after release")
	}

	// Click disabled HDMI-1 in the off tray using origin offset.
	// offRow = originY + headerOffset(0) + 2 + proj.height.
	offRow := 3 + 0 + 2 + m.proj.height
	if len(m.offTrayHits) != 1 {
		t.Fatalf("expected 1 off tray hit, got %+v", m.offTrayHits)
	}
	hit := m.offTrayHits[0]
	updated, _ = m.Update(tea.MouseMsg{X: 4 + hit.start, Y: offRow, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	m = updated.(Model)
	if m.selected != 2 {
		t.Fatalf("expected HDMI-1 (idx 2) selected from offset off tray, got %d", m.selected)
	}
}

func TestViewColorsHelpLineKeys(t *testing.T) {
	t.Parallel()
	colorPal := term.NewPaletteWithProfile(io.Discard, termenv.TrueColor)
	arr := &fakeArranger{screens: sampleScreens()}
	m := New(arr, arr.screens, colorPal, Options{ShowHeader: true, ShowHelp: true})

	view := m.View()
	for _, key := range []string{"drag/hjkl", "tab", "r", "p", "space", "enter", "q"} {
		if want := colorPal.Accent(key); !strings.Contains(view, want) {
			t.Fatalf("expected Accent-styled key %q in view:\n%s", key, view)
		}
	}
	for _, desc := range []string{" move", " quit"} {
		if want := colorPal.Dim(desc); !strings.Contains(view, want) {
			t.Fatalf("expected Dim-styled desc %q in view:\n%s", desc, view)
		}
	}
}
