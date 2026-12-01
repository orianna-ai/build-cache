package cmd

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.uber.org/zap"

	httpcache "github.com/orianna-ai/build-cache/cache/http"
	"github.com/orianna-ai/build-cache/store/memory"
)

// TestArtifact saves a directory and a file through an HTTP cache and restores them elsewhere, the
// way a build machine would reuse an app another machine built.
func TestArtifact(t *testing.T) {
	server := httptest.NewServer(&httpcache.Cache{
		Logger: zap.NewNop(),
		Store:  memory.NewStore(memory.Config{}),
	})
	defer server.Close()

	address := strings.TrimPrefix(server.URL, "http://")
	ctx := context.Background()
	dir := t.TempDir()

	app := filepath.Join(dir, "built", "App.app")
	writeTestFile(t, filepath.Join(app, "Info.plist"), "plist", 0o644)
	writeTestFile(t, filepath.Join(app, "Frameworks", "Lib.framework", "Versions", "A", "Lib"), "lib", 0o755)

	if err := os.Symlink("Versions/A/Lib", filepath.Join(app, "Frameworks", "Lib.framework", "Lib")); err != nil {
		t.Fatal(err)
	}

	apk := filepath.Join(dir, "built", "app.apk")
	writeTestFile(t, apk, "apk", 0o644)

	if err := saveArtifact(ctx, address, "ios-abc", app); err != nil {
		t.Fatal(err)
	}

	if err := saveArtifact(ctx, address, "android-abc", apk); err != nil {
		t.Fatal(err)
	}

	restoredApp := filepath.Join(dir, "restored", "App.app")
	writeTestFile(t, filepath.Join(restoredApp, "stale"), "stale", 0o644)

	if err := restoreArtifact(ctx, address, "ios-abc", restoredApp); err != nil {
		t.Fatal(err)
	}

	assertTestFile(t, filepath.Join(restoredApp, "Info.plist"), "plist", 0o644)
	assertTestFile(t, filepath.Join(restoredApp, "Frameworks", "Lib.framework", "Lib"), "lib", 0o755)

	if _, err := os.Stat(filepath.Join(restoredApp, "stale")); !os.IsNotExist(err) {
		t.Fatalf("got %v for the stale file, want it removed", err)
	}

	link, err := os.Readlink(filepath.Join(restoredApp, "Frameworks", "Lib.framework", "Lib"))
	if err != nil || link != "Versions/A/Lib" {
		t.Fatalf("got symlink %q (%v), want Versions/A/Lib", link, err)
	}

	restoredApk := filepath.Join(dir, "restored", "app.apk")

	if err := restoreArtifact(ctx, address, "android-abc", restoredApk); err != nil {
		t.Fatal(err)
	}

	assertTestFile(t, restoredApk, "apk", 0o644)

	missing := filepath.Join(dir, "restored", "Missing.app")

	if err := restoreArtifact(ctx, address, "ios-missing", missing); err == nil {
		t.Fatal("got nil error for a missing key, want one")
	}

	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("got %v for a missing key's path, want nothing there", err)
	}

	entries, err := os.ReadDir(filepath.Join(dir, "restored"))
	if err != nil {
		t.Fatal(err)
	}

	if len(entries) != 2 {
		t.Fatalf("got %d entries next to the restored paths, want 2 with no temporary directories", len(entries))
	}
}

func writeTestFile(t *testing.T, file string, contents string, mode os.FileMode) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(file, []byte(contents), mode); err != nil {
		t.Fatal(err)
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
}
