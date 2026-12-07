package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

var setupBazelCmd = &cobra.Command{
	Use:   "bazel",
	Short: "Point Bazel's remote cache at the http cache, or its remote cache and remote downloader at the bazel cache",
	Long:  "Point Bazel's remote cache at the http cache, with a bazelrc at ~/.build-cache/bazelrc that ~/.bazelrc imports with try-import. The import is added to ~/.bazelrc if it isn't there yet. It sets no environment variables. Where the Bazel version is 8.6 or later, point Bazel's remote cache and its remote downloader at the bazel cache instead, so that Bazel also reads the files of external repositories from the cache, and downloads one itself if the cache can't. The version is what bazel --version reports in the working directory, and a Bazel that isn't installed or doesn't answer within 10 seconds gets the http cache. Before 8.6, Bazel fails a build whose gRPC cache can't be reached, and fails to start with the options that stop that.",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		script, err := setupBazel(cmd.Context(), bazelAddress, httpAddress)
		cobra.CheckErr(err)

		fmt.Fprint(cmd.OutOrStdout(), script)
	},
}

func init() {
	setupCmd.AddCommand(setupBazelCmd)
}

func setupBazel(ctx context.Context, bazelAddress string, httpAddress string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	path := filepath.Join(home, ".build-cache", "bazelrc")

	bazelrc := fmt.Sprintf("build --remote_cache=http://%s/bazel\n", httpAddress)

	if supportsRemoteDownloader(bazelVersion(ctx)) {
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

// bazelVersionTimeout is how long `bazel --version` gets to answer. It answers at once when Bazel
// is installed, but Bazelisk downloads a Bazel it doesn't have yet first.
const bazelVersionTimeout = 10 * time.Second

// bazelVersion returns the version `bazel --version` reports in the working directory, which is
// where Bazelisk looks for the version to run, or "" if it can't be asked or doesn't answer in
// time.
func bazelVersion(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, bazelVersionTimeout)
	defer cancel()

	output, err := exec.CommandContext(ctx, "bazel", "--version").Output()
	if err != nil {
		return ""
	}

	// The output is `bazel 8.9.0`.
	fields := strings.Fields(string(output))
	if len(fields) != 2 || fields[0] != "bazel" {
		return ""
	}

	return fields[1]
}

// supportsRemoteDownloader reports whether `version` is a Bazel that builds without a warning when
// its gRPC cache can't be reached, which is 8.6 or later. A version that isn't `major.minor`
// followed by anything, such as one that's missing, isn't known to be.
func supportsRemoteDownloader(version string) bool {
	parts := strings.SplitN(version, ".", 3)
	if len(parts) < 2 {
		return false
	}

	major, err := strconv.Atoi(parts[0])
	if err != nil {
		return false
	}

	minor, err := strconv.Atoi(parts[1])
	if err != nil {
		return false
	}

	return major > 8 || (major == 8 && minor >= 6)
}
