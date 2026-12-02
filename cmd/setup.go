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
