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
	"path"
	"path/filepath"

	"github.com/spf13/cobra"
)

var artifactRestoreKey string

var artifactRestoreCmd = &cobra.Command{
	Use:   "restore --key KEY PATH",
	Short: "Restore a file or directory saved in the cache under a key",
	Long:  "Restore a file or directory saved in the cache under a key, replacing whatever is at the path. It fails if nothing is saved under the key or the cache can't be reached, and leaves the path as it was.",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		err := restoreArtifact(cmd.Context(), httpAddress, artifactRestoreKey, args[0])
		cobra.CheckErr(err)
	},
}

func init() {
	artifactCmd.AddCommand(artifactRestoreCmd)

	artifactRestoreCmd.Flags().StringVar(&artifactRestoreKey, "key", "", "key it was saved under")

	cobra.CheckErr(artifactRestoreCmd.MarkFlagRequired("key"))
}

func restoreArtifact(ctx context.Context, httpAddress string, key string, target string) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, artifactURL(httpAddress, key), nil)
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

	gzipReader, err := gzip.NewReader(response.Body)
	if err != nil {
		return err
	}
	defer gzipReader.Close()

	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}

	temporary, err := unpackArtifact(tar.NewReader(gzipReader), filepath.Dir(target))
	if err != nil {
		return err
	}
	defer os.RemoveAll(temporary)

	if err := os.RemoveAll(target); err != nil {
		return err
	}

	return os.Rename(temporary, target)
}

func unpackArtifact(tarReader *tar.Reader, dir string) (string, error) {
	header, err := tarReader.Next()
	if err != nil {
		return "", err
	}

	if path.Clean(header.Name) != "." {
		return "", fmt.Errorf("%q is not the root of an artifact", header.Name)
	}

	mode := header.FileInfo().Mode().Perm()

	switch header.Typeflag {
	case tar.TypeDir:
		temporary, err := os.MkdirTemp(dir, ".build-cache-*")
		if err != nil {
			return "", err
		}

		if err := unpackDirectory(tarReader, temporary, mode); err != nil {
			os.RemoveAll(temporary)
			return "", err
		}

		return temporary, nil

	case tar.TypeReg:
		file, err := os.CreateTemp(dir, ".build-cache-*")
		if err != nil {
			return "", err
		}

		if err := writeFile(file, mode, tarReader); err != nil {
			os.Remove(file.Name())
			return "", err
		}

		return file.Name(), nil

	default:
		return "", fmt.Errorf("%q is neither a file nor a directory", header.Name)
	}
}

func unpackDirectory(tarReader *tar.Reader, dir string, mode os.FileMode) error {
	if err := os.Chmod(dir, mode); err != nil {
		return err
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()

	for {
		header, err := tarReader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}

		name := path.Clean(header.Name)
		mode := header.FileInfo().Mode().Perm()

		switch header.Typeflag {
		case tar.TypeDir:
			err = root.MkdirAll(name, mode)

		case tar.TypeReg:
			var file *os.File
			if file, err = root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode); err == nil {
				err = writeFile(file, mode, tarReader)
			}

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

func writeFile(file *os.File, mode os.FileMode, contents io.Reader) error {
	_, err := io.Copy(file, contents)

	if chmodErr := file.Chmod(mode); err == nil {
		err = chmodErr
	}

	if closeErr := file.Close(); err == nil {
		err = closeErr
	}

	return err
}
