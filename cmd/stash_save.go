package cmd

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"

	"github.com/spf13/cobra"
)

var stashSaveKey string

var stashSaveCmd = &cobra.Command{
	Use:   "save --key KEY PATH",
	Short: "Save a file or directory in the cache under a key",
	Long:  "Save a file or directory in the cache under a key, replacing whatever was saved under it before.",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		err := saveStash(cmd.Context(), httpAddress, stashSaveKey, args[0])
		cobra.CheckErr(err)
	},
}

func init() {
	stashCmd.AddCommand(stashSaveCmd)

	stashSaveCmd.Flags().StringVar(&stashSaveKey, "key", "", "key to save it under")

	cobra.CheckErr(stashSaveCmd.MarkFlagRequired("key"))
}

func saveStash(ctx context.Context, httpAddress string, key string, root string) error {
	if _, err := os.Lstat(root); err != nil {
		return err
	}

	reader, writer := io.Pipe()
	defer reader.Close()

	go func() {
		writer.CloseWithError(writeStash(writer, root))
	}()

	request, err := http.NewRequestWithContext(ctx, http.MethodPut, stashURL(httpAddress, key), reader)
	if err != nil {
		return err
	}

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	if response.StatusCode < 200 || response.StatusCode > 299 {
		return fmt.Errorf("failed to save %s: %s", key, response.Status)
	}

	return nil
}

func writeStash(writer io.Writer, root string) error {
	gzipWriter, err := gzip.NewWriterLevel(writer, gzip.BestSpeed)
	if err != nil {
		return err
	}

	tarWriter := tar.NewWriter(gzipWriter)

	err = filepath.WalkDir(root, func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		info, err := entry.Info()
		if err != nil {
			return err
		}

		var link string
		if info.Mode()&fs.ModeSymlink != 0 {
			if link, err = os.Readlink(file); err != nil {
				return err
			}
		}

		header, err := tar.FileInfoHeader(info, link)
		if err != nil {
			return err
		}

		relative, err := filepath.Rel(root, file)
		if err != nil {
			return err
		}

		header.Name = path.Join(stashRoot, filepath.ToSlash(relative))
		if info.IsDir() {
			header.Name += "/"
		}

		if err := tarWriter.WriteHeader(header); err != nil {
			return err
		}

		if !info.Mode().IsRegular() {
			return nil
		}

		contents, err := os.Open(file)
		if err != nil {
			return err
		}
		defer contents.Close()

		_, err = io.Copy(tarWriter, contents)
		return err
	})
	if err != nil {
		return err
	}

	if err := tarWriter.Close(); err != nil {
		return err
	}

	return gzipWriter.Close()
}
