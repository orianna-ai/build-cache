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
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/klauspost/compress/zstd"
	"github.com/spf13/cobra"

	"github.com/orianna-ai/build-cache/store"
)

var artifactCmd = &cobra.Command{
	Use:   "artifact",
	Short: "Save and restore outputs under a key",
	Long:  "Save outputs under a key and restore them, falling back to the outputs saved most recently under a prefix. A cache that can't be reached never fails the build.",
}

func init() {
	rootCmd.AddCommand(artifactCmd)
}

// restoreCached restores `outputs` from the entry at `key`, or if there's none, the entry stored
// most recently under the first of `restorePrefixes` that has one, and returns the key it restored.
// It returns "" if there's nothing to restore, or if restoring fails, which is only reported to
// `stderr`.
func restoreCached(
	ctx context.Context,
	httpAddress string,
	key string,
	restorePrefixes []string,
	outputs []string,
	stderr io.Writer,
) string {
	restored, err := restoreArtifact(ctx, httpAddress, key, restorePrefixes, outputs, stderr)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		fmt.Fprintf(stderr, "build-cache: failed to restore %s: %v\n", key, err)
	}

	if err != nil {
		return ""
	}

	return restored
}

// saveCached saves `outputs` at `key`, unless there's already an entry there. Failing to save is
// only reported to `stderr`.
func saveCached(ctx context.Context, httpAddress string, key string, outputs []string, stderr io.Writer) {
	if artifactExists(ctx, httpAddress, key) {
		return
	}

	if err := saveArtifact(ctx, httpAddress, key, outputs); err != nil {
		fmt.Fprintf(stderr, "build-cache: failed to save %s: %v\n", key, err)
	}
}

// artifactsPath is the path in the HTTP cache that outputs are saved under.
const artifactsPath = "/artifacts/"

// checkKey fails unless `key` is a clean relative path, which the cache stores under exactly that
// name.
func checkKey(key string) error {
	if key == "" || key == "." || key == ".." || strings.HasPrefix(key, "../") || path.IsAbs(key) ||
		path.Clean(key) != key {
		return fmt.Errorf("%q isn't a clean relative path", key)
	}

	return nil
}

// checkPrefix fails unless `prefix` is a clean relative path, optionally followed by a slash.
func checkPrefix(prefix string) error {
	if err := checkKey(strings.TrimSuffix(prefix, "/")); err != nil {
		return fmt.Errorf("%q isn't a clean relative path", prefix)
	}

	return nil
}

// checkOutputs fails if one output is inside another, since restoring one would replace the other.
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

// artifactExists reports whether there's an entry at `key`, treating a failed request as none.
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

// artifactURL is the URL of the entry at `key` in the HTTP cache at `httpAddress`.
func artifactURL(httpAddress string, key string) string {
	return "http://" + httpAddress + artifactsPath + url.PathEscape(key)
}

// saveArtifact streams `outputs` to the entry at `key` as they're packed, without writing the
// archive to disk first.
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

// packOutputs writes `outputs` to `writer` as a zstd-compressed tar archive.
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

// outputName is the name an output is archived under, which unpacking matches it by.
func outputName(output string) string {
	return filepath.ToSlash(filepath.Clean(output))
}

// packOutput archives the file or directory `output` under `name`, keeping its permissions,
// modification times and symlinks.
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

// restoreArtifact replaces each of `outputs` that's in the entry at `key`, or if there's none, the
// entry stored most recently under the first of `restorePrefixes` that has one, and returns the key
// it restored. An output that's only in the entry or only in `outputs` is noted on `stderr`. It
// returns `store.ErrNotFound` if there's no entry to restore, and fails if the entry holds none of
// `outputs`.
func restoreArtifact(
	ctx context.Context,
	httpAddress string,
	key string,
	restorePrefixes []string,
	outputs []string,
	stderr io.Writer,
) (string, error) {
	query := url.Values{}
	for _, prefix := range restorePrefixes {
		query.Add("restore-prefix", artifactsPath+prefix)
	}

	address := artifactURL(httpAddress, key)
	if len(query) > 0 {
		address += "?" + query.Encode()
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return "", err
	}

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()

	if response.StatusCode == http.StatusNotFound {
		return "", store.ErrNotFound
	} else if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("failed to restore %s: %s", key, response.Status)
	}

	// A cache that doesn't name the entry ignores the prefixes, so its hit is the entry at `key`.
	restored := key
	if header := response.Header.Get("Build-Cache-Key"); header != "" {
		restored = strings.TrimPrefix(header, artifactsPath)
	}

	return restored, unpackOutputs(response.Body, outputs, stderr)
}

// unpackOutputs unpacks each of `outputs` in the archive next to where it goes, and only once the
// whole archive has been read moves each into place, so an archive that fails to unpack leaves the
// outputs as they were. An output in the archive that isn't one of `outputs` is skipped, a
// directory along with the entries that follow it under its name, and one of `outputs` that isn't
// in the archive is left as it is, both noted on `stderr`. It fails if the archive holds none of
// `outputs`, or holds one twice.
func unpackOutputs(reader io.Reader, outputs []string, stderr io.Writer) error {
	zstdReader, err := zstd.NewReader(reader)
	if err != nil {
		return err
	}
	defer zstdReader.Close()

	unpacked := make([]string, len(outputs))
	defer func() {
		for _, temporary := range unpacked {
			if temporary != "" {
				os.RemoveAll(temporary)
			}
		}
	}()

	entries := &tarEntries{reader: tar.NewReader(zstdReader)}

	skippedPrefix := ""

	for {
		header, err := entries.Next()
		if errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return err
		}

		if skippedPrefix != "" && strings.HasPrefix(header.Name, skippedPrefix) {
			continue
		}

		skippedPrefix = ""
		name := path.Clean(header.Name)

		index := slices.IndexFunc(outputs, func(output string) bool {
			return outputName(output) == name
		})
		if index < 0 {
			fmt.Fprintf(stderr, "build-cache: skipped %s, which isn't one of the outputs\n", name)

			if header.Typeflag == tar.TypeDir {
				skippedPrefix = strings.TrimSuffix(name, "/") + "/"
			}

			continue
		}

		if unpacked[index] != "" {
			return fmt.Errorf("%q is in the archive twice", header.Name)
		}

		if err := os.MkdirAll(filepath.Dir(outputs[index]), 0o755); err != nil {
			return err
		}

		unpacked[index], err = unpackOutput(entries, header, filepath.Dir(outputs[index]), strings.TrimSuffix(name, "/")+"/")
		if err != nil {
			return err
		}
	}

	if _, err := io.Copy(io.Discard, zstdReader); err != nil {
		return err
	}

	if !slices.ContainsFunc(unpacked, func(temporary string) bool { return temporary != "" }) {
		return errors.New("none of the outputs are in the archive")
	}

	for i, output := range outputs {
		if unpacked[i] == "" {
			fmt.Fprintf(stderr, "build-cache: kept %s, which isn't in the archive\n", output)

			continue
		}

		if err := os.RemoveAll(output); err != nil {
			return err
		}

		if err := os.Rename(unpacked[i], output); err != nil {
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

// Next returns the next entry, or the last one again if it was unread.
func (t *tarEntries) Next() (*tar.Header, error) {
	if t.unread {
		t.unread = false

		return t.header, nil
	}

	header, err := t.reader.Next()
	t.header = header

	return header, err
}

// Unread makes the next `Next` return the entry the last one returned.
func (t *tarEntries) Unread() {
	t.unread = true
}

// unpackOutput unpacks the file or directory `header` starts into a temporary path in `dir`, and
// returns that path. A directory's entries are those that follow it under `prefix`.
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

// unpackDirectory unpacks the entries under `prefix` into `dir`, which none of them can escape. It
// sets each directory's permissions and modification time last, since a read-only directory can't
// be unpacked into and unpacking into one changes its modification time.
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

// writeFile writes `contents` to `file` with the permissions in `header`, and closes it.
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
