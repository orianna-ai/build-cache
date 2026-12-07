package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestSetupSccache checks that the config lands in `~/.build-cache`, points sccache's WebDAV cache
// at the HTTP cache, and turns off the directory requests the HTTP cache doesn't answer.
func TestSetupSccache(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	if _, err := setupSccache("127.0.0.1:12321"); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(filepath.Join(home, ".build-cache", "sccache.toml"))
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

// TestSetupSccacheExports runs the printed shell code and checks that sccache's config is exported
// as the one in `~/.build-cache`, that Cargo's compiler wrapper is exported only where sccache is
// on `PATH`, that a variable that's already set is left as it is, and that a shell that exits on
// the first failure runs the code either way.
func TestSetupSccacheExports(t *testing.T) {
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

	script = "set -eu\n" + script + `printf '%s %s' "$SCCACHE_CONF" "${RUSTC_WRAPPER:-}"`
	config := filepath.Join(home, ".build-cache", "sccache.toml")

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
