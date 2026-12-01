package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
)

var setupXcodeLLVMSocket string

var setupXcodeCmd = &cobra.Command{
	Use:   "xcode <xcconfig>",
	Short: "Point Xcode's compilation cache at the llvm cache, in an xcconfig",
	Long:  "Point Xcode's compilation cache at the llvm cache, in an xcconfig. Xcode has no global build settings, so builds only use the xcconfig through XCODE_XCCONFIG_FILE or -xcconfig, or when another xcconfig includes it.",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		err := setupXcode(args[0], setupXcodeLLVMSocket)
		cobra.CheckErr(err)

		cmd.Printf("wrote %s\n", args[0])
	},
}

func init() {
	setupCmd.AddCommand(setupXcodeCmd)

	home, err := os.UserHomeDir()
	cobra.CheckErr(err)

	setupXcodeCmd.Flags().StringVar(&setupXcodeLLVMSocket, "llvm-socket", filepath.Join(home, ".build-cache", "llvm.sock"), "path of the unix socket the llvm cache is served on")
}

// setupXcode adds build settings to the xcconfig at `path` that turn on Xcode's compilation cache
// and point its remote service at the LLVM cache on `llvmSocket`. They also turn on detached and
// integrated key queries, so Xcode looks up many compilations at once instead of one per build
// lane.
//
// The settings go in a block between `// BEGIN build-cache` and `// END build-cache`, which
// replaces any block written before and leaves the rest of the xcconfig as it is. The block goes at
// the end, because the last assignment of a setting in an xcconfig wins. The xcconfig is created if
// it doesn't exist.
func setupXcode(path string, llvmSocket string) error {
	xcconfig, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	lines := []string{}
	inBlock := false

	for _, line := range strings.Split(strings.TrimRight(string(xcconfig), "\n"), "\n") {
		switch {
		case line == "// BEGIN build-cache":
			inBlock = true
		case line == "// END build-cache":
			inBlock = false
		case !inBlock && line != "":
			lines = append(lines, line)
		case !inBlock && len(lines) > 0:
			lines = append(lines, line)
		}
	}

	lines = append(
		lines,
		"// BEGIN build-cache",
		"COMPILATION_CACHE_ENABLE_CACHING = YES",
		"COMPILATION_CACHE_ENABLE_DETACHED_KEY_QUERIES = YES",
		"COMPILATION_CACHE_ENABLE_INTEGRATED_QUERIES = YES",
		"COMPILATION_CACHE_ENABLE_PLUGIN = YES",
		fmt.Sprintf("COMPILATION_CACHE_REMOTE_SERVICE_PATH = %s", llvmSocket),
		"// END build-cache",
	)

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}

	return os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644)
}
