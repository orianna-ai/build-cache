package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestExportVariableIfInstalled checks that the variable is exported only where the program is on
// `PATH`, that a variable that's already set is left as it is, and that a shell that exits on the
// first failure runs the code either way.
func TestExportVariableIfInstalled(t *testing.T) {
	bin := t.TempDir()

	if err := os.WriteFile(filepath.Join(bin, "sccache"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	script := "set -eu\n" + exportVariableIfInstalled("RUSTC_WRAPPER", "sccache", "sccache") + `printf '%s' "${RUSTC_WRAPPER:-}"`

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
