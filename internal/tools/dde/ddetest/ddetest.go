// Package ddetest fakes Deepin's D-Bus services behind busctl, for backend tests.
package ddetest

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Bus is a stateful execx.Runner.
type Bus struct {
	// Props holds property values by name, or by "path name" for one object.
	Props map[string]any
	// OnCall answers method calls; a nil value means an empty reply.
	OnCall func(path, method string, args []string) (any, error)
	// Calls records property writes and method calls.
	Calls []string
	// Down makes every service unowned.
	Down bool
}

// LookPath finds every tool.
func (b *Bus) LookPath(name string) (string, error) { return name, nil }

// Run emulates busctl.
func (b *Bus) Run(_ string, args ...string) (string, error) {
	args = slices.DeleteFunc(slices.Clone(args), func(a string) bool {
		return a == "--user" || a == "--json=short" || a == "--"
	})
	verb, path, member, rest := args[0], args[2], args[4], args[5:]
	if member == "NameHasOwner" {
		return reply([]any{!b.Down && !strings.HasPrefix(rest[1], "com.deepin")})
	}
	switch verb {
	case "get-property":
		v, ok := b.Props[path+" "+member]
		if !ok {
			v, ok = b.Props[member]
		}
		if !ok {
			return "", fmt.Errorf("unknown property %s", member)
		}
		return reply(v)
	case "set-property":
		b.Calls = append(b.Calls, member+" "+strings.Join(rest[1:], " "))
		var v any = rest[1]
		if rest[0] == "i" {
			n, err := strconv.Atoi(rest[1])
			if err != nil {
				return "", err
			}
			v = n
		}
		b.Props[member] = v
		return "", nil
	}
	b.Calls = append(b.Calls, strings.Join(append([]string{member}, rest...), " "))
	if b.OnCall == nil {
		return "", nil
	}
	v, err := b.OnCall(path, member, rest)
	if err != nil || v == nil {
		return "", err
	}
	return reply([]any{v})
}

func reply(data any) (string, error) {
	out, err := json.Marshal(map[string]any{"type": "x", "data": data})
	return string(out), err
}
