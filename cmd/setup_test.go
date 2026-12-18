package cmd

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// resolveWith resolves `variables` with none of their names set but those `env` sets, and with
// PATH as `env` sets it.
func resolveWith(t *testing.T, variables []variable, env map[string]string) map[string]string {
	t.Helper()

	for _, variable := range variables {
		t.Setenv(variable.Name, env[variable.Name])
	}

	t.Setenv("PATH", env["PATH"])

	return resolve(variables)
}

// commandDir returns a directory with an executable for each of `commands`, to put on PATH.
func commandDir(t *testing.T, commands ...string) string {
	t.Helper()

	dir := t.TempDir()

	for _, command := range commands {
		if err := os.WriteFile(filepath.Join(dir, command), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	return dir
}

// TestFormatSet checks that --format takes shell and json, and rejects anything else.
func TestFormatSet(t *testing.T) {
	for _, test := range []struct {
		name    string
		value   string
		wantErr bool
	}{
		{name: "shell", value: "shell"},
		{name: "json", value: "json"},
		{name: "unknown", value: "yaml", wantErr: true},
		{name: "empty", value: "", wantErr: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := formatShell

			err := f.Set(test.value)
			if (err != nil) != test.wantErr {
				t.Fatalf("got error %v, want error %t", err, test.wantErr)
			}

			if !test.wantErr && f.String() != test.value {
				t.Fatalf("got %q, want %q", f.String(), test.value)
			}
		})
	}
}

// TestShellCode checks the shell code for a setup's variables: nothing for none, a blank line
// before the rest, values quoted only where the shell needs it, and variables in a row that need
// the same command sharing one check, indented under it.
func TestShellCode(t *testing.T) {
	for _, test := range []struct {
		name      string
		variables []variable
		want      string
	}{
		{name: "none", want: ""},
		{
			name:      "quoted",
			variables: []variable{{Name: "A", Value: "/it's here"}, {Name: "B", Value: "http://localhost:1/b"}},
			want: `
[ -n "${A:-}" ] || export A='/it'"'"'s here'
[ -n "${B:-}" ] || export B=http://localhost:1/b
`,
		},
		{
			name: "commands",
			variables: []variable{
				{Name: "A", Value: "a"},
				{Name: "B", Value: "b", Command: "tool"},
				{Name: "C", Value: "c", Command: "tool"},
				{Name: "D", Value: "d", Command: "other"},
				{Name: "E", Value: "e"},
			},
			want: `
[ -n "${A:-}" ] || export A=a
if command -v tool >/dev/null 2>&1; then
	[ -n "${B:-}" ] || export B=b
	[ -n "${C:-}" ] || export C=c
fi
if command -v other >/dev/null 2>&1; then
	[ -n "${D:-}" ] || export D=d
fi
[ -n "${E:-}" ] || export E=e
`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := shellCode(test.variables); got != test.want {
				t.Fatalf("got\n%s\nwant\n%s", got, test.want)
			}
		})
	}
}

// TestResolve checks that a variable is resolved unless it's already set and not empty, or set by
// one before it, or its command isn't on PATH, including a command in a relative directory on PATH,
// which `command -v` finds too.
func TestResolve(t *testing.T) {
	tool := commandDir(t, "tool")

	t.Chdir(filepath.Dir(tool))

	for _, test := range []struct {
		name      string
		variables []variable
		env       map[string]string
		want      map[string]string
	}{
		{
			name:      "unset",
			variables: []variable{{Name: "A", Value: "a"}},
			want:      map[string]string{"A": "a"},
		},
		{
			name:      "already set",
			variables: []variable{{Name: "A", Value: "a"}},
			env:       map[string]string{"A": "mine"},
			want:      map[string]string{},
		},
		{
			name:      "set by an earlier variable",
			variables: []variable{{Name: "A", Value: "first"}, {Name: "A", Value: "second"}},
			want:      map[string]string{"A": "first"},
		},
		{
			name:      "command installed",
			variables: []variable{{Name: "A", Value: "a", Command: "tool"}},
			env:       map[string]string{"PATH": tool},
			want:      map[string]string{"A": "a"},
		},
		{
			name:      "command in a relative directory",
			variables: []variable{{Name: "A", Value: "a", Command: "tool"}},
			env:       map[string]string{"PATH": filepath.Base(tool)},
			want:      map[string]string{"A": "a"},
		},
		{
			name:      "command not installed",
			variables: []variable{{Name: "A", Value: "a", Command: "tool"}},
			env:       map[string]string{"PATH": t.TempDir()},
			want:      map[string]string{},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := resolveWith(t, test.variables, test.env); !maps.Equal(got, test.want) {
				t.Fatalf("got %v, want %v", got, test.want)
			}
		})
	}
}

// TestFormatWrite checks that shell prints each setup's shell code in turn, and that json prints
// one object resolved across every setup in order, so a later setup leaves a variable an earlier
// one set as it is.
func TestFormatWrite(t *testing.T) {
	t.Setenv("A", "")

	setups := [][]variable{{{Name: "A", Value: "first"}}, nil, {{Name: "A", Value: "second"}}}

	for _, test := range []struct {
		name   string
		format format
		want   string
	}{
		{
			name:   "shell",
			format: formatShell,
			want:   shellCode(setups[0]) + shellCode(setups[2]),
		},
		{name: "json", format: formatJSON, want: `{"A":"first"}` + "\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var output strings.Builder

			if err := test.format.write(&output, setups...); err != nil {
				t.Fatal(err)
			}

			if output.String() != test.want {
				t.Fatalf("got %q, want %q", output.String(), test.want)
			}
		})
	}
}

// TestSetupFormatFlag runs setup with --format json and checks that it prints a JSON object, and
// that an unknown format fails before anything is set up.
func TestSetupFormatFlag(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	for _, test := range []struct {
		name    string
		args    []string
		want    string
		wantErr bool
	}{
		{name: "json", args: []string{"setup", "nx", "--format", "json"}, want: `{"NX_NO_CLOUD":"true"}` + "\n"},
		{name: "unknown", args: []string{"setup", "nx", "--format", "yaml"}, wantErr: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("NX_SELF_HOSTED_REMOTE_CACHE_SERVER", "http://custom")
			t.Setenv("NX_NO_CLOUD", "")
			t.Cleanup(func() { setupFormat = formatShell })

			var output strings.Builder

			rootCmd.SetOut(&output)
			rootCmd.SetErr(&strings.Builder{})
			rootCmd.SetArgs(test.args)
			t.Cleanup(func() {
				rootCmd.SetOut(nil)
				rootCmd.SetErr(nil)
				rootCmd.SetArgs(nil)
			})

			err := rootCmd.Execute()
			if (err != nil) != test.wantErr {
				t.Fatalf("got error %v, want error %t", err, test.wantErr)
			}

			if output.String() != test.want {
				t.Fatalf("got %q, want %q", output.String(), test.want)
			}
		})
	}
}
