package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestSetupSccache checks that the config lands in `~/.build-cache`, points sccache's WebDAV cache
// at the HTTP cache, and turns off the directory requests the HTTP cache doesn't answer, and that
// Cargo's compiler wrapper is exported as sccache.
func TestSetupSccache(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	script, err := setupSccache("127.0.0.1:12321")
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(home, ".build-cache", "sccache.toml")

	wantScript := `
[ -n "${SCCACHE_CONF:-}" ] || export SCCACHE_CONF="$HOME/.build-cache/sccache.toml"
if command -v sccache >/dev/null 2>&1; then
	[ -n "${RUSTC_WRAPPER:-}" ] || export RUSTC_WRAPPER=sccache
fi
`[1:]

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

// TestSetupSccacheWrapper checks that Cargo's compiler wrapper is exported only where sccache is on
// `PATH`, that one that's already set is left as it is, and that a shell that exits on the first
// failure runs the code either way.
func TestSetupSccacheWrapper(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	script, err := setupSccache("127.0.0.1:12321")
	if err != nil {
		t.Fatal(err)
	}

	bin := t.TempDir()

	if err := os.WriteFile(filepath.Join(bin, "sccache"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	script = "set -eu\n" + script + `printf '%s' "${RUSTC_WRAPPER:-}"`

	for _, test := range []struct {
		name string
		env  []string
		want string
	}{
		{name: "installed", env: []string{"PATH=" + bin}, want: "sccache"},
		{name: "not installed", env: []string{"PATH=" + t.TempDir()}, want: ""},
		{name: "already set", env: []string{"PATH=" + bin, "RUSTC_WRAPPER=/custom"}, want: "/custom"},
	} {
		t.Run(test.name, func(t *testing.T) {
			command := exec.Command("/bin/sh", "-c", script)
			command.Env = append(test.env, "HOME="+home)

			output, err := command.Output()
			if err != nil {
				t.Fatalf("%v running\n%s", err, script)
			}

			if string(output) != test.want {
				t.Fatalf("got %q, want %q", output, test.want)
			}
		})
	}
}
