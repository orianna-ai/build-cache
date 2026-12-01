package cmd

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"

	httpcache "github.com/orianna-ai/build-cache/cache/http"
	"github.com/orianna-ai/build-cache/store"
	"github.com/orianna-ai/build-cache/store/memory"
)

// TestRestoreArtifact restores stored directories and files over what's at the target path, with
// their modes and modification times, and checks that a missing key, a corrupt download or an
// artifact that reaches outside its root leaves the path alone.
func TestRestoreArtifact(t *testing.T) {
	memoryStore := memory.NewStore(memory.Config{})

	server := httptest.NewServer(&httpcache.Cache{
		Logger: zap.NewNop(),
		Store:  memoryStore,
	})
	defer server.Close()

	address := strings.TrimPrefix(server.URL, "http://")
	ctx := context.Background()
	dir := t.TempDir()

	putTestArtifact(t, memoryStore, "ios", []testEntry{
		{name: "./", mode: 0o755, kind: tar.TypeDir},
		{name: "./Frameworks/", mode: 0o755, kind: tar.TypeDir},
		{name: "./Frameworks/Lib", mode: 0o755, kind: tar.TypeReg, contents: "lib"},
		{name: "./Info.plist", mode: 0o644, kind: tar.TypeReg, contents: "plist"},
		{name: "./Lib", kind: tar.TypeSymlink, link: "Frameworks/Lib"},
	})
	android := buildTestArtifact(t, []testEntry{
		{name: ".", mode: 0o644, kind: tar.TypeReg, contents: "apk"},
	})
	putTestBytes(t, memoryStore, "android", android)

	corrupt := bytes.Clone(android)
	corrupt[len(corrupt)-8] ^= 0xff
	putTestBytes(t, memoryStore, "corrupt", corrupt)

	putTestArtifact(t, memoryStore, "escape", []testEntry{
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

	if err := restoreArtifact(ctx, address, "ios", app); err != nil {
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

	if err := restoreArtifact(ctx, address, "android", apk); err != nil {
		t.Fatal(err)
	}

	assertTestFile(t, apk, "apk", 0o644)

	if err := restoreArtifact(ctx, address, "missing", filepath.Join(dir, "restored", "missing")); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("got %v restoring a missing key, want %v", err, store.ErrNotFound)
	}

	for _, key := range []string{"missing", "corrupt", "escape"} {
		target := filepath.Join(dir, "restored", key)

		if err := restoreArtifact(ctx, address, key, target); err == nil {
			t.Fatalf("got nil error restoring %s, want one", key)
		}

		if _, err := os.Lstat(target); !os.IsNotExist(err) {
			t.Fatalf("got %v for %s's path, want nothing there", err, key)
		}
	}

	if _, err := os.Lstat(filepath.Join(dir, "escaped")); !os.IsNotExist(err) {
		t.Fatalf("got %v for a file outside the artifact, want nothing there", err)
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

func buildTestArtifact(t *testing.T, entries []testEntry) []byte {
	t.Helper()

	var buffer bytes.Buffer

	gzipWriter := gzip.NewWriter(&buffer)
	tarWriter := tar.NewWriter(gzipWriter)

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

	if err := gzipWriter.Close(); err != nil {
		t.Fatal(err)
	}

	return buffer.Bytes()
}

func putTestArtifact(t *testing.T, memoryStore *memory.Store, key string, entries []testEntry) {
	t.Helper()

	putTestBytes(t, memoryStore, key, buildTestArtifact(t, entries))
}

func putTestBytes(t *testing.T, memoryStore *memory.Store, key string, artifact []byte) {
	t.Helper()

	err := memoryStore.Put(context.Background(), "http/artifact/"+key, bytes.NewReader(artifact), int64(len(artifact)))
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
