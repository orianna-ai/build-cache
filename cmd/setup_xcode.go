package cmd

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"al.essio.dev/pkg/shellescape"
	"github.com/spf13/cobra"
)

var setupXcodeCmd = &cobra.Command{
	Use:   "xcode",
	Short: "Write an xcconfig that points Xcode's compilation cache at the llvm cache",
	Long:  "Write an xcconfig that points Xcode's compilation cache at the llvm cache, to ~/.build-cache/xcode.xcconfig, and export XCODE_XCCONFIG_FILE, which points xcodebuild at it. If XCODE_XCCONFIG_FILE is already set, add an optional include of ~/.build-cache/xcode.xcconfig to the end of the file it names instead, so build-cache's settings take precedence.",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		script, err := setupXcode(llvmSocket)
		cobra.CheckErr(err)

		fmt.Fprint(cmd.OutOrStdout(), script)
	},
}

func init() {
	setupCmd.AddCommand(setupXcodeCmd)
}

// setupXcode writes an xcconfig that turns on compilation caching against the LLVM cache. It
// includes it from the xcconfig `XCODE_XCCONFIG_FILE` already names, or returns the shell code that
// sets it.
func setupXcode(llvmSocket string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	path := filepath.Join(home, ".build-cache", "xcode.xcconfig")

	xcconfig := fmt.Sprintf(`COMPILATION_CACHE_ENABLE_CACHING = YES
COMPILATION_CACHE_ENABLE_DETACHED_KEY_QUERIES = YES
COMPILATION_CACHE_ENABLE_INTEGRATED_QUERIES = YES
COMPILATION_CACHE_ENABLE_PLUGIN = YES
COMPILATION_CACHE_REMOTE_SERVICE_PATH = %s
`, llvmSocket)

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}

	if err := os.WriteFile(path, []byte(xcconfig), 0o644); err != nil {
		return "", err
	}

	if existing := os.Getenv("XCODE_XCCONFIG_FILE"); existing != "" && existing != path {
		return "", includeXcconfig(existing, path)
	}

	return fmt.Sprintf(`
[ -n "${XCODE_XCCONFIG_FILE:-}" ] || export XCODE_XCCONFIG_FILE=%s
`, shellescape.Quote(path)), nil
}

// includeXcconfig adds an `#include?` of `path` to `xcconfig`, unless it already has one.
func includeXcconfig(xcconfig string, path string) error {
	line := `#include? "` + path + `"`

	contents, err := os.ReadFile(xcconfig)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	if slices.Contains(strings.Split(string(contents), "\n"), line) {
		return nil
	}

	if len(contents) > 0 && !bytes.HasSuffix(contents, []byte("\n")) {
		line = "\n" + line
	}

	file, err := os.OpenFile(xcconfig, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}

	_, err = file.WriteString(line + "\n")
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}

	return err
}
