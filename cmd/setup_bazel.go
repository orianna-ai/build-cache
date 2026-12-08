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

// bazelrcVersion is the first Bazel that reads the bazelrc named for it, over what the bazelrc for
// every Bazel sets.
const bazelrcVersion = "8.7.0"

var setupBazelCmd = &cobra.Command{
	Use:   "bazel",
	Short: "Point Bazel's remote cache at the http cache, or its remote cache and remote downloader at the bazel cache",
	Long:  "Point Bazel's remote cache at the http cache, with a bazelrc at ~/.build-cache/bazelrc that ~/.bazelrc imports with try-import. The import is added to ~/.bazelrc if it isn't there yet. It sets no environment variables. Bazel 8.7 or later is pointed at the bazel cache instead, for its remote cache and its remote downloader, so that it also reads the files of external repositories from the cache, and downloads one itself if the cache can't. That's a second bazelrc, ~/.build-cache/bazelrc.8.7.0, named for the first Bazel that reads it, which the first imports with try-import-if-bazel-version. An older Bazel warns that it doesn't know that line and keeps the http cache.",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		script, err := setupBazel(bazelAddress, httpAddress)
		cobra.CheckErr(err)

		fmt.Fprint(cmd.OutOrStdout(), script)
	},
}

func init() {
	setupCmd.AddCommand(setupBazelCmd)
}

func setupBazel(bazelAddress string, httpAddress string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	bazelrcPath := filepath.Join(home, ".build-cache", "bazelrc")
	versionBazelrcPath := bazelrcPath + "." + bazelrcVersion

	bazelrc := fmt.Sprintf(`build --remote_cache=http://%s/bazel
try-import-if-bazel-version >=%s %s
`, httpAddress, bazelrcVersion, versionBazelrcPath)

	versionBazelrc := fmt.Sprintf(`common --remote_cache=grpc://%[1]s
build --remote_cache=grpc://%[1]s
common --experimental_remote_downloader=grpc://%[1]s
common --experimental_remote_downloader_local_fallback
common --remote_local_fallback
common --incompatible_remote_local_fallback_for_remote_cache
`, bazelAddress)

	if err := os.MkdirAll(filepath.Dir(bazelrcPath), 0o755); err != nil {
		return "", err
	}

	if err := os.WriteFile(versionBazelrcPath, []byte(versionBazelrc), 0o644); err != nil {
		return "", err
	}

	if err := os.WriteFile(bazelrcPath, []byte(bazelrc), 0o644); err != nil {
		return "", err
	}

	return "", importBazelrc(filepath.Join(home, ".bazelrc"), bazelrcPath)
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
