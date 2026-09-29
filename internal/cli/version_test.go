package cli

import (
	"bytes"
	"testing"
)

func TestVersionCmd(t *testing.T) {
	var out bytes.Buffer
	root := NewRootCmd()
	root.SetOut(&out)
	root.SetArgs([]string{"version"})
	if err := root.Execute(); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if got, want := out.String(), "burrow dev (none)\n"; got != want {
		t.Fatalf("version output = %q, want %q", got, want)
	}
}
