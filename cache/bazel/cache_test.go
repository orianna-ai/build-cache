package bazel

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/klauspost/compress/zstd"
	"google.golang.org/genproto/googleapis/bytestream"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	assetv1 "github.com/bazelbuild/remote-apis/build/bazel/remote/asset/v1"
	executionv2 "github.com/bazelbuild/remote-apis/build/bazel/remote/execution/v2"

	"github.com/orianna-ai/build-cache/store"
	"github.com/orianna-ai/build-cache/store/memory"
)

// serve serves a cache backed by `s` on a local port, the way Bazel reaches it, and connects to it.
func serve(t *testing.T, s store.Store) *grpc.ClientConn {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	cache := &Cache{Logger: slog.New(slog.DiscardHandler), Store: s}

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

	conn, err := grpc.NewClient(listener.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { conn.Close() })

	return conn
}

func hashOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// write sends `data` as the blob `name` refers to, in two chunks, and returns the committed size.
func write(t *testing.T, conn *grpc.ClientConn, name string, data []byte) (int64, error) {
	t.Helper()

	stream, err := bytestream.NewByteStreamClient(conn).Write(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	half := len(data) / 2

	// A send fails once the server has answered, which it does early for a blob it has, so the
	// answer is what's checked.
	_ = stream.Send(&bytestream.WriteRequest{ResourceName: name, Data: data[:half]})
	_ = stream.Send(&bytestream.WriteRequest{WriteOffset: int64(half), Data: data[half:], FinishWrite: true})

	response, err := stream.CloseAndRecv()

	return response.GetCommittedSize(), err
}

// read reads the blob `request` names, joining its chunks.
func read(t *testing.T, conn *grpc.ClientConn, request *bytestream.ReadRequest) ([]byte, error) {
	t.Helper()

	stream, err := bytestream.NewByteStreamClient(conn).Read(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}

	var data []byte

	for {
		response, err := stream.Recv()
		if err == io.EOF {
			return data, nil
		} else if err != nil {
			return nil, err
		}

		if len(response.GetData()) > chunkSize {
			t.Fatalf("got a chunk of %d bytes, want at most %d", len(response.GetData()), chunkSize)
		}

		data = append(data, response.GetData()...)
	}
}

// TestCapabilities checks that the cache offers what Bazel requires of one: SHA-256 digests,
// action results it can update, and zstd, which Bazel fails a build for asking of a cache without
// it.
func TestCapabilities(t *testing.T) {
	conn := serve(t, memory.NewStore(memory.Config{}))

	capabilities, err := executionv2.NewCapabilitiesClient(conn).GetCapabilities(context.Background(), &executionv2.GetCapabilitiesRequest{})
	if err != nil {
		t.Fatal(err)
	}

	cache := capabilities.GetCacheCapabilities()

	if got := cache.GetDigestFunctions(); len(got) != 1 || got[0] != executionv2.DigestFunction_SHA256 {
		t.Fatalf("got digest functions %v, want SHA256", got)
	}

	if !cache.GetActionCacheUpdateCapabilities().GetUpdateEnabled() {
		t.Fatal("got an action cache that can't be updated")
	}

	if got := cache.GetSupportedCompressors(); len(got) != 1 || got[0] != executionv2.Compressor_ZSTD {
		t.Fatalf("got compressors %v, want ZSTD", got)
	}
}

// TestActionCache checks that an action without a result is `NotFound`, that a result is read back
// once it's stored, and that it's stored where the HTTP cache keeps what Bazel sends it.
func TestActionCache(t *testing.T) {
	ctx := context.Background()
	s := memory.NewStore(memory.Config{})
	client := executionv2.NewActionCacheClient(serve(t, s))

	digest := &executionv2.Digest{Hash: hashOf([]byte("action")), SizeBytes: 6}
	result := &executionv2.ActionResult{ExitCode: 7, StdoutRaw: []byte("hello")}

	if _, err := client.GetActionResult(ctx, &executionv2.GetActionResultRequest{ActionDigest: digest}); status.Code(err) != codes.NotFound {
		t.Fatalf("got %v, want NotFound", err)
	}

	if _, err := client.UpdateActionResult(ctx, &executionv2.UpdateActionResultRequest{ActionDigest: digest, ActionResult: result}); err != nil {
		t.Fatal(err)
	}

	got, err := client.GetActionResult(ctx, &executionv2.GetActionResultRequest{ActionDigest: digest})
	if err != nil {
		t.Fatal(err)
	}

	if !proto.Equal(got, result) {
		t.Fatalf("got %v, want %v", got, result)
	}

	if _, err := s.Stat(ctx, "http/bazel/ac/"+digest.GetHash()); err != nil {
		t.Fatal(err)
	}

	if _, err := client.GetActionResult(ctx, &executionv2.GetActionResultRequest{ActionDigest: &executionv2.Digest{Hash: "../cas/x"}}); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("got %v, want InvalidArgument", err)
	}
}

// TestFindMissingBlobs checks that only the blobs that aren't stored are missing, and that the
// empty blob never is.
func TestFindMissingBlobs(t *testing.T) {
	stored, missing := []byte("stored"), []byte("missing")

	s := memory.NewStore(memory.Config{
		Entries: map[string][]byte{"http/bazel/cas/" + hashOf(stored): stored},
	})

	response, err := executionv2.NewContentAddressableStorageClient(serve(t, s)).FindMissingBlobs(
		context.Background(),
		&executionv2.FindMissingBlobsRequest{
			BlobDigests: []*executionv2.Digest{
				{Hash: hashOf(stored), SizeBytes: int64(len(stored))},
				{Hash: hashOf(missing), SizeBytes: int64(len(missing))},
				{Hash: emptyHash},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	if got := response.GetMissingBlobDigests(); len(got) != 1 || got[0].GetHash() != hashOf(missing) {
		t.Fatalf("got %v missing, want only %s", got, hashOf(missing))
	}
}

// TestByteStream checks that a blob is read back as it was written, whole, in part, and in chunks
// no larger than `chunkSize`, whether it's sent as it is or compressed, and that it's stored as it
// is either way.
func TestByteStream(t *testing.T) {
	ctx := context.Background()
	data := bytes.Repeat([]byte("0123456789abcdef"), chunkSize/8+1)

	var compressed bytes.Buffer

	encoder, err := zstd.NewWriter(&compressed)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := encoder.Write(data); err != nil {
		t.Fatal(err)
	}

	if err := encoder.Close(); err != nil {
		t.Fatal(err)
	}

	blob := fmt.Sprintf("blobs/%s/%d", hashOf(data), len(data))
	compressedBlob := fmt.Sprintf("compressed-blobs/zstd/%s/%d", hashOf(data), len(data))

	for _, test := range []struct {
		name      string
		upload    string
		sent      []byte
		committed int64
	}{
		{name: "as it is", upload: "instance/uploads/1/" + blob, sent: data, committed: int64(len(data))},
		{name: "compressed", upload: "uploads/1/" + compressedBlob, sent: compressed.Bytes(), committed: int64(compressed.Len())},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := memory.NewStore(memory.Config{})
			conn := serve(t, s)

			if _, err := read(t, conn, &bytestream.ReadRequest{ResourceName: blob}); status.Code(err) != codes.NotFound {
				t.Fatalf("got %v, want NotFound", err)
			}

			committed, err := write(t, conn, test.upload, test.sent)
			if err != nil {
				t.Fatal(err)
			}

			if committed != test.committed {
				t.Fatalf("got committed size %d, want %d", committed, test.committed)
			}

			entry, _, err := s.Get(ctx, "http/bazel/cas/"+hashOf(data))
			if err != nil {
				t.Fatal(err)
			}

			if stored, _ := io.ReadAll(entry); !bytes.Equal(stored, data) {
				t.Fatal("got a stored blob that isn't what was written")
			}

			got, err := read(t, conn, &bytestream.ReadRequest{ResourceName: "instance/" + blob})
			if err != nil {
				t.Fatal(err)
			}

			if !bytes.Equal(got, data) {
				t.Fatal("got a blob that isn't what was written")
			}

			got, err = read(t, conn, &bytestream.ReadRequest{ResourceName: blob, ReadOffset: 5, ReadLimit: 11})
			if err != nil {
				t.Fatal(err)
			}

			if !bytes.Equal(got, data[5:16]) {
				t.Fatalf("got %q, want %q", got, data[5:16])
			}

			got, err = read(t, conn, &bytestream.ReadRequest{ResourceName: compressedBlob, ReadOffset: 5})
			if err != nil {
				t.Fatal(err)
			}

			decoder, err := zstd.NewReader(bytes.NewReader(got))
			if err != nil {
				t.Fatal(err)
			}
			defer decoder.Close()

			if decompressed, err := io.ReadAll(decoder); err != nil || !bytes.Equal(decompressed, data[5:]) {
				t.Fatalf("got a compressed blob that isn't what was written: %v", err)
			}

			if _, err := read(t, conn, &bytestream.ReadRequest{ResourceName: blob, ReadOffset: int64(len(data)) + 1}); status.Code(err) != codes.OutOfRange {
				t.Fatalf("got %v, want OutOfRange", err)
			}
		})
	}
}

// TestByteStreamWriteStored checks that a write of a blob that's already stored is answered
// without the blob, with the size Bazel expects: the blob's own, or -1 for one sent compressed.
func TestByteStreamWriteStored(t *testing.T) {
	data := []byte("hello")

	s := memory.NewStore(memory.Config{
		Entries: map[string][]byte{"http/bazel/cas/" + hashOf(data): data},
	})
	conn := serve(t, s)

	committed, err := write(t, conn, fmt.Sprintf("uploads/1/blobs/%s/%d", hashOf(data), len(data)), []byte("other"))
	if err != nil || committed != int64(len(data)) {
		t.Fatalf("got %d, %v, want %d", committed, err, len(data))
	}

	committed, err = write(t, conn, fmt.Sprintf("uploads/1/compressed-blobs/zstd/%s/%d", hashOf(data), len(data)), []byte("other"))
	if err != nil || committed != -1 {
		t.Fatalf("got %d, %v, want -1", committed, err)
	}

	committed, err = write(t, conn, "uploads/1/blobs/"+emptyHash+"/0", nil)
	if err != nil || committed != 0 {
		t.Fatalf("got %d, %v, want 0", committed, err)
	}
}

// TestByteStreamWriteCorrupt checks that a blob that isn't what its name says is refused and isn't
// left in the store, where every build would read it by that name.
func TestByteStreamWriteCorrupt(t *testing.T) {
	data := []byte("hello")
	s := memory.NewStore(memory.Config{})
	conn := serve(t, s)

	if _, err := write(t, conn, fmt.Sprintf("uploads/1/blobs/%s/%d", hashOf(data), len(data)), []byte("other")); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("got %v, want InvalidArgument", err)
	}

	if _, err := s.Stat(context.Background(), "http/bazel/cas/"+hashOf(data)); err != store.ErrNotFound {
		t.Fatalf("got %v, want the blob not to be stored", err)
	}

	if _, err := write(t, conn, "uploads/1/blobs/nothash/5", data); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("got %v, want InvalidArgument", err)
	}
}

// TestFetchBlob checks that a file with a checksum is downloaded once and then answered from the
// store, whichever kind of checksum it is, that a file without one is downloaded every time, and
// that the headers Bazel asks for are sent.
func TestFetchBlob(t *testing.T) {
	ctx := context.Background()
	data := []byte("an archive")

	var downloads atomic.Int64

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		downloads.Add(1)

		if request.URL.Path != "/archive" || request.Header.Get("X-All") != "all" || request.Header.Get("X-One") != "one" {
			http.NotFound(writer, request)
			return
		}

		_, _ = writer.Write(data)
	}))
	defer server.Close()

	sha256Sum := sha256.Sum256(data)
	sha512Sum := sha512.Sum512(data)

	for _, test := range []struct {
		name     string
		checksum string
		want     int64
	}{
		{name: "sha256", checksum: "sha256-" + base64.StdEncoding.EncodeToString(sha256Sum[:]), want: 2},
		{name: "sha512", checksum: "sha512-" + base64.StdEncoding.EncodeToString(sha512Sum[:]), want: 2},
		{name: "no checksum", want: 4},
	} {
		t.Run(test.name, func(t *testing.T) {
			conn := serve(t, memory.NewStore(memory.Config{}))
			downloads.Store(0)

			// The first URL fails, so each download is a request to it and one to the second.
			request := &assetv1.FetchBlobRequest{
				Uris: []string{server.URL + "/missing", server.URL + "/archive"},
				Qualifiers: []*assetv1.Qualifier{
					{Name: "http_header:X-All", Value: "all"},
					{Name: "http_header_url:1:X-One", Value: "one"},
					{Name: "bazel.canonical_id", Value: "id"},
				},
			}

			if test.checksum != "" {
				request.Qualifiers = append(request.Qualifiers, &assetv1.Qualifier{Name: "checksum.sri", Value: test.checksum})
			}

			for range 2 {
				response, err := assetv1.NewFetchClient(conn).FetchBlob(ctx, request)
				if err != nil {
					t.Fatal(err)
				}

				if got := response.GetBlobDigest(); got.GetHash() != hashOf(data) || got.GetSizeBytes() != int64(len(data)) {
					t.Fatalf("got digest %v, want %s/%d", got, hashOf(data), len(data))
				}

				blob, err := read(t, conn, &bytestream.ReadRequest{ResourceName: fmt.Sprintf("blobs/%s/%d", hashOf(data), len(data))})
				if err != nil || !bytes.Equal(blob, data) {
					t.Fatalf("got %q, %v, want %q", blob, err, data)
				}
			}

			if got := downloads.Load(); got != test.want {
				t.Fatalf("got %d requests, want %d", got, test.want)
			}
		})
	}
}

// TestFetchBlobFails checks that a file that isn't what its checksum says, or that can't be
// downloaded, fails the request, which is when Bazel downloads it itself, and isn't stored.
func TestFetchBlobFails(t *testing.T) {
	ctx := context.Background()
	data := []byte("an archive")

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, _ = writer.Write(data)
	}))
	defer server.Close()

	s := memory.NewStore(memory.Config{})
	client := assetv1.NewFetchClient(serve(t, s))

	other := sha256.Sum256([]byte("another archive"))

	for _, request := range []*assetv1.FetchBlobRequest{
		{
			Uris:       []string{server.URL},
			Qualifiers: []*assetv1.Qualifier{{Name: "checksum.sri", Value: "sha256-" + base64.StdEncoding.EncodeToString(other[:])}},
		},
		{Uris: []string{"http://127.0.0.1:1/archive"}},
		{Uris: []string{"file:///etc/hosts"}},
	} {
		if _, err := client.FetchBlob(ctx, request); status.Code(err) != codes.NotFound {
			t.Fatalf("got %v, want NotFound", err)
		}
	}

	if _, err := client.FetchBlob(ctx, &assetv1.FetchBlobRequest{
		Uris:       []string{server.URL},
		Qualifiers: []*assetv1.Qualifier{{Name: "checksum.sri", Value: "md5-AAAA"}},
	}); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("got %v, want InvalidArgument", err)
	}

	if _, err := s.Stat(ctx, "http/bazel/cas/"+hashOf(data)); err != store.ErrNotFound {
		t.Fatalf("got %v, want the file not to be stored", err)
	}
}
