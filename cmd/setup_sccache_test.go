package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestSetupSccache checks that the config lands in `~/.build-cache`, points sccache's WebDAV cache
// at the HTTP cache, and sets only what every sccache release reads, since sccache refuses a config
// with a setting it doesn't know and Cargo then fails to compile anything. It then
// runs the printed shell code and checks that sccache's config is exported as that file, that
// Cargo's compiler wrapper is exported only where sccache is on `PATH`, that a variable that's
// already set is left as it is, and that a shell that exits on the first failure runs the code
// either way.
func TestSetupSccache(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	script, err := setupSccache("127.0.0.1:12321")
	if err != nil {
		t.Fatal(err)
	}

	config := filepath.Join(home, ".build-cache", "sccache.toml")

	got, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}

	want := `[cache.webdav]
endpoint = "http://127.0.0.1:12321/sccache"
key_prefix = ""
`

	if string(got) != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}

	bin := t.TempDir()

	if err := os.WriteFile(filepath.Join(bin, "sccache"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	script = "set -eu\n" + script + `printf '%s %s' "$SCCACHE_CONF" "${RUSTC_WRAPPER:-}"`

	for _, test := range []struct {
		name string
		env  []string
		want string
	}{
		{name: "installed", env: []string{"PATH=" + bin}, want: config + " sccache"},
		{name: "not installed", env: []string{"PATH=" + t.TempDir()}, want: config + " "},
		{
			name: "already set",
			env:  []string{"PATH=" + bin, "SCCACHE_CONF=/custom.toml", "RUSTC_WRAPPER=/custom"},
			want: "/custom.toml /custom",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			command := exec.Command("/bin/sh", "-c", script)
			command.Env = test.env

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
