package cmd

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.uber.org/zap"

	httpcache "github.com/orianna-ai/build-cache/cache/http"
	"github.com/orianna-ai/build-cache/store/memory"
)

func newTestCache(t *testing.T) (string, *memory.Store) {
	t.Helper()

	store := memory.NewStore(memory.Config{})

	server := httptest.NewServer(&httpcache.Cache{
		Logger: zap.NewNop(),
		Store:  store,
	})
	t.Cleanup(server.Close)

	return strings.TrimPrefix(server.URL, "http://"), store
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
