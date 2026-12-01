package cmd

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"

	httpcache "github.com/orianna-ai/build-cache/cache/http"
	"github.com/orianna-ai/build-cache/store/memory"
)

// TestSaveArtifact checks that a directory, with a nested executable and a symlink, and a single
// file are stored as tarballs of entries relative to the saved path, with their modes and
// modification times to the nanosecond.
func TestSaveArtifact(t *testing.T) {
	store := memory.NewStore(memory.Config{})

	server := httptest.NewServer(&httpcache.Cache{
		Logger: zap.NewNop(),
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

	if err := saveArtifact(ctx, address, "ios", app); err != nil {
		t.Fatal(err)
	}

	if err := saveArtifact(ctx, address, "android", apk); err != nil {
		t.Fatal(err)
	}

	if err := saveArtifact(ctx, address, "missing", filepath.Join(dir, "missing")); err == nil {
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
			body, _, err := store.Get(ctx, "http/artifact/"+test.key)
			if err != nil {
				t.Fatal(err)
			}
			defer body.Close()

			got := readTestArtifact(t, body, modTime)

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

func readTestArtifact(t *testing.T, reader io.Reader, modTime time.Time) []string {
	t.Helper()

	gzipReader, err := gzip.NewReader(reader)
	if err != nil {
		t.Fatal(err)
	}

	tarReader := tar.NewReader(gzipReader)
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
