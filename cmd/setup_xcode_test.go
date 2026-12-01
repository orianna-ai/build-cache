package cmd

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSetupXcode checks that the cache's block is added at the end of an xcconfig, that the rest of
// the xcconfig is left alone, and that running it again replaces the block rather than adding
// another.
func TestSetupXcode(t *testing.T) {
	block := `// BEGIN build-cache
COMPILATION_CACHE_ENABLE_CACHING = YES
COMPILATION_CACHE_ENABLE_DETACHED_KEY_QUERIES = YES
COMPILATION_CACHE_ENABLE_INTEGRATED_QUERIES = YES
COMPILATION_CACHE_ENABLE_PLUGIN = YES
COMPILATION_CACHE_REMOTE_SERVICE_PATH = /tmp/llvm.sock
// END build-cache
`

	tests := []struct {
		name     string
		xcconfig *string
		want     string
	}{
		{
			name:     "missing",
			xcconfig: nil,
			want:     block,
		},
		{
			name:     "other settings",
			xcconfig: ptr("ARCHS = arm64\nONLY_ACTIVE_ARCH = YES\n"),
			want:     "ARCHS = arm64\nONLY_ACTIVE_ARCH = YES\n" + block,
		},
		{
			name:     "rerun",
			xcconfig: ptr("ARCHS = arm64\n// BEGIN build-cache\nCOMPILATION_CACHE_REMOTE_SERVICE_PATH = /old.sock\n// END build-cache\nONLY_ACTIVE_ARCH = YES\n"),
			want:     "ARCHS = arm64\nONLY_ACTIVE_ARCH = YES\n" + block,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "xcode", "build.xcconfig")

			if test.xcconfig != nil {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}

				if err := os.WriteFile(path, []byte(*test.xcconfig), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			if err := setupXcode(path, "/tmp/llvm.sock"); err != nil {
				t.Fatal(err)
			}

			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}

			if string(got) != test.want {
				t.Fatalf("got\n%s\nwant\n%s", got, test.want)
			}
		})
	}
}

func ptr(s string) *string {
	return &s
}
