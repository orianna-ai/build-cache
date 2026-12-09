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
	"slices"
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
		if err := runCached(ctx, address, "key", nil, []string{output}, build, io.Discard); err != nil {
			t.Fatal(err)
		}

		if err := os.Remove(output); err != nil {
			t.Fatal(err)
		}
	}

	if err := runCached(ctx, address, "key", nil, []string{output}, build, io.Discard); err != nil {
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

	err := runCached(ctx, address, "failed", nil, []string{filepath.Join(dir, "failed")}, fail, io.Discard)
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 3 {
		t.Fatalf("got %v, want exit status 3", err)
	}

	if _, err := restoreArtifact(ctx, address, "failed", nil, []string{filepath.Join(dir, "restored")}); err == nil {
		t.Fatal("got the failed command's output saved, want nothing saved")
	}

	unreachable := filepath.Join(dir, "unreachable")
	if err := runCached(ctx, "127.0.0.1:1", "key", nil, []string{unreachable}, []string{"touch", unreachable}, io.Discard); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(unreachable); err != nil {
		t.Fatalf("got %v, want the command to run without a cache", err)
	}
}

// TestRunCachedRestorePrefix checks that a miss restores the output saved most recently under a
// restore prefix, runs the command over it and saves the result under the key, and that a hit on
// the key, even one the cache cleans, restores it without running the command.
func TestRunCachedRestorePrefix(t *testing.T) {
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

	build := []string{"sh", "-c", `echo built >> "$0" && echo run >> "$1"`, output, runs}
	prefixes := []string{"missing-", "snapshot-"}

	if err := runCached(ctx, address, "snapshot-1", prefixes, []string{output}, build, io.Discard); err != nil {
		t.Fatal(err)
	}

	if err := os.Remove(output); err != nil {
		t.Fatal(err)
	}

	if err := runCached(ctx, address, "snapshot-2", prefixes, []string{output}, build, io.Discard); err != nil {
		t.Fatal(err)
	}

	if data, _ := os.ReadFile(output); string(data) != "built\nbuilt\n" {
		t.Fatalf("got output %q, want the command run over the restored output", data)
	}

	if err := os.Remove(output); err != nil {
		t.Fatal(err)
	}

	if err := runCached(ctx, address, "snapshot-2", prefixes, []string{output}, build, io.Discard); err != nil {
		t.Fatal(err)
	}

	if data, _ := os.ReadFile(output); string(data) != "built\nbuilt\n" {
		t.Fatalf("got output %q, want the output saved under snapshot-2", data)
	}

	if data, _ := os.ReadFile(runs); string(data) != "run\nrun\n" {
		t.Fatalf("got runs %q, want the command to run twice", data)
	}

	for range 2 {
		if err := runCached(ctx, address, "deps/", prefixes, []string{output}, build, io.Discard); err != nil {
			t.Fatal(err)
		}
	}

	if data, _ := os.ReadFile(runs); string(data) != "run\nrun\nrun\n" {
		t.Fatalf("got runs %q, want a hit on a key the cache cleans to skip the command", data)
	}
}

// TestRestoreAndSaveCached checks that saving stores outputs under a key and leaves an entry already
// there alone, and that restoring returns the key it restored, falling back to a restore prefix,
// or "" on a miss.
func TestRestoreAndSaveCached(t *testing.T) {
	server := httptest.NewServer(&httpcache.Cache{
		Logger: slog.New(slog.DiscardHandler),
		Store:  memory.NewStore(memory.Config{}),
	})
	defer server.Close()

	address := strings.TrimPrefix(server.URL, "http://")
	ctx := context.Background()
	output := filepath.Join(t.TempDir(), "out")

	for _, data := range []string{"first", "second"} {
		if err := os.WriteFile(output, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}

		saveCached(ctx, address, "snapshot-1", []string{output}, io.Discard)
	}

	if restored := restoreCached(ctx, address, "missing", nil, []string{output}, io.Discard); restored != "" {
		t.Fatalf("got %q restored, want a miss", restored)
	}

	if data, _ := os.ReadFile(output); string(data) != "second" {
		t.Fatalf("got output %q, want a miss to leave it alone", data)
	}

	tests := []struct {
		name     string
		key      string
		prefixes []string
		want     string
	}{
		{name: "exact", key: "snapshot-1", want: "snapshot-1"},
		{name: "cleaned", key: "snapshot-1/", want: "snapshot-1"},
		{name: "fallback", key: "snapshot-2", prefixes: []string{"none-", "snapshot-"}, want: "snapshot-1"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := os.Remove(output); err != nil {
				t.Fatal(err)
			}

			if restored := restoreCached(ctx, address, test.key, test.prefixes, []string{output}, io.Discard); restored != test.want {
				t.Fatalf("got %q restored, want %q", restored, test.want)
			}

			if data, _ := os.ReadFile(output); string(data) != "first" {
				t.Fatalf("got output %q, want the first save kept", data)
			}
		})
	}
}

// TestSaveOutput checks that a directory, with a nested executable and a symlink, and a single
// file are stored as zstd-compressed tar archives of entries under the saved path, with their
// modes and modification times to the nanosecond.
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

	if err := saveArtifact(ctx, address, "ios", []string{app}); err != nil {
		t.Fatal(err)
	}

	if err := saveArtifact(ctx, address, "android", []string{apk}); err != nil {
		t.Fatal(err)
	}

	if err := saveArtifact(ctx, address, "missing", []string{filepath.Join(dir, "missing")}); err == nil {
		t.Fatal("got nil error saving a missing path, want one")
	}

	tests := []struct {
		key  string
		want []string
	}{
		{key: "ios", want: []string{
			app + "/ dir 755",
			app + "/Frameworks/ dir 755",
			app + "/Frameworks/Lib file 755 lib",
			app + "/Info.plist file 644 plist",
			app + "/Lib symlink Frameworks/Lib",
		}},
		{key: "android", want: []string{
			apk + " file 644 apk",
		}},
	}

	for _, test := range tests {
		t.Run(test.key, func(t *testing.T) {
			body, _, err := store.Get(ctx, "http/artifacts/"+test.key)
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
		Entries: map[string][]byte{"http/artifacts/key": []byte("saved")},
	})}

	server := httptest.NewServer(&httpcache.Cache{Logger: slog.New(slog.DiscardHandler), Store: late})
	defer server.Close()

	output := filepath.Join(t.TempDir(), "out")
	build := []string{"sh", "-c", `echo built > "$0"`, output}

	if err := runCached(context.Background(), strings.TrimPrefix(server.URL, "http://"), "key", nil, []string{output}, build, io.Discard); err != nil {
		t.Fatal(err)
	}

	if late.puts != 0 {
		t.Fatalf("got %d puts, want the saved output kept", late.puts)
	}
}

// TestRunCachedRunsOverCorruptOutput checks that an output saved under a key that can't be unpacked
// is a miss: the command runs, and the saved output is kept rather than replaced.
func TestRunCachedRunsOverCorruptOutput(t *testing.T) {
	server := httptest.NewServer(&httpcache.Cache{
		Logger: slog.New(slog.DiscardHandler),
		Store: memory.NewStore(memory.Config{
			Entries: map[string][]byte{"http/artifacts/key": []byte("corrupt")},
		}),
	})
	defer server.Close()

	address := strings.TrimPrefix(server.URL, "http://")
	ctx := context.Background()
	dir := t.TempDir()
	output := filepath.Join(dir, "out")

	build := []string{"sh", "-c", `echo built > "$0"`, output}
	if err := runCached(ctx, address, "key", nil, []string{output}, build, io.Discard); err != nil {
		t.Fatal(err)
	}

	if data, _ := os.ReadFile(output); string(data) != "built\n" {
		t.Fatalf("got output %q, want %q", data, "built\n")
	}
}

// TestRestoreOutput restores stored directories and files over what's at the target path, with
// their modes and modification times, and checks that a missing key, a corrupt download, an output
// saved from another path or one that reaches outside its root leaves the path alone.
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

	app := filepath.Join(dir, "restored", "App.app")
	apk := filepath.Join(dir, "restored", "app.apk")
	escape := filepath.Join(dir, "restored", "escape")

	putTestOutput(t, memoryStore, "ios", []testEntry{
		{name: app + "/", mode: 0o755, kind: tar.TypeDir},
		{name: app + "/Frameworks/", mode: 0o755, kind: tar.TypeDir},
		{name: app + "/Frameworks/Lib", mode: 0o755, kind: tar.TypeReg, contents: "lib"},
		{name: app + "/Info.plist", mode: 0o644, kind: tar.TypeReg, contents: "plist"},
		{name: app + "/Lib", kind: tar.TypeSymlink, link: "Frameworks/Lib"},
	})
	putTestOutput(t, memoryStore, "android", []testEntry{
		{name: apk, mode: 0o644, kind: tar.TypeReg, contents: "apk"},
	})

	corrupt := buildTestOutput(t, []testEntry{
		{name: filepath.Join(dir, "restored", "corrupt"), mode: 0o644, kind: tar.TypeReg, contents: "apk"},
	})
	corrupt[len(corrupt)-8] ^= 0xff
	putTestBytes(t, memoryStore, "corrupt", corrupt)

	putTestOutput(t, memoryStore, "elsewhere", []testEntry{
		{name: filepath.Join(dir, "saved", "elsewhere"), mode: 0o644, kind: tar.TypeReg, contents: "apk"},
	})

	putTestOutput(t, memoryStore, "escape", []testEntry{
		{name: escape + "/", mode: 0o755, kind: tar.TypeDir},
		{name: escape + "/out", kind: tar.TypeSymlink, link: dir},
		{name: escape + "/out/escaped", mode: 0o644, kind: tar.TypeReg, contents: "escaped"},
	})

	if err := os.MkdirAll(app, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(app, "stale"), []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := restoreArtifact(ctx, address, "ios", nil, []string{app}); err != nil {
		t.Fatal(err)
	}

	assertTestFile(t, filepath.Join(app, "Info.plist"), "plist", 0o644)
	assertTestFile(t, filepath.Join(app, "Lib"), "lib", 0o755)
	assertTestModTime(t, app)
	assertTestModTime(t, filepath.Join(app, "Frameworks"))

	if _, err := os.Stat(filepath.Join(app, "stale")); !os.IsNotExist(err) {
		t.Fatalf("got %v for the stale file, want it removed", err)
	}

	if _, err := restoreArtifact(ctx, address, "android", nil, []string{apk}); err != nil {
		t.Fatal(err)
	}

	assertTestFile(t, apk, "apk", 0o644)

	if _, err := restoreArtifact(ctx, address, "missing", nil, []string{filepath.Join(dir, "restored", "missing")}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("got %v restoring a missing key, want %v", err, store.ErrNotFound)
	}

	for _, key := range []string{"missing", "corrupt", "elsewhere", "escape"} {
		target := filepath.Join(dir, "restored", key)

		if _, err := restoreArtifact(ctx, address, key, nil, []string{target}); err == nil {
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

	err := memoryStore.Put(context.Background(), "http/artifacts/"+key, bytes.NewReader(output), int64(len(output)))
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

// TestRunCachedSavesEachOutput checks that the outputs saved under a key are each restored to their
// own path, in whatever order they are asked for, and that a key that doesn't hold exactly the
// outputs asked for restores none of them.
func TestRunCachedSavesEachOutput(t *testing.T) {
	server := httptest.NewServer(&httpcache.Cache{
		Logger: slog.New(slog.DiscardHandler),
		Store:  memory.NewStore(memory.Config{}),
	})
	defer server.Close()

	address := strings.TrimPrefix(server.URL, "http://")
	ctx := context.Background()
	dir := t.TempDir()
	outputs := []string{
		filepath.Join(dir, "build", "app"),
		filepath.Join(dir, "cache", "deps"),
		filepath.Join(dir, "log"),
	}

	build := []string{"sh", "-c", `mkdir -p "$0/bin" "$1" && echo app > "$0/bin/app" && echo deps > "$1/lock" && echo log > "$2"`}
	build = append(build, outputs...)

	if err := runCached(ctx, address, "key", nil, outputs, build, io.Discard); err != nil {
		t.Fatal(err)
	}

	for _, output := range outputs {
		if err := os.RemoveAll(output); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := restoreArtifact(ctx, address, "key", nil, []string{outputs[2], outputs[0], outputs[1]}); err != nil {
		t.Fatal(err)
	}

	for file, want := range map[string]string{
		filepath.Join(outputs[0], "bin", "app"): "app\n",
		filepath.Join(outputs[1], "lock"):       "deps\n",
		outputs[2]:                              "log\n",
	} {
		if data, _ := os.ReadFile(file); string(data) != want {
			t.Fatalf("got %s %q, want %q", file, data, want)
		}
	}

	other := filepath.Join(dir, "other")

	for name, asked := range map[string][]string{
		"more outputs":       append([]string{other}, outputs...),
		"fewer outputs":      outputs[:2],
		"a different output": {outputs[0], outputs[1], other},
	} {
		for _, target := range append([]string{other}, outputs...) {
			if err := os.RemoveAll(target); err != nil {
				t.Fatal(err)
			}

			if err := os.WriteFile(target, []byte("kept\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}

		if _, err := restoreArtifact(ctx, address, "key", nil, asked); err == nil {
			t.Fatalf("restored %s than were saved", name)
		}

		for _, target := range append([]string{other}, outputs...) {
			if data, _ := os.ReadFile(target); string(data) != "kept\n" {
				t.Fatalf("got %s %q after restoring %s, want it kept", target, data, name)
			}
		}
	}
}

// TestPackOutputs checks that several outputs are packed into one tar archive, each under its path.
func TestPackOutputs(t *testing.T) {
	dir := t.TempDir()
	outputs := []string{filepath.Join(dir, "first"), filepath.Join(dir, "second")}

	if err := os.MkdirAll(outputs[0], 0o755); err != nil {
		t.Fatal(err)
	}

	for _, file := range []string{filepath.Join(outputs[0], "file"), outputs[1]} {
		if err := os.WriteFile(file, []byte("contents\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	var archive bytes.Buffer
	if err := packOutputs(&archive, outputs); err != nil {
		t.Fatal(err)
	}

	zstdReader, err := zstd.NewReader(&archive)
	if err != nil {
		t.Fatal(err)
	}
	defer zstdReader.Close()

	var names []string

	tarReader := tar.NewReader(zstdReader)
	for {
		header, err := tarReader.Next()
		if errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}

		names = append(names, header.Name)
	}

	want := []string{outputName(outputs[0]) + "/", outputName(outputs[0]) + "/file", outputName(outputs[1])}
	if !slices.Equal(names, want) {
		t.Fatalf("got entries %q, want %q", names, want)
	}
}

// TestRunCachedRejectsNestedOutputs checks that outputs inside one another are rejected before the
// command runs, since restoring one would replace the other.
func TestRunCachedRejectsNestedOutputs(t *testing.T) {
	dir := t.TempDir()
	ran := filepath.Join(dir, "ran")

	for _, outputs := range [][]string{
		{filepath.Join(dir, "workspace"), filepath.Join(dir, "workspace", "sub")},
		{filepath.Join(dir, "workspace", "sub"), filepath.Join(dir, "workspace")},
		{filepath.Join(dir, "workspace"), filepath.Join(dir, "workspace") + "/"},
	} {
		err := runCached(context.Background(), "127.0.0.1:1", "key", nil, outputs, []string{"touch", ran}, io.Discard)
		if err == nil {
			t.Fatalf("ran with outputs %q", outputs)
		}
	}

	if _, err := os.Stat(ran); err == nil {
		t.Fatal("ran the command")
	}

	siblings := []string{filepath.Join(dir, "workspace"), filepath.Join(dir, "workspace-old")}
	if err := checkOutputs(siblings); err != nil {
		t.Fatal(err)
	}
}

// cutStore cuts every body off after its first byte, and counts the entries put in it.
type cutStore struct {
	store.Store
	puts int
}

func (s *cutStore) Put(ctx context.Context, key string, body io.Reader, size int64) error {
	s.puts++
	return s.Store.Put(ctx, key, body, size)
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

// TestRunCachedKeepsOutputItCantDownload checks that a failed download leaves the output saved.
func TestRunCachedKeepsOutputItCantDownload(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	output := filepath.Join(dir, "out")
	build := []string{"sh", "-c", `echo built > "$0"`, output}

	saved := memory.NewStore(memory.Config{})
	server := httptest.NewServer(&httpcache.Cache{Logger: slog.New(slog.DiscardHandler), Store: saved})
	defer server.Close()

	if err := runCached(ctx, strings.TrimPrefix(server.URL, "http://"), "key", nil, []string{output}, build, io.Discard); err != nil {
		t.Fatal(err)
	}

	cutSaved := &cutStore{Store: saved}

	cut := httptest.NewServer(&httpcache.Cache{Logger: slog.New(slog.DiscardHandler), Store: cutSaved})
	defer cut.Close()

	if err := runCached(ctx, strings.TrimPrefix(cut.URL, "http://"), "key", nil, []string{output}, []string{"false"}, io.Discard); err == nil {
		t.Fatal("got no error from a command that fails")
	}

	if _, err := saved.Stat(ctx, "http/artifacts/key"); err != nil {
		t.Fatalf("got %v, want the output kept", err)
	}

	if err := runCached(ctx, strings.TrimPrefix(cut.URL, "http://"), "key", nil, []string{output}, build, io.Discard); err != nil {
		t.Fatal(err)
	}

	if _, err := saved.Stat(ctx, "http/artifacts/key"); err != nil || cutSaved.puts != 0 {
		t.Fatalf("got %v and %d puts, want the output kept", err, cutSaved.puts)
	}
}
