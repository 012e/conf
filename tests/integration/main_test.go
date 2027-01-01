package integration

import (
	"os"
	"testing"

	"conf/tests/testkit"
)

func TestMain(m *testing.M) {
	code := m.Run()
	testkit.Cleanup()
	os.Exit(code)
}
