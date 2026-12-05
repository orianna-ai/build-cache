package cmd

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"

	"github.com/klauspost/compress/zstd"
	"github.com/spf13/cobra"

	"github.com/orianna-ai/build-cache/store"
)

var (
	runKey    string
	runOutput string
	runReset  bool
)

var runCmd = &cobra.Command{
	Use:   "run --key KEY --output PATH -- COMMAND [ARG...]",
	Short: "Restore a command's output from the cache, or run the command and save its output",
	Long:  "Restore the file or directory at the output path from the http cache under a key. If nothing is saved under the key, run the command, and if it succeeds, save its output under the key. An output saved under the key is kept rather than saved again, unless it can't be restored, or --reset deletes it before the command runs. A cache that can't be reached never fails the build: the command runs and its output just isn't saved. It exits with the command's status, or 0 if the output was restored.",
	Args:  cobra.MinimumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		err := runCached(cmd.Context(), httpAddress, runKey, runOutput, runReset, args, cmd.ErrOrStderr())

		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			cmd.SilenceErrors = true
		}

		return err
	},
}

func init() {
	rootCmd.AddCommand(runCmd)

	runCmd.Flags().StringVar(&runKey, "key", "", "key the output is saved under")
	runCmd.Flags().StringVar(&runOutput, "output", "", "file or directory the command outputs")
	runCmd.Flags().BoolVar(&runReset, "reset", false, "delete the output saved under the key, then run the command and save its output")

	cobra.CheckErr(runCmd.MarkFlagRequired("key"))
	cobra.CheckErr(runCmd.MarkFlagRequired("output"))
}

func runCached(
	ctx context.Context,
	httpAddress string,
	key string,
	output string,
	reset bool,
	command []string,
	stderr io.Writer,
) error {
	restoreErr := store.ErrNotFound
	if reset {
		if err := deleteOutput(ctx, httpAddress, key); err != nil {
			fmt.Fprintf(stderr, "build-cache: failed to delete %s: %v\n", key, err)
		}
	} else {
		restoreErr = restoreOutput(ctx, httpAddress, key, output)
	}

	if restoreErr == nil {
		return nil
	} else if !errors.Is(restoreErr, store.ErrNotFound) {
		fmt.Fprintf(stderr, "build-cache: failed to restore %s: %v\n", key, restoreErr)
	}

	// The store keeps an entry rather than replacing it, so a saved output that isn't a valid
	// archive is deleted, for the output the command builds to be saved in its place. One that
	// couldn't be downloaded or written to disk is fine for other machines, so it's kept.
	if errors.Is(restoreErr, errCorruptOutput) {
		if err := deleteOutput(ctx, httpAddress, key); err != nil {
			fmt.Fprintf(stderr, "build-cache: failed to delete %s: %v\n", key, err)
		}
	}

	run := exec.CommandContext(ctx, command[0], command[1:]...)
	run.Stdin = os.Stdin
	run.Stdout = os.Stdout
	run.Stderr = os.Stderr

	if err := run.Run(); err != nil {
		return err
	}

	if !reset && errors.Is(restoreErr, store.ErrNotFound) && outputExists(ctx, httpAddress, key) {
		return nil
	}

	if err := saveOutput(ctx, httpAddress, key, output); err != nil {
		fmt.Fprintf(stderr, "build-cache: failed to save %s: %v\n", key, err)
	}

	return nil
}

// deleteOutput deletes the output saved under `key`, if there is one.
func deleteOutput(ctx context.Context, httpAddress string, key string) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodDelete, outputURL(httpAddress, key), nil)
	if err != nil {
		return err
	}

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	response.Body.Close()

	if response.StatusCode < 200 || response.StatusCode > 299 {
		return fmt.Errorf("failed to delete %s: %s", key, response.Status)
	}

	return nil
}

func outputExists(ctx context.Context, httpAddress string, key string) bool {
	request, err := http.NewRequestWithContext(ctx, http.MethodHead, outputURL(httpAddress, key), nil)
	if err != nil {
		return false
	}

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return false
	}
	response.Body.Close()

	return response.StatusCode == http.StatusOK
}

func outputURL(httpAddress string, key string) string {
	return "http://" + httpAddress + "/run/" + url.PathEscape(key)
}

func saveOutput(ctx context.Context, httpAddress string, key string, source string) error {
	if _, err := os.Lstat(source); err != nil {
		return err
	}

	reader, writer := io.Pipe()
	defer reader.Close()

	go func() {
		writer.CloseWithError(packOutput(writer, source))
	}()

	request, err := http.NewRequestWithContext(ctx, http.MethodPut, outputURL(httpAddress, key), reader)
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

func packOutput(writer io.Writer, source string) error {
	zstdWriter, err := zstd.NewWriter(writer, zstd.WithEncoderLevel(zstd.SpeedFastest))
	if err != nil {
		return err
	}

	tarWriter := tar.NewWriter(zstdWriter)

	err = filepath.WalkDir(source, func(file string, entry fs.DirEntry, err error) error {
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

		header.Format = tar.FormatPAX

		relative, err := filepath.Rel(source, file)
		if err != nil {
			return err
		}

		header.Name = "./" + filepath.ToSlash(relative)
		if relative == "." {
			header.Name = "."
		}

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

	return zstdWriter.Close()
}

// errCorruptOutput is returned by `restoreOutput` when the saved output isn't a valid archive, as
// opposed to when it couldn't be downloaded or written to disk.
var errCorruptOutput = errors.New("corrupt output")

// downloadReader reads a response body and remembers the first error reading it, which is a
// failed download rather than a corrupt output.
type downloadReader struct {
	body io.Reader
	err  error
}

func (d *downloadReader) Read(p []byte) (int, error) {
	n, err := d.body.Read(p)
	if err != nil && err != io.EOF && d.err == nil {
		d.err = err
	}

	return n, err
}

// restoreOutput restores the output saved under `key` to `target`. It returns `store.ErrNotFound`
// if there's none, and an error wrapping `errCorruptOutput` if what's saved can't be unpacked.
func restoreOutput(ctx context.Context, httpAddress string, key string, target string) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, outputURL(httpAddress, key), nil)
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

	download := &downloadReader{body: response.Body}

	temporary, err := unpackDownload(download, filepath.Dir(target))
	if temporary != "" {
		defer os.RemoveAll(temporary)
	}

	var pathErr *fs.PathError
	var linkErr *os.LinkError

	switch {
	case err == nil:
	case download.err != nil, errors.As(err, &pathErr), errors.As(err, &linkErr):
		return err
	default:
		return fmt.Errorf("%w: %w", errCorruptOutput, err)
	}

	if err := os.RemoveAll(target); err != nil {
		return err
	}

	return os.Rename(temporary, target)
}

// unpackDownload decompresses and unpacks a downloaded output into a temporary path in `dir`, and
// reads the download to its end, so a corrupt end is found too. It returns the temporary path,
// which is empty if nothing was unpacked.
func unpackDownload(download io.Reader, dir string) (string, error) {
	zstdReader, err := zstd.NewReader(download)
	if err != nil {
		return "", err
	}
	defer zstdReader.Close()

	temporary, err := unpackOutput(tar.NewReader(zstdReader), dir)
	if err != nil {
		return temporary, err
	}

	_, err = io.Copy(io.Discard, zstdReader)

	return temporary, err
}

func unpackOutput(tarReader *tar.Reader, dir string) (string, error) {
	header, err := tarReader.Next()
	if err != nil {
		return "", err
	}

	if path.Clean(header.Name) != "." {
		return "", fmt.Errorf("%q is not the root of an output", header.Name)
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
