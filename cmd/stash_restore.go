package cmd

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
)

var stashRestoreKey string

var stashRestoreCmd = &cobra.Command{
	Use:   "restore --key KEY PATH",
	Short: "Restore a file or directory saved in the cache under a key",
	Long:  "Restore a file or directory saved in the cache under a key, replacing whatever is at the path. It fails if nothing is saved under the key or the cache can't be reached, and leaves the path as it was.",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		err := restoreStash(cmd.Context(), httpAddress, stashRestoreKey, args[0])
		cobra.CheckErr(err)
	},
}

func init() {
	stashCmd.AddCommand(stashRestoreCmd)

	stashRestoreCmd.Flags().StringVar(&stashRestoreKey, "key", "", "key it was saved under")

	cobra.CheckErr(stashRestoreCmd.MarkFlagRequired("key"))
}

func restoreStash(ctx context.Context, httpAddress string, key string, target string) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, stashURL(httpAddress, key), nil)
	if err != nil {
		return err
	}

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	if response.StatusCode == http.StatusNotFound {
		return fmt.Errorf("nothing is saved under %s", key)
	} else if response.StatusCode != http.StatusOK {
		return fmt.Errorf("failed to restore %s: %s", key, response.Status)
	}

	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}

	dir, err := os.MkdirTemp(filepath.Dir(target), ".build-cache-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	if err := readStash(response.Body, dir); err != nil {
		return err
	}

	if err := os.RemoveAll(target); err != nil {
		return err
	}

	return os.Rename(filepath.Join(dir, stashRoot), target)
}

func readStash(reader io.Reader, dir string) error {
	gzipReader, err := gzip.NewReader(reader)
	if err != nil {
		return err
	}
	defer gzipReader.Close()

	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()

	tarReader := tar.NewReader(gzipReader)

	for {
		header, err := tarReader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}

		name := strings.TrimSuffix(header.Name, "/")
		if name != stashRoot && !strings.HasPrefix(name, stashRoot+"/") {
			return fmt.Errorf("%q is outside the stash", header.Name)
		}

		mode := header.FileInfo().Mode().Perm()

		switch header.Typeflag {
		case tar.TypeDir:
			err = root.MkdirAll(name, mode)

		case tar.TypeReg:
			err = writeStashFile(root, name, mode, tarReader)

		case tar.TypeSymlink:
			err = root.Symlink(header.Linkname, name)

		default:
			err = fmt.Errorf("%q is neither a file, a directory nor a symlink", header.Name)
		}

		if err != nil {
			return err
		}
	}
}

func writeStashFile(root *os.Root, name string, mode os.FileMode, contents io.Reader) error {
	file, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}

	_, err = io.Copy(file, contents)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}

	return err
}
