package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
)

var setupXcodeCmd = &cobra.Command{
	Use:   "xcode",
	Short: "Write an xcconfig that points Xcode's compilation cache at the llvm cache",
	Long:  "Write an xcconfig that points Xcode's compilation cache at the llvm cache, to ~/.build-cache/xcode.xcconfig, and export XCODE_XCCONFIG_FILE, which points xcodebuild at it. If XCODE_XCCONFIG_FILE is already set, include ~/.build-cache/xcode.xcconfig from that file instead.",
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

	return exportVariable("XCODE_XCCONFIG_FILE", path), nil
}
