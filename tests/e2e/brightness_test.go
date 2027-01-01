//go:build e2e

package e2e

import (
	"testing"

	"conf/tests/testkit"
)

func TestBrightnessErrors(t *testing.T) {
	t.Parallel()
	skipInVM(t)
	_, base := testkit.IsolatedConfigOpts(t)
	// An empty sysfs directory: a machine without a backlight.
	env := testkit.ExtendEnv(base, testkit.WithEnv("CONF_BACKLIGHT_SYSFS_DIR", t.TempDir()))

	testkit.AssertCleanJSONError(t, testkit.RunConf(t, []string{"--json", "display", "brightness", "get"}, env...), 1, "")

	// A configured device that does not exist is named in the error.
	missing := testkit.ExtendEnv(env, testkit.WithEnv("CONF_DEFAULTS_BACKLIGHT", "nonexistent_bl"))
	testkit.AssertCleanJSONError(t, testkit.RunConf(t, []string{"--json", "display", "brightness", "get"}, missing...), 1, "nonexistent_bl")

	// Bad arguments are rejected before backend detection.
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"set", "+10%"}, 1, "relative adjustments are not supported"},
		{[]string{"set", "-10%"}, 2, "unknown shorthand flag"},
		{[]string{"set", "--", "-10%"}, 1, "relative adjustments are not supported"},
		{[]string{"set", "0%"}, 1, "below min 1%"},
		{[]string{"up", "+10%"}, 1, "unsigned percentage"},
		{[]string{"down", "-10%"}, 2, "unknown shorthand flag"},
		{[]string{"up", "0"}, 1, "greater than 0"},
	} {
		args := append([]string{"--json", "display", "brightness"}, tc.args...)
		testkit.AssertCleanJSONError(t, testkit.RunConf(t, args, env...), tc.code, tc.want)
	}
}
