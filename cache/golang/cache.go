package golang

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/orianna-ai/build-cache/store"
)

// Cache is a Go build cache. The go command speaks JSON lines to the program GOCACHEPROG names,
// such as `build-cache client go`, which relays them to the cache's socket. The go command reads
// each output from a file the cache names, so outputs are kept in `Dir` as well as in the store.
type Cache struct {
	// Logger logs requests that fail for any reason other than a miss.
	Logger *slog.Logger

	// Store is where the cache keeps its actions and outputs, under `golang/actions/` and
	// `golang/outputs/`.
	Store store.Store

	// Dir is where the cache keeps the actions and outputs the go command has read or written. It's
	// created if it doesn't exist.
	Dir string

	// MeterProvider records the cache's metrics. If it's nil, the global one does.
	MeterProvider metric.MeterProvider

	uploads   sync.WaitGroup
	uploading chan struct{}
	requests  metric.Int64Counter
	uploaded  metric.Int64Counter
}

// maxUploads is how many outputs the cache uploads at once. The rest wait their turn on disk.
const maxUploads = 16

// request is a request from the go command. A put's output follows it, as a base64 JSON string.
type request struct {
	ID       int64
	Command  string
	ActionID []byte
	OutputID []byte
	BodySize int64

	// ObjectID is what Go 1.24 called `OutputID`, and still sends.
	ObjectID []byte
}

// response is an answer to the go command. The first, with an ID of 0, lists the commands the
// cache knows.
type response struct {
	ID            int64
	Err           string     `json:",omitempty"`
	KnownCommands []string   `json:",omitempty"`
	Miss          bool       `json:",omitempty"`
	OutputID      []byte     `json:",omitempty"`
	Size          int64      `json:",omitempty"`
	Time          *time.Time `json:",omitempty"`
	DiskPath      string     `json:",omitempty"`
}

// action is what's stored under an action ID: the output it produced, and when.
type action struct {
	OutputID string    `json:"output_id"`
	Size     int64     `json:"size"`
	Time     time.Time `json:"time"`
}

// Serve answers go commands on `listener` until `ctx` is done, then waits up to 10 seconds for
// uploads to finish.
func (c *Cache) Serve(ctx context.Context, listener net.Listener) error {
	for _, dir := range []string{c.actionDir(), c.outputDir()} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}

	c.uploading = make(chan struct{}, maxUploads)

	if err := c.meter(); err != nil {
		return err
	}

	var conns sync.WaitGroup

	go func() {
		<-ctx.Done()
		listener.Close()
	}()

	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() == nil {
				return err
			}

			break
		}

		conns.Add(1)

		go func() {
			defer conns.Done()

			stop := context.AfterFunc(ctx, func() { conn.Close() })
			defer stop()

			c.serveConn(ctx, conn)
		}()
	}

	conns.Wait()

	done := make(chan struct{})
	go func() {
		c.uploads.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		c.Logger.Warn("gave up waiting for go cache uploads")
	}

	return nil
}

// serveConn answers one go command until it sends close or disconnects. Requests are answered
// concurrently, in whatever order they finish, which the protocol allows.
func (c *Cache) serveConn(ctx context.Context, conn net.Conn) {
	defer conn.Close()

	writer := bufio.NewWriter(conn)
	encoder := json.NewEncoder(writer)

	var writing sync.Mutex

	respond := func(r response) {
		writing.Lock()
		defer writing.Unlock()

		if err := encoder.Encode(r); err == nil {
			writer.Flush()
		}
	}

	respond(response{KnownCommands: []string{"get", "put", "close"}})

	decoder := json.NewDecoder(bufio.NewReader(conn))

	var requests sync.WaitGroup
	defer requests.Wait()

	for {
		var r request
		if err := decoder.Decode(&r); err != nil {
			if !errors.Is(err, io.EOF) && ctx.Err() == nil {
				c.Logger.Warn("failed to read go cache request", slog.Any("error", err))
			}

			return
		}

		switch r.Command {
		case "get":
			requests.Go(func() { respond(c.get(ctx, r)) })

		case "put":
			var body []byte
			if r.BodySize > 0 {
				if err := decoder.Decode(&body); err != nil {
					c.Logger.Warn("failed to read go cache output", slog.Any("error", err))
					return
				}
			}

			requests.Go(func() { respond(c.put(r, body)) })

		case "close":
			requests.Wait()
			respond(response{ID: r.ID})

			return

		default:
			respond(response{ID: r.ID, Err: fmt.Sprintf("unknown command %q", r.Command)})
		}
	}
}

// get finds an action's output in `Dir`, or else fetches it from the store into `Dir`. A store
// that fails is answered as a miss, so the go command builds the action itself.
func (c *Cache) get(ctx context.Context, r request) response {
	actionID := hex.EncodeToString(r.ActionID)

	result := "hit_local"

	a, err := c.readLocalAction(actionID)
	if err != nil {
		result = "hit_store"
		a, err = c.fetch(ctx, actionID)
	}

	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			c.Logger.Warn("failed to get go cache action", slog.String("action", actionID), slog.Any("error", err))
		}

		c.record(ctx, "get", "miss")

		return response{ID: r.ID, Miss: true}
	}

	outputID, err := hex.DecodeString(a.OutputID)
	if err != nil {
		c.record(ctx, "get", "miss")

		return response{ID: r.ID, Miss: true}
	}

	c.record(ctx, "get", result)

	return response{
		ID:       r.ID,
		OutputID: outputID,
		Size:     a.Size,
		Time:     &a.Time,
		DiskPath: c.outputPath(a.OutputID),
	}
}

// put writes an action and its output to `Dir` and answers with the output's path, then uploads
// both to the store in the background.
func (c *Cache) put(r request, body []byte) (resp response) {
	defer func() {
		if resp.Err != "" {
			c.record(context.Background(), "put", "error")
		} else {
			c.record(context.Background(), "put", "stored")
		}
	}()

	outputIDBytes := r.OutputID
	if len(outputIDBytes) == 0 {
		outputIDBytes = r.ObjectID
	}

	if len(r.ActionID) == 0 || len(outputIDBytes) == 0 {
		return response{ID: r.ID, Err: "put needs an action ID and an output ID"}
	}

	if int64(len(body)) != r.BodySize {
		return response{ID: r.ID, Err: fmt.Sprintf("got %d bytes of output, want %d", len(body), r.BodySize)}
	}

	actionID := hex.EncodeToString(r.ActionID)
	outputID := hex.EncodeToString(outputIDBytes)
	a := action{OutputID: outputID, Size: r.BodySize, Time: time.Now().UTC()}

	if err := c.writeLocalOutput(outputID, body); err != nil {
		return response{ID: r.ID, Err: err.Error()}
	}

	if err := c.writeLocalAction(actionID, a); err != nil {
		return response{ID: r.ID, Err: err.Error()}
	}

	c.uploads.Go(func() {
		result := "uploaded"

		if err := c.upload(actionID, a); err != nil {
			result = "error"
			c.Logger.Warn("failed to put go cache action", slog.String("action", actionID), slog.Any("error", err))
		}

		c.uploaded.Add(context.Background(), 1, metric.WithAttributes(attribute.String("result", result)))
	})

	return response{ID: r.ID, DiskPath: c.outputPath(outputID)}
}

// meter creates the cache's metrics.
func (c *Cache) meter() error {
	provider := c.MeterProvider
	if provider == nil {
		provider = otel.GetMeterProvider()
	}

	meter := provider.Meter("github.com/orianna-ai/build-cache/cache/golang")

	var err error

	c.requests, err = meter.Int64Counter(
		"build_cache.golang.requests",
		metric.WithDescription("Requests from the go command, by command and result: a get is a hit_local, hit_store or miss, and a put is stored or an error."),
		metric.WithUnit("{request}"),
	)
	if err != nil {
		return err
	}

	c.uploaded, err = meter.Int64Counter(
		"build_cache.golang.uploads",
		metric.WithDescription("Outputs uploaded to the store after a put, by result: uploaded or error."),
		metric.WithUnit("{upload}"),
	)

	return err
}

// record counts a request with `command` and `result`.
func (c *Cache) record(ctx context.Context, command string, result string) {
	c.requests.Add(ctx, 1, metric.WithAttributes(attribute.String("command", command), attribute.String("result", result)))
}

// fetch reads an action and its output from the store into `Dir`.
func (c *Cache) fetch(ctx context.Context, actionID string) (action, error) {
	body, _, err := c.Store.Get(ctx, "golang/actions/"+actionID)
	if err != nil {
		return action{}, err
	}

	var a action
	err = json.NewDecoder(body).Decode(&a)
	body.Close()

	if err != nil {
		return action{}, err
	}

	if _, err := hex.DecodeString(a.OutputID); err != nil || a.OutputID == "" {
		return action{}, fmt.Errorf("bad output ID %q", a.OutputID)
	}

	if !c.hasLocalOutput(a.OutputID, a.Size) {
		if err := c.fetchOutput(ctx, a.OutputID, a.Size); err != nil {
			return action{}, err
		}
	}

	return a, c.writeLocalAction(actionID, a)
}

// fetchOutput reads an output from the store into `Dir`.
func (c *Cache) fetchOutput(ctx context.Context, outputID string, size int64) error {
	if size == 0 {
		return c.writeLocalOutput(outputID, nil)
	}

	body, _, err := c.Store.Get(ctx, "golang/outputs/"+outputID)
	if err != nil {
		return err
	}
	defer body.Close()

	return writeFile(c.outputPath(outputID), func(file *os.File) error {
		n, err := io.Copy(file, body)
		if err == nil && n != size {
			err = fmt.Errorf("got %d bytes of output %s, want %d", n, outputID, size)
		}

		return err
	})
}

// upload writes an output and then the action that names it to the store, so that a stored action
// never names an output the store doesn't have. It reads the output from `Dir`, so outputs waiting
// to be uploaded take no memory, and uploads at most `maxUploads` at once.
func (c *Cache) upload(actionID string, a action) error {
	c.uploading <- struct{}{}
	defer func() { <-c.uploading }()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	if a.Size > 0 {
		file, err := os.Open(c.outputPath(a.OutputID))
		if err != nil {
			return err
		}

		err = c.Store.Put(ctx, "golang/outputs/"+a.OutputID, file, a.Size)
		file.Close()

		if err != nil {
			return err
		}
	}

	value, err := json.Marshal(a)
	if err != nil {
		return err
	}

	return c.Store.Put(ctx, "golang/actions/"+actionID, bytes.NewReader(value), int64(len(value)))
}

// readLocalAction reads an action from `Dir`, if its output is there too.
func (c *Cache) readLocalAction(actionID string) (action, error) {
	contents, err := os.ReadFile(filepath.Join(c.actionDir(), actionID))
	if err != nil {
		return action{}, err
	}

	var a action
	if err := json.Unmarshal(contents, &a); err != nil {
		return action{}, err
	}

	if !c.hasLocalOutput(a.OutputID, a.Size) {
		return action{}, store.ErrNotFound
	}

	return a, nil
}

// writeLocalAction writes an action to `Dir`.
func (c *Cache) writeLocalAction(actionID string, a action) error {
	value, err := json.Marshal(a)
	if err != nil {
		return err
	}

	return writeFile(filepath.Join(c.actionDir(), actionID), func(file *os.File) error {
		_, err := file.Write(value)
		return err
	})
}

// hasLocalOutput reports whether `Dir` has an output of the right size.
func (c *Cache) hasLocalOutput(outputID string, size int64) bool {
	info, err := os.Stat(c.outputPath(outputID))
	return err == nil && info.Size() == size
}

// writeLocalOutput writes an output to `Dir`, unless it's already there, since the go command may
// be reading it.
func (c *Cache) writeLocalOutput(outputID string, body []byte) error {
	if c.hasLocalOutput(outputID, int64(len(body))) {
		return nil
	}

	return writeFile(c.outputPath(outputID), func(file *os.File) error {
		_, err := file.Write(body)
		return err
	})
}

func (c *Cache) actionDir() string { return filepath.Join(c.Dir, "action") }

func (c *Cache) outputDir() string { return filepath.Join(c.Dir, "output") }

func (c *Cache) outputPath(outputID string) string { return filepath.Join(c.outputDir(), outputID) }

// writeFile writes a file with `write` and renames it into place, so it's never seen half written.
func writeFile(path string, write func(*os.File) error) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}

	err = write(file)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}

	if err == nil {
		err = os.Rename(file.Name(), path)
	}

	if err != nil {
		os.Remove(file.Name())
	}

	return err
}
