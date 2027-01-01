// Package xfconf wraps the xfconf-query CLI, which reads and writes Xfce's settings.
package xfconf

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"conf/internal/execx"
	"conf/internal/registry"
)

// Tool is the xfconf-query executable name.
const Tool = "xfconf-query"

// Client reads and writes xfconf properties.
type Client struct {
	r execx.Runner
}

// New returns a Client that runs xfconf-query through r.
func New(r execx.Runner) Client {
	return Client{r: r}
}

// Probe passes when xfconf-query is installed. Its daemon starts on demand.
func Probe(r execx.Runner) registry.ProbeResult {
	if ok, _ := execx.HasCommand(r, Tool); !ok {
		return registry.Missing(Tool)
	}
	return registry.OK("xfconf available")
}

// List returns the property names of channel, which is empty when the channel does not exist.
func (c Client) List(channel string) ([]string, error) {
	out, err := c.r.Run(Tool, "-c", channel, "-l")
	if err != nil {
		return nil, err
	}
	var names []string
	for line := range strings.SplitSeq(out, "\n") {
		if line = strings.TrimSpace(line); strings.HasPrefix(line, "/") {
			names = append(names, line)
		}
	}
	return names, nil
}

// get returns the raw output for a property, and false when it is unset.
func (c Client) get(channel, property string) (string, bool, error) {
	out, err := c.r.Run(Tool, "-c", channel, "-p", property)
	if err == nil {
		return strings.TrimSuffix(out, "\n"), true, nil
	}
	// The error text is translated, so ask whether the property exists instead.
	names, listErr := c.List(channel)
	if listErr != nil || slices.Contains(names, property) {
		return "", false, err
	}
	return "", false, nil
}

// String reads a property, returning def when it is unset.
func (c Client) String(channel, property, def string) (string, error) {
	out, ok, err := c.get(channel, property)
	if err != nil || !ok {
		return def, err
	}
	return out, nil
}

// Int reads an integer property, returning def when it is unset.
func (c Client) Int(channel, property string, def int) (int, error) {
	raw, ok, err := c.get(channel, property)
	if err != nil || !ok {
		return def, err
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("parse xfconf %s %s: %w", channel, property, err)
	}
	return n, nil
}

// Bool reads a boolean property, returning def when it is unset.
func (c Client) Bool(channel, property string, def bool) (bool, error) {
	raw, ok, err := c.get(channel, property)
	if err != nil || !ok {
		return def, err
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("parse xfconf %s %s: %w", channel, property, err)
	}
	return v, nil
}

// Array reads an array property, returning nil when it is unset.
func (c Client) Array(channel, property string) ([]string, error) {
	out, ok, err := c.get(channel, property)
	if err != nil || !ok {
		return nil, err
	}
	// A translated "Value is an array with N items:" line and a blank line precede the items.
	_, items, found := strings.Cut(out, "\n\n")
	if !found {
		return nil, fmt.Errorf("xfconf %s %s is not an array", channel, property)
	}
	return strings.Split(items, "\n"), nil
}

// set creates the property or overwrites it, including its type.
func (c Client) set(channel, property string, args ...string) error {
	_, err := c.r.Run(Tool, append([]string{"-c", channel, "-p", property, "-n"}, args...)...)
	return err
}

func (c Client) setValue(channel, property, typ, value string) error {
	// The "=" form keeps values that start with a dash from being read as options.
	return c.set(channel, property, "-t", typ, "--set="+value)
}

// SetString writes a string property.
func (c Client) SetString(channel, property, value string) error {
	return c.setValue(channel, property, "string", value)
}

// SetInt writes a signed integer property.
func (c Client) SetInt(channel, property string, value int) error {
	return c.setValue(channel, property, "int", strconv.Itoa(value))
}

// SetUint writes an unsigned integer property.
func (c Client) SetUint(channel, property string, value int) error {
	return c.setValue(channel, property, "uint", strconv.Itoa(value))
}

// SetBool writes a boolean property.
func (c Client) SetBool(channel, property string, value bool) error {
	return c.setValue(channel, property, "bool", strconv.FormatBool(value))
}

// SetDoubles writes an array of doubles.
func (c Client) SetDoubles(channel, property string, values []float64) error {
	args := []string{"-a"}
	for _, v := range values {
		args = append(args, "-t", "double", "--set="+strconv.FormatFloat(v, 'f', -1, 64))
	}
	return c.set(channel, property, args...)
}
