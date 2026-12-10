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
	Long:  "Point the go command's GOCACHEPROG at the go cache: if socat is installed, export GOCACHEPROG as socat connected to ~/.build-cache/go.sock, since the go command only reaches a cache through a program it runs. The go command then reads and writes its build and test outputs through the cache instead of GOCACHE. GOCACHEPROG needs Go 1.24 or later; an older go command ignores it.",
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

// setupGo returns the shell code that points GOCACHEPROG at the Go cache through socat.
func setupGo(goSocket string) (string, error) {
	address, err := goQuote("UNIX-CONNECT:" + socatEscape(goSocket))
	if err != nil {
		return "", err
	}

	return fmt.Sprintf(`
if command -v socat >/dev/null 2>&1; then
	[ -n "${GOCACHEPROG:-}" ] || export GOCACHEPROG=%s
fi
`, shellescape.Quote("socat - "+address)), nil
}

// socatEscape escapes the characters socat would otherwise read as address syntax, such as the
// comma that starts an option, with a backslash.
func socatEscape(path string) string {
	var escaped strings.Builder

	for _, r := range path {
		if strings.ContainsRune(`\,:!'"()[]{} `, r) {
			escaped.WriteByte('\\')
		}

		escaped.WriteRune(r)
	}

	return escaped.String()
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
