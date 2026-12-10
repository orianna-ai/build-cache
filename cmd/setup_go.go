package cmd

import (
	"errors"
	"fmt"
	"strings"

	"al.essio.dev/pkg/shellescape"
	"github.com/spf13/cobra"
)

var setupGoCmd = &cobra.Command{
	Use:   "go",
	Short: "Point the go command's GOCACHEPROG at the go cache",
	Long:  "Point the go command's GOCACHEPROG at the go cache: export GOCACHEPROG as this build-cache's client go command, since the go command only reaches a cache through a program it runs. The go command then reads and writes its build and test outputs through the cache instead of GOCACHE. GOCACHEPROG needs Go 1.24 or later; an older go command ignores it.",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		script, err := setupGo(executable())
		cobra.CheckErr(err)

		fmt.Fprint(cmd.OutOrStdout(), script)
	},
}

func init() {
	setupCmd.AddCommand(setupGoCmd)
}

// setupGo returns the shell code that exports GOCACHEPROG as `client go` on the build-cache at
// `executable`.
func setupGo(executable string) (string, error) {
	program, err := goQuote(executable)
	if err != nil {
		return "", err
	}

	return fmt.Sprintf(`
[ -n "${GOCACHEPROG:-}" ] || export GOCACHEPROG=%s
`, shellescape.Quote(program+" client go")), nil
}

// goQuote quotes `arg` the way the go command splits GOCACHEPROG into arguments: in single quotes,
// or in double quotes if it has a single quote. Neither quote can be escaped.
func goQuote(arg string) (string, error) {
	switch {
	case !strings.Contains(arg, "'"):
		return "'" + arg + "'", nil
	case !strings.Contains(arg, `"`):
		return `"` + arg + `"`, nil
	default:
		return "", errors.New("build-cache's path can't have both kinds of quote")
	}
}
