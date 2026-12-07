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

var setupBazelRemoteDownloader bool

var setupBazelCmd = &cobra.Command{
	Use:   "bazel",
	Short: "Point Bazel's remote cache at the http cache, or its remote cache and remote downloader at the bazel cache",
	Long:  "Point Bazel's remote cache at the http cache, with a bazelrc at ~/.build-cache/bazelrc that ~/.bazelrc imports with try-import. The import is added to ~/.bazelrc if it isn't there yet. It sets no environment variables. With --remote-downloader, point Bazel's remote cache and its remote downloader at the bazel cache instead, so that Bazel also reads the files of external repositories from the cache, and downloads one itself if the cache can't. That needs Bazel 8.6 or later: Bazel only uses a remote downloader with a gRPC cache, and before 8.6 it fails a build whose gRPC cache can't be reached, and fails to start with the options that stop that.",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		script, err := setupBazel(bazelAddress, httpAddress, setupBazelRemoteDownloader)
		cobra.CheckErr(err)

		fmt.Fprint(cmd.OutOrStdout(), script)
	},
}

func init() {
	setupCmd.AddCommand(setupBazelCmd)

	setupBazelCmd.Flags().BoolVar(&setupBazelRemoteDownloader, "remote-downloader", false, "also download the files of external repositories through the cache, which needs Bazel 8.6 or later")
}

func setupBazel(bazelAddress string, httpAddress string, remoteDownloader bool) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	path := filepath.Join(home, ".build-cache", "bazelrc")

	bazelrc := fmt.Sprintf("build --remote_cache=http://%s/bazel\n", httpAddress)

	if remoteDownloader {
		// The last three options keep a cache that can't be reached from failing the build: the
		// download falls back to Bazel's own downloader, and the actions to running locally.
		bazelrc = fmt.Sprintf(`common --remote_cache=grpc://%[1]s
common --experimental_remote_downloader=grpc://%[1]s
common --experimental_remote_downloader_local_fallback
common --remote_local_fallback
common --incompatible_remote_local_fallback_for_remote_cache
`, bazelAddress)
	}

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
