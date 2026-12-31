package dbusx

import "github.com/godbus/dbus/v5"

// VariantString extracts a string or dbus.ObjectPath property value.
func VariantString(props map[string]dbus.Variant, key string) string {
	v, ok := props[key]
	if !ok {
		return ""
	}
	switch val := v.Value().(type) {
	case string:
		return val
	case dbus.ObjectPath:
		return string(val)
	default:
		return ""
	}
}

// VariantBool extracts a bool property value.
func VariantBool(props map[string]dbus.Variant, key string) bool {
	v, ok := props[key]
	if !ok {
		return false
	}
	b, _ := v.Value().(bool)
	return b
}

// VariantBoolPtr extracts an optional bool property value.
func VariantBoolPtr(props map[string]dbus.Variant, key string) *bool {
	v, ok := props[key]
	if !ok {
		return nil
	}
	b, ok := v.Value().(bool)
	if !ok {
		return nil
	}
	return &b
}

// VariantByte extracts a byte property value, converting compatible integer types.
func VariantByte(props map[string]dbus.Variant, key string) byte {
	v, ok := props[key]
	if !ok {
		return 0
	}
	switch val := v.Value().(type) {
	case byte:
		return val
	case uint16:
		return byte(val)
	case uint32:
		return byte(val)
	case int32:
		if val >= 0 {
			return byte(val)
		}
	}
	return 0
}

// VariantByteOK strictly extracts a byte property value and reports whether it was present.
func VariantByteOK(props map[string]dbus.Variant, key string) (byte, bool) {
	v, ok := props[key]
	if !ok {
		return 0, false
	}
	b, ok := v.Value().(byte)
	return b, ok
}

// VariantBytes extracts a []byte property value.
func VariantBytes(props map[string]dbus.Variant, key string) []byte {
	v, ok := props[key]
	if !ok {
		return nil
	}
	b, _ := v.Value().([]byte)
	return b
}

// VariantUint16 extracts a uint16 property value, converting compatible integer types.
func VariantUint16(props map[string]dbus.Variant, key string) uint16 {
	v, ok := props[key]
	if !ok {
		return 0
	}
	switch val := v.Value().(type) {
	case uint16:
		return val
	case uint32:
		return uint16(val)
	case byte:
		return uint16(val)
	}
	return 0
}

// VariantUint32 extracts a uint32 property value, converting compatible integer types.
func VariantUint32(props map[string]dbus.Variant, key string) uint32 {
	v, ok := props[key]
	if !ok {
		return 0
	}
	switch val := v.Value().(type) {
	case uint32:
		return val
	case uint16:
		return uint32(val)
	case int32:
		if val >= 0 {
			return uint32(val)
		}
	case uint64:
		return uint32(val)
	}
	return 0
}

// VariantUint64 extracts a uint64 property value, converting compatible integer types.
func VariantUint64(props map[string]dbus.Variant, key string) uint64 {
	v, ok := props[key]
	if !ok {
		return 0
	}
	switch val := v.Value().(type) {
	case uint64:
		return val
	case uint32:
		return uint64(val)
	case int64:
		if val >= 0 {
			return uint64(val)
		}
	}
	return 0
}

// VariantInt16 extracts an int16 property value, converting compatible integer types.
func VariantInt16(props map[string]dbus.Variant, key string) int16 {
	v, ok := props[key]
	if !ok {
		return 0
	}
	switch val := v.Value().(type) {
	case int16:
		return val
	case int32:
		return int16(val)
	}
	return 0
}

// VariantInt64 extracts an int64 property value, converting compatible integer types.
func VariantInt64(props map[string]dbus.Variant, key string) int64 {
	v, ok := props[key]
	if !ok {
		return 0
	}
	switch val := v.Value().(type) {
	case int64:
		return val
	case int32:
		return int64(val)
	case uint64:
		return int64(val)
	}
	return 0
}

// VariantStringSlice extracts a []string property value. Missing, nil, or incompatible
// values return an empty non-nil slice. Existing []string slices are copied.
func VariantStringSlice(props map[string]dbus.Variant, key string) []string {
	v, ok := props[key]
	if !ok {
		return []string{}
	}
	switch val := v.Value().(type) {
	case []string:
		if val == nil {
			return []string{}
		}
		out := make([]string, len(val))
		copy(out, val)
		return out
	case []any:
		out := make([]string, 0, len(val))
		for _, item := range val {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return []string{}
	}
}
