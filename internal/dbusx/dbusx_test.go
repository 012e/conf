package dbusx

import (
	"slices"
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestVariantString(t *testing.T) {
	t.Parallel()
	props := map[string]dbus.Variant{
		"str":  dbus.MakeVariant("hello"),
		"path": dbus.MakeVariant(dbus.ObjectPath("/org/example/Obj")),
		"int":  dbus.MakeVariant(42),
	}

	if got := VariantString(props, "str"); got != "hello" {
		t.Fatalf("got %q, want %q", got, "hello")
	}
	if got := VariantString(props, "path"); got != "/org/example/Obj" {
		t.Fatalf("got %q, want %q", got, "/org/example/Obj")
	}
	if got := VariantString(props, "int"); got != "" {
		t.Fatalf("got %q, want empty", got)
	}
	if got := VariantString(props, "missing"); got != "" {
		t.Fatalf("got %q, want empty", got)
	}
}

func TestVariantBoolAndBoolPtr(t *testing.T) {
	t.Parallel()
	props := map[string]dbus.Variant{
		"true":  dbus.MakeVariant(true),
		"false": dbus.MakeVariant(false),
		"str":   dbus.MakeVariant("true"),
	}

	if !VariantBool(props, "true") {
		t.Fatal("expected true")
	}
	if VariantBool(props, "false") {
		t.Fatal("expected false")
	}
	if VariantBool(props, "str") {
		t.Fatal("expected false for wrong type")
	}
	if VariantBool(props, "missing") {
		t.Fatal("expected false for missing key")
	}

	if p := VariantBoolPtr(props, "true"); p == nil || !*p {
		t.Fatalf("got %v, want pointer to true", p)
	}
	if p := VariantBoolPtr(props, "false"); p == nil || *p {
		t.Fatalf("got %v, want pointer to false", p)
	}
	if p := VariantBoolPtr(props, "str"); p != nil {
		t.Fatalf("got %v, want nil for wrong type", p)
	}
	if p := VariantBoolPtr(props, "missing"); p != nil {
		t.Fatalf("got %v, want nil for missing key", p)
	}
}

func TestVariantByteAndByteOK(t *testing.T) {
	t.Parallel()
	props := map[string]dbus.Variant{
		"b":   dbus.MakeVariant(byte(7)),
		"u16": dbus.MakeVariant(uint16(12)),
		"u32": dbus.MakeVariant(uint32(34)),
		"i32": dbus.MakeVariant(int32(56)),
		"neg": dbus.MakeVariant(int32(-5)),
		"str": dbus.MakeVariant("x"),
	}

	if got := VariantByte(props, "b"); got != 7 {
		t.Fatalf("got %d, want 7", got)
	}
	if got := VariantByte(props, "u16"); got != 12 {
		t.Fatalf("got %d, want 12", got)
	}
	if got := VariantByte(props, "u32"); got != 34 {
		t.Fatalf("got %d, want 34", got)
	}
	if got := VariantByte(props, "i32"); got != 56 {
		t.Fatalf("got %d, want 56", got)
	}
	if got := VariantByte(props, "neg"); got != 0 {
		t.Fatalf("got %d, want 0 for negative int32", got)
	}
	if got := VariantByte(props, "str"); got != 0 {
		t.Fatalf("got %d, want 0 for string", got)
	}
	if got := VariantByte(props, "missing"); got != 0 {
		t.Fatalf("got %d, want 0 for missing", got)
	}

	if got, ok := VariantByteOK(props, "b"); !ok || got != 7 {
		t.Fatalf("got (%d, %v), want (7, true)", got, ok)
	}
	if got, ok := VariantByteOK(props, "u16"); ok || got != 0 {
		t.Fatalf("got (%d, %v), want (0, false) for non-byte", got, ok)
	}
	if got, ok := VariantByteOK(props, "missing"); ok || got != 0 {
		t.Fatalf("got (%d, %v), want (0, false) for missing", got, ok)
	}
}

func TestVariantBytes(t *testing.T) {
	t.Parallel()
	props := map[string]dbus.Variant{
		"bytes": dbus.MakeVariant([]byte{1, 2, 3}),
		"str":   dbus.MakeVariant("abc"),
	}

	if got := VariantBytes(props, "bytes"); !slices.Equal(got, []byte{1, 2, 3}) {
		t.Fatalf("got %v, want [1 2 3]", got)
	}
	if got := VariantBytes(props, "str"); got != nil {
		t.Fatalf("got %v, want nil", got)
	}
	if got := VariantBytes(props, "missing"); got != nil {
		t.Fatalf("got %v, want nil", got)
	}
}

func TestVariantIntegers(t *testing.T) {
	t.Parallel()
	props := map[string]dbus.Variant{
		"b":   dbus.MakeVariant(byte(5)),
		"u16": dbus.MakeVariant(uint16(16)),
		"u32": dbus.MakeVariant(uint32(32)),
		"u64": dbus.MakeVariant(uint64(64)),
		"i16": dbus.MakeVariant(int16(-16)),
		"i32": dbus.MakeVariant(int32(30)),
		"neg": dbus.MakeVariant(int32(-30)),
		"i64": dbus.MakeVariant(int64(60)),
		"n64": dbus.MakeVariant(int64(-60)),
		"str": dbus.MakeVariant("no"),
	}

	if got := VariantUint16(props, "u16"); got != 16 {
		t.Fatalf("VariantUint16 u16: got %d, want 16", got)
	}
	if got := VariantUint16(props, "u32"); got != 32 {
		t.Fatalf("VariantUint16 u32: got %d, want 32", got)
	}
	if got := VariantUint16(props, "b"); got != 5 {
		t.Fatalf("VariantUint16 b: got %d, want 5", got)
	}
	if got := VariantUint16(props, "str"); got != 0 {
		t.Fatalf("VariantUint16 str: got %d, want 0", got)
	}
	if got := VariantUint16(props, "missing"); got != 0 {
		t.Fatalf("VariantUint16 missing: got %d, want 0", got)
	}

	if got := VariantUint32(props, "u32"); got != 32 {
		t.Fatalf("VariantUint32 u32: got %d, want 32", got)
	}
	if got := VariantUint32(props, "u16"); got != 16 {
		t.Fatalf("VariantUint32 u16: got %d, want 16", got)
	}
	if got := VariantUint32(props, "i32"); got != 30 {
		t.Fatalf("VariantUint32 i32: got %d, want 30", got)
	}
	if got := VariantUint32(props, "neg"); got != 0 {
		t.Fatalf("VariantUint32 neg: got %d, want 0", got)
	}
	if got := VariantUint32(props, "u64"); got != 64 {
		t.Fatalf("VariantUint32 u64: got %d, want 64", got)
	}
	if got := VariantUint32(props, "str"); got != 0 {
		t.Fatalf("VariantUint32 str: got %d, want 0", got)
	}
	if got := VariantUint32(props, "missing"); got != 0 {
		t.Fatalf("VariantUint32 missing: got %d, want 0", got)
	}

	if got := VariantUint64(props, "u64"); got != 64 {
		t.Fatalf("VariantUint64 u64: got %d, want 64", got)
	}
	if got := VariantUint64(props, "u32"); got != 32 {
		t.Fatalf("VariantUint64 u32: got %d, want 32", got)
	}
	if got := VariantUint64(props, "i64"); got != 60 {
		t.Fatalf("VariantUint64 i64: got %d, want 60", got)
	}
	if got := VariantUint64(props, "n64"); got != 0 {
		t.Fatalf("VariantUint64 n64: got %d, want 0", got)
	}
	if got := VariantUint64(props, "str"); got != 0 {
		t.Fatalf("VariantUint64 str: got %d, want 0", got)
	}
	if got := VariantUint64(props, "missing"); got != 0 {
		t.Fatalf("VariantUint64 missing: got %d, want 0", got)
	}

	if got := VariantInt16(props, "i16"); got != -16 {
		t.Fatalf("VariantInt16 i16: got %d, want -16", got)
	}
	if got := VariantInt16(props, "i32"); got != 30 {
		t.Fatalf("VariantInt16 i32: got %d, want 30", got)
	}
	if got := VariantInt16(props, "str"); got != 0 {
		t.Fatalf("VariantInt16 str: got %d, want 0", got)
	}
	if got := VariantInt16(props, "missing"); got != 0 {
		t.Fatalf("VariantInt16 missing: got %d, want 0", got)
	}

	if got := VariantInt64(props, "i64"); got != 60 {
		t.Fatalf("VariantInt64 i64: got %d, want 60", got)
	}
	if got := VariantInt64(props, "i32"); got != 30 {
		t.Fatalf("VariantInt64 i32: got %d, want 30", got)
	}
	if got := VariantInt64(props, "u64"); got != 64 {
		t.Fatalf("VariantInt64 u64: got %d, want 64", got)
	}
	if got := VariantInt64(props, "str"); got != 0 {
		t.Fatalf("VariantInt64 str: got %d, want 0", got)
	}
	if got := VariantInt64(props, "missing"); got != 0 {
		t.Fatalf("VariantInt64 missing: got %d, want 0", got)
	}
}

func TestVariantStringSlice(t *testing.T) {
	t.Parallel()
	orig := []string{"a", "b"}
	var nilSlice []string
	props := map[string]dbus.Variant{
		"ss":    dbus.MakeVariant(orig),
		"nil":   dbus.MakeVariant(nilSlice),
		"any":   dbus.MakeVariant([]any{"x", 123, "y"}),
		"empty": dbus.MakeVariant([]string{}),
		"int":   dbus.MakeVariant(1),
	}

	got := VariantStringSlice(props, "ss")
	if !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("got %v, want [a b]", got)
	}
	got[0] = "modified"
	if orig[0] != "a" {
		t.Fatal("expected returned slice to be a copy")
	}

	if got := VariantStringSlice(props, "any"); !slices.Equal(got, []string{"x", "y"}) {
		t.Fatalf("got %v, want [x y]", got)
	}

	for _, key := range []string{"nil", "empty", "int", "missing"} {
		got := VariantStringSlice(props, key)
		if got == nil {
			t.Fatalf("key %q: got nil, want non-nil empty slice", key)
		}
		if len(got) != 0 {
			t.Fatalf("key %q: got %v, want empty", key, got)
		}
	}
}

func TestConnectAndDialAddressErrors(t *testing.T) {
	t.Parallel()

	conn, err := ConnectAddress("unix:path=/nonexistent/conf-dbusx-test.sock")
	if err == nil {
		_ = conn.Close()
		t.Fatal("expected error connecting to nonexistent socket")
	}

	dial := DialAddress("invalid-address")
	conn, err = dial()
	if err == nil {
		_ = conn.Close()
		t.Fatal("expected error dialing invalid address")
	}
}
