// Package gsettings wraps the gsettings CLI.
package gsettings

import (
	"fmt"
	"strconv"
	"strings"

	"conf/internal/execx"
	"conf/internal/registry"
)

// Tool is the gsettings executable name.
const Tool = "gsettings"

// Client reads and writes GSettings keys.
type Client struct {
	r execx.Runner
}

// New returns a Client that runs gsettings through r.
func New(r execx.Runner) Client {
	return Client{r: r}
}

// Probe passes when gsettings is installed and schema exists.
func (c Client) Probe(schema string) registry.ProbeResult {
	if ok, _ := execx.HasCommand(c.r, Tool); !ok {
		return registry.Missing(Tool)
	}
	found, err := c.HasSchema(schema)
	if err != nil {
		return registry.Fail("gsettings unavailable: " + err.Error())
	}
	if !found {
		return registry.NotApplicable(schema + " schema not found")
	}
	return registry.OK(schema + " schema available")
}

// HasSchema reports whether schema is installed.
func (c Client) HasSchema(schema string) (bool, error) {
	return c.lists(schema, "list-schemas")
}

// HasKey reports whether schema defines key. The schema must exist.
func (c Client) HasKey(schema, key string) (bool, error) {
	return c.lists(key, "list-keys", schema)
}

func (c Client) lists(want string, args ...string) (bool, error) {
	out, err := c.r.Run(Tool, args...)
	if err != nil {
		return false, err
	}
	for line := range strings.Lines(out) {
		if strings.TrimSpace(line) == want {
			return true, nil
		}
	}
	return false, nil
}

// String reads a string or enum key without its GVariant quotes.
func (c Client) String(schema, key string) (string, error) {
	out, err := c.r.Run(Tool, "get", schema, key)
	return unquote(out), err
}

// Int reads an integer key, accepting typed output such as "uint32 300".
func (c Client) Int(schema, key string) (int, error) {
	out, err := c.r.Run(Tool, "get", schema, key)
	if err != nil {
		return 0, err
	}
	fields := strings.Fields(out)
	if len(fields) == 0 {
		return 0, fmt.Errorf("gsettings returned no value for %s %s", schema, key)
	}
	n, err := strconv.Atoi(fields[len(fields)-1])
	if err != nil {
		return 0, fmt.Errorf("parse %s %s: %w", schema, key, err)
	}
	return n, nil
}

// Bool reads a boolean key.
func (c Client) Bool(schema, key string) (bool, error) {
	out, err := c.r.Run(Tool, "get", schema, key)
	if err != nil {
		return false, err
	}
	on, err := strconv.ParseBool(strings.TrimSpace(out))
	if err != nil {
		return false, fmt.Errorf("parse %s %s: %w", schema, key, err)
	}
	return on, nil
}

// Set writes value, which gsettings converts to the key's type.
func (c Client) Set(schema, key, value string) error {
	_, err := c.r.Run(Tool, "set", schema, key, value)
	return err
}

// SetInt writes an integer key.
func (c Client) SetInt(schema, key string, value int) error {
	return c.Set(schema, key, strconv.Itoa(value))
}

// SetBool writes a boolean key.
func (c Client) SetBool(schema, key string, value bool) error {
	return c.Set(schema, key, strconv.FormatBool(value))
}

// unquote strips GVariant string quotes. GVariant prints double quotes when the text has a single one.
func unquote(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) < 2 || (s[0] != '\'' && s[0] != '"') || s[len(s)-1] != s[0] {
		return s
	}
	quote := s[:1]
	return strings.NewReplacer(`\\`, `\`, `\`+quote, quote).Replace(s[1 : len(s)-1])
}
