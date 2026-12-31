package bluetooth_test

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"conf/internal/domain"
	"conf/internal/tui"
	"conf/internal/tui/tabs/bluetooth"
)

func TestAuthModals(t *testing.T) {
	t.Parallel()

	t.Run("confirm passkey", func(t *testing.T) {
		t.Parallel()
		mgr := newFakeManager(defaultAdapters())
		tab := newTestTab(t, mgr, "")
		modal := tab.(tui.ModalTab)
		reply := make(chan domain.BluetoothAuthResponse, 1)
		tab.Update(bluetooth.AuthRequestMsg(domain.BluetoothAuthRequest{
			Kind:    domain.BluetoothAuthConfirmPasskey,
			Device:  "AA:BB:CC:DD:EE:FF",
			Passkey: 42,
			Reply:   reply,
		}))
		if !modal.CapturesKeys() {
			t.Fatalf("expected CapturesKeys during passkey confirmation")
		}
		if view := tab.View(80, 24); !strings.Contains(view, "000042") {
			t.Fatalf("expected zero-padded passkey, got:\n%s", view)
		}
		tab.Update(keyType(tea.KeyEnter)) // default Yes
		resp := <-reply
		if !resp.Accepted || resp.Canceled {
			t.Fatalf("expected accepted, got %+v", resp)
		}
		if modal.CapturesKeys() {
			t.Fatalf("expected CapturesKeys false after confirm")
		}
	})

	t.Run("enter pin validation and submit", func(t *testing.T) {
		t.Parallel()
		mgr := newFakeManager(defaultAdapters())
		tab := newTestTab(t, mgr, "")
		modal := tab.(tui.ModalTab)
		reply := make(chan domain.BluetoothAuthResponse, 1)
		tab.Update(bluetooth.AuthRequestMsg(domain.BluetoothAuthRequest{
			Kind:   domain.BluetoothAuthEnterPinCode,
			Device: "AA:BB:CC:DD:EE:FF",
			Reply:  reply,
		}))
		// Empty PIN stays open with a validation message.
		tab.Update(keyType(tea.KeyEnter))
		if !modal.CapturesKeys() {
			t.Fatalf("expected modal open after empty PIN submit")
		}
		if view := tab.View(80, 24); !strings.Contains(strings.ToLower(view), "pin") {
			t.Fatalf("expected PIN validation message in view, got:\n%s", view)
		}
		// Too long PIN stays open with length validation error.
		typeString(tab, "12345678901234567")
		tab.Update(keyType(tea.KeyEnter))
		if !modal.CapturesKeys() {
			t.Fatalf("expected modal open after overly long PIN submit")
		}
		if view := tab.View(80, 24); !strings.Contains(view, "16") {
			t.Fatalf("expected length validation error mentioning 16, got:\n%s", view)
		}
		tab.Update(keyType(tea.KeyBackspace))
		tab.Update(keyType(tea.KeyTab)) // focus Submit
		tab.Update(keyType(tea.KeyEnter))
		resp := <-reply
		if !resp.Accepted || resp.PinCode != "1234567890123456" {
			t.Fatalf("unexpected PIN response: %+v", resp)
		}
		if modal.CapturesKeys() {
			t.Fatalf("expected modal closed after valid PIN submit")
		}
	})

	t.Run("enter passkey validation and submit", func(t *testing.T) {
		t.Parallel()
		mgr := newFakeManager(defaultAdapters())
		tab := newTestTab(t, mgr, "")
		modal := tab.(tui.ModalTab)
		reply := make(chan domain.BluetoothAuthResponse, 1)
		tab.Update(bluetooth.AuthRequestMsg(domain.BluetoothAuthRequest{
			Kind:   domain.BluetoothAuthEnterPasskey,
			Device: "AA:BB:CC:DD:EE:FF",
			Reply:  reply,
		}))
		typeString(tab, "abc")
		tab.Update(keyType(tea.KeyEnter))
		if !modal.CapturesKeys() {
			t.Fatalf("expected modal open after invalid passkey submit")
		}
		if view := tab.View(80, 24); !strings.Contains(strings.ToLower(view), "passkey") && !strings.Contains(view, "000000") {
			t.Fatalf("expected passkey validation message in view, got:\n%s", view)
		}
		for range 3 {
			tab.Update(keyType(tea.KeyBackspace))
		}
		typeString(tab, "123456")
		tab.Update(keyType(tea.KeyEnter))
		resp := <-reply
		if !resp.Accepted || resp.Passkey != 123456 {
			t.Fatalf("unexpected passkey response: %+v", resp)
		}
		if modal.CapturesKeys() {
			t.Fatalf("expected modal closed after valid passkey submit")
		}
	})

	t.Run("display pin dismiss", func(t *testing.T) {
		t.Parallel()
		mgr := newFakeManager(defaultAdapters())
		tab := newTestTab(t, mgr, "")
		modal := tab.(tui.ModalTab)
		reply := make(chan domain.BluetoothAuthResponse, 1)
		tab.Update(bluetooth.AuthRequestMsg(domain.BluetoothAuthRequest{
			Kind:    domain.BluetoothAuthDisplayPinCode,
			Device:  "AA:BB:CC:DD:EE:FF",
			PinCode: "9876",
			Reply:   reply,
		}))
		if view := tab.View(80, 24); !strings.Contains(view, "9876") {
			t.Fatalf("expected PIN in view, got:\n%s", view)
		}
		tab.Update(keyType(tea.KeyEsc))
		resp := <-reply
		if !resp.Canceled || modal.CapturesKeys() {
			t.Fatalf("expected canceled and modal closed, got %+v", resp)
		}
	})

	t.Run("display passkey cancel", func(t *testing.T) {
		t.Parallel()
		mgr := newFakeManager(defaultAdapters())
		tab := newTestTab(t, mgr, "")
		modal := tab.(tui.ModalTab)
		reply := make(chan domain.BluetoothAuthResponse, 1)
		tab.Update(bluetooth.AuthRequestMsg(domain.BluetoothAuthRequest{
			Kind:    domain.BluetoothAuthDisplayPasskey,
			Device:  "AA:BB:CC:DD:EE:FF",
			Passkey: 555,
			Entered: 3,
			Reply:   reply,
		}))
		view := tab.View(80, 24)
		if !strings.Contains(view, "000555") || !strings.Contains(view, "3") {
			t.Fatalf("expected passkey and entered count, got:\n%s", view)
		}
		tab.Update(keyType(tea.KeyEsc))
		resp := <-reply
		if !resp.Canceled || modal.CapturesKeys() {
			t.Fatalf("expected canceled and modal closed, got %+v", resp)
		}
	})
}
