package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

var setupCmd = &cobra.Command{
	Use:   "setup",
	Short: "Point build tools at the cache",
	Long:  "Point build tools at the cache, for every build the current user runs. Choose a build tool with a subcommand. Each one writes the files its tool reads and prints the shell code that sets the environment variables it reads, for eval \"$(build-cache setup <tool>)\". A variable that's already set is left as it is.",
}

func init() {
	rootCmd.AddCommand(setupCmd)
}

func exportVariable(name string, value string) string {
	return fmt.Sprintf("[ -n \"${%s:-}\" ] || export %s='%s'\n", name, name, strings.ReplaceAll(value, "'", `'\''`))
}

// exportVariableIfInstalled is `exportVariable`, except that the variable is only exported in a
// shell that has `program` on its `PATH`. It's for a variable that puts a program in front of a
// compiler, which would fail every build on a machine that doesn't have the program.
func exportVariableIfInstalled(name string, value string, program string) string {
	return fmt.Sprintf("! command -v %s >/dev/null 2>&1 || %s", program, exportVariable(name, value))
}
