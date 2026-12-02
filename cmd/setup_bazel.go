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

	"github.com/spf13/cobra"
)

var setupBazelCmd = &cobra.Command{
	Use:   "bazel",
	Short: "Point Bazel's remote cache at the http cache",
	Long:  "Point Bazel's remote cache at the http cache, with a bazelrc at ~/.build-cache/bazelrc that ~/.bazelrc imports with try-import. The import is added to ~/.bazelrc if it isn't there yet. It sets no environment variables.",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		script, err := setupBazel(httpAddress)
		cobra.CheckErr(err)

		fmt.Fprint(cmd.OutOrStdout(), script)
	},
}

func init() {
	setupCmd.AddCommand(setupBazelCmd)
}

func setupBazel(httpAddress string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	path := filepath.Join(home, ".build-cache", "bazelrc")

	bazelrc := fmt.Sprintf("build --remote_cache=http://%s/bazel\n", httpAddress)

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}

	if err := os.WriteFile(path, []byte(bazelrc), 0o644); err != nil {
		return "", err
	}

	return "", importBazelrc(filepath.Join(home, ".bazelrc"), path)
}

func importBazelrc(bazelrc string, path string) error {
	line := "try-import " + path

	contents, err := os.ReadFile(bazelrc)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	if slices.Contains(strings.Split(string(contents), "\n"), line) {
		return nil
	}

	if len(contents) > 0 && !bytes.HasSuffix(contents, []byte("\n")) {
		line = "\n" + line
	}

	file, err := os.OpenFile(bazelrc, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}

	_, err = file.WriteString(line + "\n")
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}

	return err
}
