package golang

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/orianna-ai/build-cache/store"
	"github.com/orianna-ai/build-cache/store/memory"
)

// TestMain lets the test binary stand in for client go, connecting its stdin and stdout to the
// socket in `GOCACHE_TEST_SOCKET`, so the go command can reach a cache under test.
func TestMain(m *testing.M) {
	if socket := os.Getenv("GOCACHE_TEST_SOCKET"); socket != "" {
		conn, err := net.Dial("unix", socket)
		if err != nil {
			os.Exit(1)
		}

		go func() {
			_, _ = io.Copy(conn, os.Stdin)
			_ = conn.(*net.UnixConn).CloseWrite()
		}()

		if _, err := io.Copy(os.Stdout, conn); err != nil {
			os.Exit(1)
		}

		os.Exit(0)
	}

	os.Exit(m.Run())
}

// serve serves a cache backed by `s`, keeping its outputs in `dir`, on a socket, and returns the
// socket's path.
func serve(t *testing.T, s store.Store, dir string) string {
	t.Helper()

	return serveMetered(t, s, dir, nil)
}

// serveMetered is serve with the cache's metrics recorded by `provider`.
func serveMetered(t *testing.T, s store.Store, dir string, provider metric.MeterProvider) string {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())
	socket := filepath.Join(t.TempDir(), "go.sock")

	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}

	cache := &Cache{Dir: dir, Logger: slog.New(slog.DiscardHandler), MeterProvider: provider, Store: s}

	done := make(chan error)
	go func() {
		done <- cache.Serve(ctx, listener)
	}()

	t.Cleanup(func() {
		cancel()

		if err := <-done; err != nil {
			t.Error(err)
		}
	})

	return socket
}

// client speaks the go command's side of the protocol.
type client struct {
	t       *testing.T
	conn    net.Conn
	decoder *json.Decoder
}

func connect(t *testing.T, socket string) *client {
	t.Helper()

	conn, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { conn.Close() })

	c := &client{t: t, conn: conn, decoder: json.NewDecoder(bufio.NewReader(conn))}

	if hello := c.read(); strings.Join(hello.KnownCommands, ",") != "get,put,close" {
		t.Fatalf("got known commands %v", hello.KnownCommands)
	}

	return c
}

func (c *client) send(values ...any) {
	c.t.Helper()

	for _, value := range values {
		line, err := json.Marshal(value)
		if err != nil {
			c.t.Fatal(err)
		}

		if _, err := c.conn.Write(append(line, '\n')); err != nil {
			c.t.Fatal(err)
		}
	}
}

func (c *client) read() response {
	c.t.Helper()

	var r response
	if err := c.decoder.Decode(&r); err != nil {
		c.t.Fatal(err)
	}

	return r
}

func id(s string) []byte {
	sum := sha256.Sum256([]byte(s))
	return sum[:]
}

// TestProtocol checks each request: a get misses, a put answers with a file holding the output, a
// get then finds it on disk and, from a cache with an empty directory, in the store, an empty
// output needs no body, a body of the wrong size is refused, and close is answered.
func TestProtocol(t *testing.T) {
	s := memory.NewStore(memory.Config{})
	dir := t.TempDir()
	c := connect(t, serve(t, s, dir))

	c.send(request{ID: 1, Command: "get", ActionID: id("a")})
	if r := c.read(); r.ID != 1 || !r.Miss {
		t.Fatalf("got %+v, want a miss", r)
	}

	c.send(request{ID: 2, Command: "put", ActionID: id("a"), OutputID: id("out"), BodySize: 5}, []byte("hello"))
	put := c.read()

	if put.ID != 2 || put.Err != "" {
		t.Fatalf("got %+v", put)
	}

	if contents, err := os.ReadFile(put.DiskPath); err != nil || string(contents) != "hello" {
		t.Fatalf("got %q, %v at %s", contents, err, put.DiskPath)
	}

	c.send(request{ID: 3, Command: "get", ActionID: id("a")})
	if r := c.read(); r.Miss || r.Size != 5 || string(r.OutputID) != string(id("out")) || r.DiskPath != put.DiskPath || r.Time == nil {
		t.Fatalf("got %+v", r)
	}

	c.send(request{ID: 4, Command: "put", ActionID: id("empty"), ObjectID: id("nothing")})
	if r := c.read(); r.Err != "" {
		t.Fatalf("got %+v", r)
	}

	c.send(request{ID: 5, Command: "put", ActionID: id("b"), OutputID: id("b"), BodySize: 9}, []byte("short"))
	if r := c.read(); r.Err == "" {
		t.Fatalf("got %+v, want an error", r)
	}

	c.send(request{ID: 6, Command: "close"})
	if r := c.read(); r.ID != 6 {
		t.Fatalf("got %+v", r)
	}

	// A fresh cache with the same store, once the first has uploaded what it was given.
	for _, key := range []string{"golang/actions/", "golang/outputs/"} {
		waitFor(t, s, key)
	}

	fresh := connect(t, serve(t, s, t.TempDir()))

	fresh.send(request{ID: 1, Command: "get", ActionID: id("a")}, request{ID: 2, Command: "get", ActionID: id("empty")})

	for range 2 {
		r := fresh.read()
		want := map[int64]string{1: "hello", 2: ""}[r.ID]

		if r.Miss {
			t.Fatalf("got a miss for request %d", r.ID)
		}

		if contents, err := os.ReadFile(r.DiskPath); err != nil || string(contents) != want {
			t.Fatalf("got %q, %v for request %d", contents, err, r.ID)
		}
	}
}

// TestMetrics checks that requests are counted by command and result, and uploads by result.
func TestMetrics(t *testing.T) {
	s := memory.NewStore(memory.Config{})
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))

	c := connect(t, serveMetered(t, s, t.TempDir(), provider))

	c.send(request{ID: 1, Command: "get", ActionID: id("a")})
	c.read()

	c.send(request{ID: 2, Command: "put", ActionID: id("a"), OutputID: id("out"), BodySize: 5}, []byte("hello"))
	c.read()

	c.send(request{ID: 3, Command: "get", ActionID: id("a")})
	c.read()

	c.send(request{ID: 4, Command: "put", ActionID: id("b"), OutputID: id("b"), BodySize: 9}, []byte("short"))
	c.read()

	waitFor(t, s, "golang/actions/")

	fresh := connect(t, serveMetered(t, s, t.TempDir(), provider))
	fresh.send(request{ID: 1, Command: "get", ActionID: id("a")})
	fresh.read()

	want := map[string]int64{
		"build_cache.golang.requests command=get result=miss":      1,
		"build_cache.golang.requests command=put result=stored":    1,
		"build_cache.golang.requests command=get result=hit_local": 1,
		"build_cache.golang.requests command=put result=error":     1,
		"build_cache.golang.requests command=get result=hit_store": 1,
		"build_cache.golang.uploads result=uploaded":               1,
	}

	var got map[string]int64

	eventually(t, func() bool {
		got = counts(t, reader)

		return len(got) == len(want)
	})

	for key, count := range want {
		if got[key] != count {
			t.Errorf("got %d %s, want %d", got[key], key, count)
		}
	}
}

// counts reads the counters `reader` has recorded, keyed by name and attributes.
func counts(t *testing.T, reader sdkmetric.Reader) map[string]int64 {
	t.Helper()

	var data metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &data); err != nil {
		t.Fatal(err)
	}

	counts := map[string]int64{}

	for _, scope := range data.ScopeMetrics {
		for _, m := range scope.Metrics {
			sum, ok := m.Data.(metricdata.Sum[int64])
			if !ok {
				continue
			}

			for _, point := range sum.DataPoints {
				key := m.Name

				for _, kv := range point.Attributes.ToSlice() {
					key += " " + string(kv.Key) + "=" + kv.Value.AsString()
				}

				counts[key] += point.Value
			}
		}
	}

	return counts
}

// waitFor waits up to 10 seconds for the store to have an entry under `prefix`.
func waitFor(t *testing.T, s store.Store, prefix string) {
	t.Helper()

	eventually(t, func() bool {
		for _, err := range s.List(context.Background(), prefix) {
			return err == nil
		}

		return false
	})
}

// eventually waits up to 10 seconds for `done` to return true, since uploads finish after the go
// command is answered.
func eventually(t *testing.T, done func() bool) {
	t.Helper()

	for deadline := time.Now().Add(10 * time.Second); !done(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for uploads")
		}
	}
}

// TestGoBuild runs the go command against the cache: a first build compiles, a second build with
// the same directory compiles nothing, and a build with an empty directory compiles nothing
// either, reading everything from the store.
func TestGoBuild(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the standard library")
	}

	goBinary, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go isn't installed")
	}

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	module := t.TempDir()

	for name, contents := range map[string]string{
		"go.mod":  "module example\n\ngo 1.24\n",
		"main.go": "package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println(\"hello\") }\n",
	} {
		if err := os.WriteFile(filepath.Join(module, name), []byte(contents), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	s := memory.NewStore(memory.Config{})
	dir := t.TempDir()

	build := func(socket string) int {
		t.Helper()

		command := exec.Command(goBinary, "build", "-x", "-o", filepath.Join(t.TempDir(), "example"), ".")
		command.Dir = module
		command.Env = append(os.Environ(),
			"GOCACHE="+t.TempDir(),
			"GOCACHEPROG="+self,
			"GOCACHE_TEST_SOCKET="+socket,
			"GOFLAGS=",
			"GOTOOLCHAIN=local",
		)

		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, output)
		}

		return strings.Count(string(output), "/compile ")
	}

	socket := serve(t, s, dir)

	if compiled := build(socket); compiled == 0 {
		t.Fatal("the first build compiled nothing")
	}

	if compiled := build(socket); compiled != 0 {
		t.Fatalf("the second build compiled %d packages", compiled)
	}

	waitUploads(t, s, dir)

	if compiled := build(serve(t, s, t.TempDir())); compiled != 0 {
		t.Fatalf("a build with an empty directory compiled %d packages", compiled)
	}
}

// waitUploads waits for the store to hold every action in `dir`.
func waitUploads(t *testing.T, s store.Store, dir string) {
	t.Helper()

	entries, err := os.ReadDir(filepath.Join(dir, "action"))
	if err != nil {
		t.Fatal(err)
	}

	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".tmp-") {
			continue
		}

		eventually(t, func() bool {
			_, err := s.Stat(context.Background(), "golang/actions/"+entry.Name())
			return err == nil
		})
	}
}
