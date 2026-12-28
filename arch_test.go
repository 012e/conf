package main_test

import (
	"os/exec"
	"testing"
)

func TestArchitecture(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), "go", "tool", "arch-go", "--color", "no")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("arch-go failed: %v\n%s", err, out)
	}
}
