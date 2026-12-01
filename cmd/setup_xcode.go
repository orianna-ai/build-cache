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
	Long:  "Write an xcconfig that points Xcode's compilation cache at the llvm cache, to ~/.build-cache/xcode.xcconfig. Xcode has no global build settings, so builds only use it through XCODE_XCCONFIG_FILE or -xcconfig, or when another xcconfig includes it.",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		path, err := setupXcode(llvmSocket)
		cobra.CheckErr(err)

		cmd.Printf("wrote %s\n", path)
		cmd.Printf("build with XCODE_XCCONFIG_FILE=%s, or #include it from your xcconfig\n", path)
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

	return path, nil
}
