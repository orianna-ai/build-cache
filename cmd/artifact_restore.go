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

	"github.com/orianna-ai/build-cache/store"
)

var artifactRestoreKey string

var artifactRestoreCmd = &cobra.Command{
	Use:   "restore --key KEY PATH",
	Short: "Restore a file or directory saved in the cache under a key",
	Long:  "Restore a file or directory saved in the cache under a key, replacing whatever is at the path. It exits with status 2 if nothing is saved under the key, and 1 if it fails for any other reason, such as the cache being unreachable, and either way leaves the path as it was.",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		err := restoreArtifact(cmd.Context(), httpAddress, artifactRestoreKey, args[0])
		if errors.Is(err, store.ErrNotFound) {
			fmt.Fprintf(cmd.ErrOrStderr(), "nothing is saved under %s\n", artifactRestoreKey)
			os.Exit(2)
		}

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
		return store.ErrNotFound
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

	if _, err := io.Copy(io.Discard, gzipReader); err != nil {
		return err
	}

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

	switch header.Typeflag {
	case tar.TypeDir:
		temporary, err := os.MkdirTemp(dir, ".build-cache-*")
		if err != nil {
			return "", err
		}

		if err := unpackDirectory(tarReader, temporary, header); err != nil {
			os.RemoveAll(temporary)
			return "", err
		}

		return temporary, nil

	case tar.TypeReg:
		file, err := os.CreateTemp(dir, ".build-cache-*")
		if err != nil {
			return "", err
		}

		err = writeFile(file, header, tarReader)
		if err == nil {
			err = os.Chtimes(file.Name(), header.ModTime, header.ModTime)
		}

		if err != nil {
			os.Remove(file.Name())
			return "", err
		}

		return file.Name(), nil

	default:
		return "", fmt.Errorf("%q is neither a file nor a directory", header.Name)
	}
}

func unpackDirectory(tarReader *tar.Reader, dir string, rootHeader *tar.Header) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()

	directories := map[string]*tar.Header{".": rootHeader}

	for {
		header, err := tarReader.Next()
		if errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return err
		}

		name := path.Clean(header.Name)

		switch header.Typeflag {
		case tar.TypeDir:
			err = root.MkdirAll(name, header.FileInfo().Mode().Perm())
			directories[name] = header

		case tar.TypeReg:
			var file *os.File
			if file, err = root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600); err == nil {
				err = writeFile(file, header, tarReader)
			}

			if err == nil {
				err = root.Chtimes(name, header.ModTime, header.ModTime)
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

	for name, header := range directories {
		if err := root.Chmod(name, header.FileInfo().Mode().Perm()); err != nil {
			return err
		}

		if err := root.Chtimes(name, header.ModTime, header.ModTime); err != nil {
			return err
		}
	}

	return nil
}

func writeFile(file *os.File, header *tar.Header, contents io.Reader) error {
	_, err := io.Copy(file, contents)

	if chmodErr := file.Chmod(header.FileInfo().Mode().Perm()); err == nil {
		err = chmodErr
	}

	if closeErr := file.Close(); err == nil {
		err = closeErr
	}

	return err
}
