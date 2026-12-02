package cmd

import (
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"go.uber.org/zap"

	httpcache "github.com/orianna-ai/build-cache/cache/http"
	"github.com/orianna-ai/build-cache/store/memory"
)

// TestRunCached checks that a miss runs the command and saves its output, that a hit restores the
// output without running the command, that a failed command saves nothing, and that an unreachable
// cache still runs the command.
func TestRunCached(t *testing.T) {
	server := httptest.NewServer(&httpcache.Cache{
		Logger: zap.NewNop(),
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
		if err := runCached(ctx, address, "key", output, build, io.Discard); err != nil {
			t.Fatal(err)
		}

		if err := os.Remove(output); err != nil {
			t.Fatal(err)
		}
	}

	if err := runCached(ctx, address, "key", output, build, io.Discard); err != nil {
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

	err := runCached(ctx, address, "failed", filepath.Join(dir, "failed"), fail, io.Discard)
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 3 {
		t.Fatalf("got %v, want exit status 3", err)
	}

	if err := restoreArtifact(ctx, address, "failed", filepath.Join(dir, "restored")); err == nil {
		t.Fatal("got the failed command's output saved, want nothing saved")
	}

	unreachable := filepath.Join(dir, "unreachable")
	if err := runCached(ctx, "127.0.0.1:1", "key", unreachable, []string{"touch", unreachable}, io.Discard); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(unreachable); err != nil {
		t.Fatalf("got %v, want the command to run without a cache", err)
	}
}
