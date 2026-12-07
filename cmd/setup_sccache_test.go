package cmd

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSetupSccache checks that the config lands in `~/.build-cache`, points sccache's WebDAV cache
// at the HTTP cache, and turns off the directory requests the HTTP cache doesn't answer, and that
// Cargo's compiler wrapper is exported as sccache where it's installed.
func TestSetupSccache(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	script, err := setupSccache("127.0.0.1:12321")
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(home, ".build-cache", "sccache.toml")

	wantScript := "[ -n \"${SCCACHE_CONF:-}\" ] || export SCCACHE_CONF='" + path + "'\n" +
		"! command -v sccache >/dev/null 2>&1 || [ -n \"${RUSTC_WRAPPER:-}\" ] || export RUSTC_WRAPPER='sccache'\n"

	if script != wantScript {
		t.Fatalf("got %q, want %q", script, wantScript)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	want := `[cache.webdav]
endpoint = "http://127.0.0.1:12321/sccache"
disable_create_dir = true
`

	if string(got) != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}
