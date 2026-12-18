package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"

	"al.essio.dev/pkg/shellescape"
	"github.com/spf13/cobra"
)

var setupFormat = formatShell

var setupCmd = &cobra.Command{
	Use:   "setup",
	Short: "Point build tools at the cache",
	Long: `Point build tools at the cache, for every build the current user runs. Choose a build tool with a subcommand. Each one writes the files its tool reads and prints the environment variables it reads. A variable that's already set is left as it is, and one that only matters to a command, such as RUSTC_WRAPPER to sccache, is only set if that command is on PATH.

--format shell, the default, prints shell code that checks those conditions itself, for eval "$(build-cache setup <tool>)".

--format json prints a JSON object of the environment variables to set, {"NAME": "value"}, already resolved against the current environment: variables already set, or whose command isn't installed, are left out. In Python:

  os.environ.update(json.loads(subprocess.check_output(["build-cache", "setup", "all", "--format", "json"])))`,
}

func init() {
	rootCmd.AddCommand(setupCmd)

	setupCmd.PersistentFlags().Var(&setupFormat, "format", "shell, shell code to eval, or json, a JSON object of the environment variables to set, already resolved against the current environment (variables already set, or whose command isn't installed, are left out), as in Python: os.environ.update(json.loads(subprocess.check_output([\"build-cache\", \"setup\", \"all\", \"--format\", \"json\"])))")
}

// format is how setup prints the variables it sets.
type format string

const (
	// formatShell prints shell code that sets each variable unless it's already set, and only if its
	// command is on PATH.
	formatShell format = "shell"

	// formatJSON prints a JSON object of the variables that shell code would set in the current
	// environment.
	formatJSON format = "json"
)

// String returns the format's name.
func (f *format) String() string {
	return string(*f)
}

// Set sets the format to the one named `value`, which must be shell or json.
func (f *format) Set(value string) error {
	if !slices.Contains([]format{formatShell, formatJSON}, format(value)) {
		return errors.New("must be shell or json")
	}

	*f = format(value)

	return nil
}

// Type returns the name help shows for the format's value.
func (f *format) Type() string {
	return "string"
}

// write prints the variables of `setups`, each the variables of one setup, in the format, to `w`.
// Shell code is printed setup by setup; JSON is resolved for them all in order, so a variable one
// setup sets counts as set for those after it.
func (f format) write(w io.Writer, setups ...[]variable) error {
	if f == formatJSON {
		return json.NewEncoder(w).Encode(resolve(slices.Concat(setups...)))
	}

	for _, variables := range setups {
		if _, err := io.WriteString(w, shellCode(variables)); err != nil {
			return err
		}
	}

	return nil
}

// variable is an environment variable that a setup sets to `Value`, unless it's already set and
// not empty, and if `Command` isn't empty, only if `Command` is on PATH.
type variable struct {
	Name    string
	Value   string
	Command string
}

// shellCode returns the line of shell code that exports the variable unless it's already set. It
// doesn't check the variable's command.
func (v variable) shellCode() string {
	return fmt.Sprintf("[ -n \"${%[1]s:-}\" ] || export %[1]s=%[2]s\n", v.Name, shellescape.Quote(v.Value))
}

// installed reports whether the variable's command, if it has one, is on PATH, the way `command -v`
// finds it, including in a relative directory on PATH.
func (v variable) installed() bool {
	if v.Command == "" {
		return true
	}

	_, err := exec.LookPath(v.Command)

	return err == nil || errors.Is(err, exec.ErrDot)
}

// shellCode returns the shell code that exports `variables` in order, after a blank line, or
// nothing if there are none. Variables in a row with the same command share one check that it's on
// PATH.
func shellCode(variables []variable) string {
	if len(variables) == 0 {
		return ""
	}

	var code strings.Builder

	code.WriteString("\n")

	for len(variables) > 0 {
		end := slices.IndexFunc(variables, func(v variable) bool { return v.Command != variables[0].Command })
		if end == -1 {
			end = len(variables)
		}

		code.WriteString(commandCode(variables[:end]))
		variables = variables[end:]
	}

	return code.String()
}

// commandCode returns the shell code that exports `variables`, which all have the same command, and
// if that isn't empty, only if it's on PATH, with their lines indented by a tab.
func commandCode(variables []variable) string {
	command := variables[0].Command
	if command == "" {
		return linesCode(variables, "")
	}

	return fmt.Sprintf(
		"if command -v %s >/dev/null 2>&1; then\n%sfi\n",
		shellescape.Quote(command),
		linesCode(variables, "\t"),
	)
}

// linesCode returns each variable's line of shell code, after `indent`.
func linesCode(variables []variable, indent string) string {
	var code strings.Builder

	for _, variable := range variables {
		code.WriteString(indent + variable.shellCode())
	}

	return code.String()
}

// resolve returns the values of `variables` that their shell code would set, by evaluating its
// conditions against this process's environment and PATH, in order: a variable is left out if
// it's already set and not empty, in the environment or by one before it, or if its command isn't
// on PATH.
func resolve(variables []variable) map[string]string {
	resolved := map[string]string{}

	for _, variable := range variables {
		if os.Getenv(variable.Name) != "" || resolved[variable.Name] != "" || !variable.installed() {
			continue
		}

		resolved[variable.Name] = variable.Value
	}

	return resolved
}
