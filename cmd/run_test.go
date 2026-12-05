package cmd

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"

	httpcache "github.com/orianna-ai/build-cache/cache/http"
	"github.com/orianna-ai/build-cache/store"
	"github.com/orianna-ai/build-cache/store/memory"
)

// TestRunCached checks that a miss runs the command and saves its output, that a hit restores the
// output without running the command, that a failed command saves nothing, and that an unreachable
// cache still runs the command.
func TestRunCached(t *testing.T) {
	server := httptest.NewServer(&httpcache.Cache{
		Logger: slog.New(slog.DiscardHandler),
		Store:  memory.NewStore(memory.Config{}),
	})
	defer server.Close()

	address := strings.TrimPrefix(server.URL, "http://")
	ctx := context.Background()
	dir := t.TempDir()
	output := filepath.Join(dir, "out")
	runs := filepath.Join(dir, "runs")

	build := []string{"sh", "-c", `echo built > "$0" && echo run >> "$1"`, output, runs}

	for range 2 {
		if err := runCached(ctx, address, "key", output, false, build, io.Discard); err != nil {
			t.Fatal(err)
		}

		if err := os.Remove(output); err != nil {
			t.Fatal(err)
		}
	}

	if err := runCached(ctx, address, "key", output, false, build, io.Discard); err != nil {
		t.Fatal(err)
	}

	if data, _ := os.ReadFile(output); string(data) != "built\n" {
		t.Fatalf("got output %q, want %q", data, "built\n")
	}

	if data, _ := os.ReadFile(runs); string(data) != "run\n" {
		t.Fatalf("got runs %q, want the command to run once", data)
	}

	fail := []string{"sh", "-c", `echo broken > "$0"; exit 3`, filepath.Join(dir, "failed")}

	var exitErr *exec.ExitError

	err := runCached(ctx, address, "failed", filepath.Join(dir, "failed"), false, fail, io.Discard)
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 3 {
		t.Fatalf("got %v, want exit status 3", err)
	}

	if err := restoreOutput(ctx, address, "failed", filepath.Join(dir, "restored")); err == nil {
		t.Fatal("got the failed command's output saved, want nothing saved")
	}

	unreachable := filepath.Join(dir, "unreachable")
	if err := runCached(ctx, "127.0.0.1:1", "key", unreachable, false, []string{"touch", unreachable}, io.Discard); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(unreachable); err != nil {
		t.Fatalf("got %v, want the command to run without a cache", err)
	}
}

// TestSaveOutput checks that a directory, with a nested executable and a symlink, and a single
// file are stored as zstd-compressed tar archives of entries relative to the saved path, with their modes and
// modification times to the nanosecond.
func TestSaveOutput(t *testing.T) {
	store := memory.NewStore(memory.Config{})

	server := httptest.NewServer(&httpcache.Cache{
		Logger: slog.New(slog.DiscardHandler),
		Store:  store,
	})
	defer server.Close()

	address := strings.TrimPrefix(server.URL, "http://")
	ctx := context.Background()
	dir := t.TempDir()

	writeFile := func(file string, contents string, mode os.FileMode) {
		t.Helper()

		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(file, []byte(contents), mode); err != nil {
			t.Fatal(err)
		}
	}

	app := filepath.Join(dir, "App.app")
	writeFile(filepath.Join(app, "Info.plist"), "plist", 0o644)
	writeFile(filepath.Join(app, "Frameworks", "Lib"), "lib", 0o755)

	if err := os.Symlink("Frameworks/Lib", filepath.Join(app, "Lib")); err != nil {
		t.Fatal(err)
	}

	apk := filepath.Join(dir, "app.apk")
	writeFile(apk, "apk", 0o644)

	modTime := time.Date(2026, 1, 2, 3, 4, 5, 123456789, time.UTC)

	for _, file := range []string{
		filepath.Join(app, "Info.plist"),
		filepath.Join(app, "Frameworks", "Lib"),
		filepath.Join(app, "Frameworks"),
		app,
		apk,
	} {
		if err := os.Chtimes(file, modTime, modTime); err != nil {
			t.Fatal(err)
		}
	}

	if err := saveOutput(ctx, address, "ios", app); err != nil {
		t.Fatal(err)
	}

	if err := saveOutput(ctx, address, "android", apk); err != nil {
		t.Fatal(err)
	}

	if err := saveOutput(ctx, address, "missing", filepath.Join(dir, "missing")); err == nil {
		t.Fatal("got nil error saving a missing path, want one")
	}

	tests := []struct {
		key  string
		want []string
	}{
		{key: "ios", want: []string{
			"./ dir 755",
			"./Frameworks/ dir 755",
			"./Frameworks/Lib file 755 lib",
			"./Info.plist file 644 plist",
			"./Lib symlink Frameworks/Lib",
		}},
		{key: "android", want: []string{
			". file 644 apk",
		}},
	}

	for _, test := range tests {
		t.Run(test.key, func(t *testing.T) {
			body, _, err := store.Get(ctx, "http/run/"+test.key)
			if err != nil {
				t.Fatal(err)
			}
			defer body.Close()

			got := readTestOutput(t, body, modTime)

			if len(got) != len(test.want) {
				t.Fatalf("got entries %q, want %q", got, test.want)
			}

			for i := range got {
				if got[i] != test.want[i] {
					t.Fatalf("got entries %q, want %q", got, test.want)
				}
			}
		})
	}
}

func readTestOutput(t *testing.T, reader io.Reader, modTime time.Time) []string {
	t.Helper()

	zstdReader, err := zstd.NewReader(reader)
	if err != nil {
		t.Fatal(err)
	}
	defer zstdReader.Close()

	tarReader := tar.NewReader(zstdReader)
	entries := []string{}

	for {
		header, err := tarReader.Next()
		if errors.Is(err, io.EOF) {
			return entries
		} else if err != nil {
			t.Fatal(err)
		}

		mode := header.FileInfo().Mode().Perm()

		if header.Typeflag != tar.TypeSymlink && !header.ModTime.Equal(modTime) {
			t.Fatalf("got modification time %v for %s, want %v", header.ModTime, header.Name, modTime)
		}

		switch header.Typeflag {
		case tar.TypeDir:
			entries = append(entries, fmt.Sprintf("%s dir %o", header.Name, mode))

		case tar.TypeReg:
			contents, err := io.ReadAll(tarReader)
			if err != nil {
				t.Fatal(err)
			}

			entries = append(entries, fmt.Sprintf("%s file %o %s", header.Name, mode, contents))

		case tar.TypeSymlink:
			entries = append(entries, header.Name+" symlink "+header.Linkname)
		}
	}
}

// lateStore is a store whose entries are only found by `Stat`, as if they were saved after `Get`
// looked for them, and which counts the entries put in it.
type lateStore struct {
	store.Store
	puts int
}

func (s *lateStore) Get(context.Context, string) (io.ReadCloser, int64, error) {
	return nil, 0, store.ErrNotFound
}

func (s *lateStore) Put(ctx context.Context, key string, body io.Reader, size int64) error {
	s.puts++
	return s.Store.Put(ctx, key, body, size)
}

// TestRunCachedKeepsOutputSavedWhileRunning checks that an output another machine saved while the
// command ran is kept, without sending another.
func TestRunCachedKeepsOutputSavedWhileRunning(t *testing.T) {
	late := &lateStore{Store: memory.NewStore(memory.Config{
		Entries: map[string][]byte{"http/run/key": []byte("saved")},
	})}

	server := httptest.NewServer(&httpcache.Cache{Logger: slog.New(slog.DiscardHandler), Store: late})
	defer server.Close()

	output := filepath.Join(t.TempDir(), "out")
	build := []string{"sh", "-c", `echo built > "$0"`, output}

	if err := runCached(context.Background(), strings.TrimPrefix(server.URL, "http://"), "key", output, false, build, io.Discard); err != nil {
		t.Fatal(err)
	}

	if late.puts != 0 {
		t.Fatalf("got %d puts, want the saved output kept", late.puts)
	}
}

// TestRunCachedReplacesCorruptOutput checks that an output saved under a key that can't be unpacked
// is replaced by the output of the command.
func TestRunCachedReplacesCorruptOutput(t *testing.T) {
	server := httptest.NewServer(&httpcache.Cache{
		Logger: slog.New(slog.DiscardHandler),
		Store: memory.NewStore(memory.Config{
			Entries: map[string][]byte{"http/run/key": []byte("corrupt")},
		}),
	})
	defer server.Close()

	address := strings.TrimPrefix(server.URL, "http://")
	ctx := context.Background()
	dir := t.TempDir()
	output := filepath.Join(dir, "out")

	build := []string{"sh", "-c", `echo built > "$0"`, output}
	if err := runCached(ctx, address, "key", output, false, build, io.Discard); err != nil {
		t.Fatal(err)
	}

	restored := filepath.Join(dir, "restored")
	if err := restoreOutput(ctx, address, "key", restored); err != nil {
		t.Fatalf("got %v, want the corrupt output replaced", err)
	}

	if data, _ := os.ReadFile(restored); string(data) != "built\n" {
		t.Fatalf("got output %q, want %q", data, "built\n")
	}
}

// TestRestoreOutput restores stored directories and files over what's at the target path, with
// their modes and modification times, and checks that a missing key, a corrupt download or an
// output that reaches outside its root leaves the path alone.
func TestRestoreOutput(t *testing.T) {
	memoryStore := memory.NewStore(memory.Config{})

	server := httptest.NewServer(&httpcache.Cache{
		Logger: slog.New(slog.DiscardHandler),
		Store:  memoryStore,
	})
	defer server.Close()

	address := strings.TrimPrefix(server.URL, "http://")
	ctx := context.Background()
	dir := t.TempDir()

	putTestOutput(t, memoryStore, "ios", []testEntry{
		{name: "./", mode: 0o755, kind: tar.TypeDir},
		{name: "./Frameworks/", mode: 0o755, kind: tar.TypeDir},
		{name: "./Frameworks/Lib", mode: 0o755, kind: tar.TypeReg, contents: "lib"},
		{name: "./Info.plist", mode: 0o644, kind: tar.TypeReg, contents: "plist"},
		{name: "./Lib", kind: tar.TypeSymlink, link: "Frameworks/Lib"},
	})
	android := buildTestOutput(t, []testEntry{
		{name: ".", mode: 0o644, kind: tar.TypeReg, contents: "apk"},
	})
	putTestBytes(t, memoryStore, "android", android)

	corrupt := bytes.Clone(android)
	corrupt[len(corrupt)-8] ^= 0xff
	putTestBytes(t, memoryStore, "corrupt", corrupt)

	putTestOutput(t, memoryStore, "escape", []testEntry{
		{name: "./", mode: 0o755, kind: tar.TypeDir},
		{name: "./out", kind: tar.TypeSymlink, link: dir},
		{name: "./out/escaped", mode: 0o644, kind: tar.TypeReg, contents: "escaped"},
	})

	app := filepath.Join(dir, "restored", "App.app")

	if err := os.MkdirAll(app, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(app, "stale"), []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := restoreOutput(ctx, address, "ios", app); err != nil {
		t.Fatal(err)
	}

	assertTestFile(t, filepath.Join(app, "Info.plist"), "plist", 0o644)
	assertTestFile(t, filepath.Join(app, "Lib"), "lib", 0o755)
	assertTestModTime(t, app)
	assertTestModTime(t, filepath.Join(app, "Frameworks"))

	if _, err := os.Stat(filepath.Join(app, "stale")); !os.IsNotExist(err) {
		t.Fatalf("got %v for the stale file, want it removed", err)
	}

	apk := filepath.Join(dir, "restored", "app.apk")

	if err := restoreOutput(ctx, address, "android", apk); err != nil {
		t.Fatal(err)
	}

	assertTestFile(t, apk, "apk", 0o644)

	if err := restoreOutput(ctx, address, "missing", filepath.Join(dir, "restored", "missing")); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("got %v restoring a missing key, want %v", err, store.ErrNotFound)
	}

	for _, key := range []string{"missing", "corrupt", "escape"} {
		target := filepath.Join(dir, "restored", key)

		if err := restoreOutput(ctx, address, key, target); err == nil {
			t.Fatalf("got nil error restoring %s, want one", key)
		}

		if _, err := os.Lstat(target); !os.IsNotExist(err) {
			t.Fatalf("got %v for %s's path, want nothing there", err, key)
		}
	}

	if _, err := os.Lstat(filepath.Join(dir, "escaped")); !os.IsNotExist(err) {
		t.Fatalf("got %v for a file outside the output, want nothing there", err)
	}

	entries, err := os.ReadDir(filepath.Join(dir, "restored"))
	if err != nil {
		t.Fatal(err)
	}

	if len(entries) != 2 {
		t.Fatalf("got %d entries next to the restored paths, want 2 with no temporary ones", len(entries))
	}
}

type testEntry struct {
	name     string
	mode     int64
	kind     byte
	contents string
	link     string
}

var testModTime = time.Date(2026, 1, 2, 3, 4, 5, 123456789, time.UTC)

func buildTestOutput(t *testing.T, entries []testEntry) []byte {
	t.Helper()

	var buffer bytes.Buffer

	zstdWriter, err := zstd.NewWriter(&buffer)
	if err != nil {
		t.Fatal(err)
	}

	tarWriter := tar.NewWriter(zstdWriter)

	for _, entry := range entries {
		header := &tar.Header{
			Format:   tar.FormatPAX,
			Linkname: entry.link,
			Mode:     entry.mode,
			ModTime:  testModTime,
			Name:     entry.name,
			Size:     int64(len(entry.contents)),
			Typeflag: entry.kind,
		}

		if err := tarWriter.WriteHeader(header); err != nil {
			t.Fatal(err)
		}

		if _, err := tarWriter.Write([]byte(entry.contents)); err != nil {
			t.Fatal(err)
		}
	}

	if err := tarWriter.Close(); err != nil {
		t.Fatal(err)
	}

	if err := zstdWriter.Close(); err != nil {
		t.Fatal(err)
	}

	return buffer.Bytes()
}

func putTestOutput(t *testing.T, memoryStore *memory.Store, key string, entries []testEntry) {
	t.Helper()

	putTestBytes(t, memoryStore, key, buildTestOutput(t, entries))
}

func putTestBytes(t *testing.T, memoryStore *memory.Store, key string, output []byte) {
	t.Helper()

	err := memoryStore.Put(context.Background(), "http/run/"+key, bytes.NewReader(output), int64(len(output)))
	if err != nil {
		t.Fatal(err)
	}
}

func assertTestModTime(t *testing.T, file string) {
	t.Helper()

	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}

	if !info.ModTime().Equal(testModTime) {
		t.Fatalf("got modification time %v for %s, want %v", info.ModTime(), file, testModTime)
	}
}

func assertTestFile(t *testing.T, file string, contents string, mode os.FileMode) {
	t.Helper()

	got, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}

	if string(got) != contents {
		t.Fatalf("got %q in %s, want %q", got, file, contents)
	}

	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}

	if info.Mode().Perm() != mode {
		t.Fatalf("got mode %v for %s, want %v", info.Mode().Perm(), file, mode)
	}

	assertTestModTime(t, file)
}

// TestRunCachedResets checks that --reset deletes the saved output, runs the command although an
// output was saved, and saves its output in place of the old one.
func TestRunCachedResets(t *testing.T) {
	server := httptest.NewServer(&httpcache.Cache{
		Logger: slog.New(slog.DiscardHandler),
		Store:  memory.NewStore(memory.Config{}),
	})
	defer server.Close()

	address := strings.TrimPrefix(server.URL, "http://")
	ctx := context.Background()
	dir := t.TempDir()
	output := filepath.Join(dir, "out")

	for _, contents := range []string{"old", "new"} {
		build := []string{"sh", "-c", `echo "$1" > "$0"`, output, contents}
		if err := runCached(ctx, address, "key", output, true, build, io.Discard); err != nil {
			t.Fatal(err)
		}
	}

	restored := filepath.Join(dir, "restored")
	if err := restoreOutput(ctx, address, "key", restored); err != nil {
		t.Fatal(err)
	}

	if data, _ := os.ReadFile(restored); string(data) != "new\n" {
		t.Fatalf("got output %q, want %q", data, "new\n")
	}
}

// cutStore serves every entry as its full size but cuts the body off after its first byte, like a
// download that drops.
type cutStore struct {
	store.Store
}

func (s *cutStore) Get(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	body, size, err := s.Store.Get(ctx, key)
	if err != nil {
		return nil, 0, err
	}

	return struct {
		io.Reader
		io.Closer
	}{io.LimitReader(body, 1), body}, size, nil
}

// TestRunCachedKeepsOutputItCantDownload checks that an output whose download fails is kept for
// other machines rather than deleted.
func TestRunCachedKeepsOutputItCantDownload(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	output := filepath.Join(dir, "out")
	build := []string{"sh", "-c", `echo built > "$0"`, output}

	saved := memory.NewStore(memory.Config{})
	server := httptest.NewServer(&httpcache.Cache{Logger: slog.New(slog.DiscardHandler), Store: saved})
	defer server.Close()

	if err := runCached(ctx, strings.TrimPrefix(server.URL, "http://"), "key", output, false, build, io.Discard); err != nil {
		t.Fatal(err)
	}

	cut := httptest.NewServer(&httpcache.Cache{Logger: slog.New(slog.DiscardHandler), Store: &cutStore{Store: saved}})
	defer cut.Close()

	err := restoreOutput(ctx, strings.TrimPrefix(cut.URL, "http://"), "key", filepath.Join(dir, "restored"))
	if err == nil || errors.Is(err, errCorruptOutput) {
		t.Fatalf("got %v, want a failed download that isn't a corrupt output", err)
	}

	// The command fails, so nothing it builds could take the place of a deleted output.
	if err := runCached(ctx, strings.TrimPrefix(cut.URL, "http://"), "key", output, false, []string{"false"}, io.Discard); err == nil {
		t.Fatal("got no error from a command that fails")
	}

	if _, err := saved.Stat(ctx, "http/run/key"); err != nil {
		t.Fatalf("got %v, want the output kept", err)
	}
}
