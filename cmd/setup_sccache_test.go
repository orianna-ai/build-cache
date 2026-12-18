package cmd

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestSetupSccache checks that the config lands in `~/.build-cache`, points sccache's WebDAV cache
// at the HTTP cache, and turns off the directory requests the HTTP cache doesn't answer. It then
// runs the printed shell code and checks that sccache's config is exported as that file, that
// Cargo's compiler wrapper is exported only where sccache is on `PATH`, that a variable that's
// already set is left as it is, and that a shell that exits on the first failure runs the code
// either way.
func TestSetupSccache(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	variables, err := setupSccache("127.0.0.1:12321")
	if err != nil {
		t.Fatal(err)
	}

	script := shellCode(variables)

	config := filepath.Join(home, ".build-cache", "sccache.toml")

	got, err := os.ReadFile(config)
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

// TestSetupSccacheJSON checks that json has sccache's config unless it's already set, and Cargo's
// compiler wrapper only where sccache is on `PATH` and it isn't already set.
func TestSetupSccacheJSON(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	variables, err := setupSccache("127.0.0.1:12321")
	if err != nil {
		t.Fatal(err)
	}

	bin := commandDir(t, "sccache")
	config := filepath.Join(home, ".build-cache", "sccache.toml")

	for _, test := range []struct {
		name string
		env  map[string]string
		want map[string]string
	}{
		{
			name: "installed",
			env:  map[string]string{"PATH": bin},
			want: map[string]string{"SCCACHE_CONF": config, "RUSTC_WRAPPER": "sccache"},
		},
		{
			name: "not installed",
			env:  map[string]string{"PATH": t.TempDir()},
			want: map[string]string{"SCCACHE_CONF": config},
		},
		{
			name: "already set",
			env:  map[string]string{"PATH": bin, "SCCACHE_CONF": "/custom.toml", "RUSTC_WRAPPER": "/custom"},
			want: map[string]string{},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := resolveWith(t, variables, test.env); !maps.Equal(got, test.want) {
				t.Fatalf("got %v, want %v", got, test.want)
			}
		})
	}
}
