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
	Long:  "Point the go command's GOCACHEPROG at the go cache: if socat is installed, export GOCACHEPROG as socat connected to ~/.build-cache/go.sock. The go command then reads and writes the outputs of its build and test actions through the cache instead of GOCACHE. GOCACHEPROG needs Go 1.24 or later; an older go command ignores it.",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		script, err := setupGo(goSocket)
		cobra.CheckErr(err)

		fmt.Fprint(cmd.OutOrStdout(), script)
	},
}

func init() {
	setupCmd.AddCommand(setupGoCmd)
}

// setupGo returns the shell code that points the go command's GOCACHEPROG at the Go cache through
// socat, since the go command only talks to a program over its stdin and stdout.
func setupGo(goSocket string) (string, error) {
	address, err := goQuote("UNIX-CONNECT:" + goSocket)
	if err != nil {
		return "", err
	}

	return fmt.Sprintf(`
if command -v socat >/dev/null 2>&1; then
	[ -n "${GOCACHEPROG:-}" ] || export GOCACHEPROG=%s
fi
`, shellescape.Quote("socat - "+address)), nil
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
		return "", errors.New("the go cache's socket path can't have both kinds of quote")
	}
}
