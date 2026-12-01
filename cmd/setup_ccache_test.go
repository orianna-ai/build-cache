package cmd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSetupCcache checks that ccache is asked to set `remote_storage` to the HTTP cache, using a fake
// `ccache` that records its arguments.
func TestSetupCcache(t *testing.T) {
	bin := t.TempDir()
	args := filepath.Join(bin, "args")

	fake := "#!/bin/sh\necho \"$@\" >" + args + "\n"
	if err := os.WriteFile(filepath.Join(bin, "ccache"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", bin)

	if err := setupCcache(context.Background(), "127.0.0.1:12321"); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(args)
	if err != nil {
		t.Fatal(err)
	}

	if want := "--set-config remote_storage=http://127.0.0.1:12321/ccache"; strings.TrimSpace(string(got)) != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
