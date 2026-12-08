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
	"slices"
	"strings"

	"github.com/klauspost/compress/zstd"
	"github.com/spf13/cobra"

	"github.com/orianna-ai/build-cache/store"
)

var (
	runKey     string
	runOutputs []string
	runReset   bool
)

var runCmd = &cobra.Command{
	Use:   "run --key KEY --output PATH [--output PATH...] -- COMMAND [ARG...]",
	Short: "Restore a command's outputs from the cache, or run the command and save its outputs",
	Long:  "Restore the files or directories at the output paths from the http cache under a key. If nothing is saved under the key, run the command, and if it succeeds, save its outputs under the key. Outputs are restored to the paths they were saved from. Outputs that can't be unpacked are deleted, and replaced once the command succeeds, as any outputs are with --reset; ones that couldn't be downloaded are kept. A cache that can't be reached never fails the build: the command runs and its outputs just aren't saved. It exits with the command's status, or 0 if the outputs were restored.",
	Args:  cobra.MinimumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		err := runCached(cmd.Context(), httpAddress, runKey, runOutputs, runReset, args, cmd.ErrOrStderr())

		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			cmd.SilenceErrors = true
		}

		return err
	},
}

func init() {
	rootCmd.AddCommand(runCmd)

	runCmd.Flags().StringVar(&runKey, "key", "", "key the outputs are saved under")
	runCmd.Flags().StringArrayVar(&runOutputs, "output", nil, "file or directory the command outputs, repeated for each one")
	runCmd.Flags().BoolVar(&runReset, "reset", false, "run the command and replace the outputs saved under the key")

	cobra.CheckErr(runCmd.MarkFlagRequired("key"))
	cobra.CheckErr(runCmd.MarkFlagRequired("output"))
}

func runCached(
	ctx context.Context,
	httpAddress string,
	key string,
	outputs []string,
	reset bool,
	command []string,
	stderr io.Writer,
) error {
	if err := checkOutputs(outputs); err != nil {
		return err
	}

	restoreErr := store.ErrNotFound
	if !reset {
		restoreErr = restoreArtifact(ctx, httpAddress, key, outputs)
	}

	if restoreErr == nil {
		return nil
	} else if !errors.Is(restoreErr, store.ErrNotFound) {
		fmt.Fprintf(stderr, "build-cache: failed to restore %s: %v\n", key, restoreErr)
	}

	run := exec.CommandContext(ctx, command[0], command[1:]...)
	run.Stdin = os.Stdin
	run.Stdout = os.Stdout
	run.Stderr = os.Stderr

	if err := run.Run(); err != nil {
		return err
	}

	if !reset && artifactExists(ctx, httpAddress, key) {
		return nil
	}

	if reset {
		if err := deleteArtifact(ctx, httpAddress, key); err != nil {
			fmt.Fprintf(stderr, "build-cache: failed to delete %s: %v\n", key, err)
		}
	}

	if err := saveArtifact(ctx, httpAddress, key, outputs); err != nil {
		fmt.Fprintf(stderr, "build-cache: failed to save %s: %v\n", key, err)
	}

	return nil
}

// checkOutputs checks that no output is inside another, since restoring one would replace the other.
func checkOutputs(outputs []string) error {
	for i, output := range outputs {
		for _, other := range outputs[i+1:] {
			relative, err := filepath.Rel(filepath.Clean(output), filepath.Clean(other))
			if err == nil && (relative == "." || filepath.IsLocal(relative)) {
				return fmt.Errorf("%s and %s overlap", output, other)
			}

			relative, err = filepath.Rel(filepath.Clean(other), filepath.Clean(output))
			if err == nil && filepath.IsLocal(relative) {
				return fmt.Errorf("%s and %s overlap", output, other)
			}
		}
	}

	return nil
}

// deleteOutput deletes the output saved under `key`.
func deleteArtifact(ctx context.Context, httpAddress string, key string) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodDelete, artifactURL(httpAddress, key), nil)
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

func artifactExists(ctx context.Context, httpAddress string, key string) bool {
	request, err := http.NewRequestWithContext(ctx, http.MethodHead, artifactURL(httpAddress, key), nil)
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

func artifactURL(httpAddress string, key string) string {
	return "http://" + httpAddress + "/run/" + url.PathEscape(key)
}

// saveArtifact saves the outputs under `key` as one artifact, a zstd-compressed tar archive with each
// output under its path.
func saveArtifact(ctx context.Context, httpAddress string, key string, outputs []string) error {
	for _, output := range outputs {
		if _, err := os.Lstat(output); err != nil {
			return err
		}
	}

	reader, writer := io.Pipe()
	defer reader.Close()

	go func() {
		writer.CloseWithError(packOutputs(writer, outputs))
	}()

	request, err := http.NewRequestWithContext(ctx, http.MethodPut, artifactURL(httpAddress, key), reader)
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

func packOutputs(writer io.Writer, outputs []string) error {
	zstdWriter, err := zstd.NewWriter(writer, zstd.WithEncoderLevel(zstd.SpeedFastest))
	if err != nil {
		return err
	}

	tarWriter := tar.NewWriter(zstdWriter)

	for _, output := range outputs {
		if err := packOutput(tarWriter, output, outputName(output)); err != nil {
			return err
		}
	}

	if err := tarWriter.Close(); err != nil {
		return err
	}

	return zstdWriter.Close()
}

// outputName is the name an output has in the archive, which is its path.
func outputName(output string) string {
	return filepath.ToSlash(filepath.Clean(output))
}

func packOutput(tarWriter *tar.Writer, output string, name string) error {
	return filepath.WalkDir(output, func(file string, entry fs.DirEntry, err error) error {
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

		relative, err := filepath.Rel(output, file)
		if err != nil {
			return err
		}

		header.Name = strings.TrimSuffix(name, "/") + "/" + filepath.ToSlash(relative)
		if relative == "." {
			header.Name = name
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
}

// restoreArtifact restores the outputs from the artifact saved under `key`, and replaces each only
// once all of them are unpacked. An artifact that arrives whole and can't be unpacked is deleted.
func restoreArtifact(ctx context.Context, httpAddress string, key string, outputs []string) error {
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

	err = unpackOutputs(response.Body, outputs)
	if err == nil {
		return nil
	}

	if _, downloadErr := io.Copy(io.Discard, response.Body); downloadErr == nil {
		if deleteErr := deleteArtifact(ctx, httpAddress, key); deleteErr != nil {
			return errors.Join(err, deleteErr)
		}
	}

	return err
}

// unpackOutputs unpacks an artifact from `reader` to `outputs`.
func unpackOutputs(reader io.Reader, outputs []string) error {
	zstdReader, err := zstd.NewReader(reader)
	if err != nil {
		return err
	}
	defer zstdReader.Close()

	temporaries := make([]string, len(outputs))
	defer func() {
		for _, temporary := range temporaries {
			if temporary != "" {
				os.RemoveAll(temporary)
			}
		}
	}()

	entries := &tarEntries{reader: tar.NewReader(zstdReader)}

	for range outputs {
		header, err := entries.Next()
		if err != nil {
			return err
		}

		name := path.Clean(header.Name)

		index := slices.IndexFunc(outputs, func(output string) bool {
			return outputName(output) == name
		})
		if index < 0 || temporaries[index] != "" {
			return fmt.Errorf("%q is not one of the outputs", header.Name)
		}

		if err := os.MkdirAll(filepath.Dir(outputs[index]), 0o755); err != nil {
			return err
		}

		temporaries[index], err = unpackOutput(entries, header, filepath.Dir(outputs[index]), strings.TrimSuffix(name, "/")+"/")
		if err != nil {
			return err
		}
	}

	if header, err := entries.Next(); !errors.Is(err, io.EOF) {
		if err != nil {
			return err
		}

		return fmt.Errorf("%q is not one of the outputs", header.Name)
	}

	if _, err := io.Copy(io.Discard, zstdReader); err != nil {
		return err
	}

	for i, output := range outputs {
		if err := os.RemoveAll(output); err != nil {
			return err
		}

		if err := os.Rename(temporaries[i], output); err != nil {
			return err
		}
	}

	return nil
}

// tarEntries reads a tar archive's entries, and can take back the last one so it is read again.
type tarEntries struct {
	reader *tar.Reader
	header *tar.Header
	unread bool
}

func (t *tarEntries) Next() (*tar.Header, error) {
	if t.unread {
		t.unread = false

		return t.header, nil
	}

	header, err := t.reader.Next()
	t.header = header

	return header, err
}

func (t *tarEntries) Unread() {
	t.unread = true
}

// unpackOutput unpacks the output whose first entry is `header` into a temporary file or directory
// in `dir`, and returns its path. A directory's entries are the ones named under `prefix`.
func unpackOutput(entries *tarEntries, header *tar.Header, dir string, prefix string) (string, error) {
	switch header.Typeflag {
	case tar.TypeDir:
		temporary, err := os.MkdirTemp(dir, ".build-cache-*")
		if err != nil {
			return "", err
		}

		if err := unpackDirectory(entries, temporary, header, prefix); err != nil {
			os.RemoveAll(temporary)
			return "", err
		}

		return temporary, nil

	case tar.TypeReg:
		file, err := os.CreateTemp(dir, ".build-cache-*")
		if err != nil {
			return "", err
		}

		err = writeFile(file, header, entries.reader)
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

func unpackDirectory(entries *tarEntries, dir string, rootHeader *tar.Header, prefix string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()

	directories := map[string]*tar.Header{".": rootHeader}

	for {
		header, err := entries.Next()
		if errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return err
		}

		if !strings.HasPrefix(header.Name, prefix) {
			entries.Unread()

			break
		}

		name := path.Clean(strings.TrimPrefix(header.Name, prefix))

		switch header.Typeflag {
		case tar.TypeDir:
			err = root.MkdirAll(name, header.FileInfo().Mode().Perm())
			directories[name] = header

		case tar.TypeReg:
			var file *os.File
			if file, err = root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600); err == nil {
				err = writeFile(file, header, entries.reader)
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
