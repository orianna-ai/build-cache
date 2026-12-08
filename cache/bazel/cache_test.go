package bazel

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
	"google.golang.org/genproto/googleapis/bytestream"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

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

// write sends `data` as the blob `name` refers to, in two messages, and returns the committed size.
func write(t *testing.T, conn *grpc.ClientConn, name string, data []byte) (int64, error) {
	t.Helper()

	stream, err := bytestream.NewByteStreamClient(conn).Write(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	half := len(data) / 2

	// A send fails once the server has answered, so the answer is what's checked.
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

// TestActionCache checks that an action without a result is `NotFound`, and that a result is read
// back once it's stored.
func TestActionCache(t *testing.T) {
	ctx := context.Background()
	client := executionv2.NewActionCacheClient(serve(t, memory.NewStore(memory.Config{})))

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

	if _, err := client.GetActionResult(ctx, &executionv2.GetActionResultRequest{ActionDigest: &executionv2.Digest{Hash: "../chunks/x"}}); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("got %v, want InvalidArgument", err)
	}
}

// TestBlobs checks that a blob is read back as it was written, whole and from an offset, whether
// it's sent as it is or compressed, that it's then not missing while another blob is and the empty
// blob never is, and that all of this holds for a blob small enough to store as one entry and for
// one large enough to be split into chunks.
func TestBlobs(t *testing.T) {
	ctx := context.Background()

	for _, test := range []struct {
		name string
		data []byte
	}{
		{name: "one entry", data: []byte(strings.Repeat("0123456789abcdef", 1000))},
		{name: "chunks", data: bytes.Repeat([]byte("0123456789abcdef"), 5*minimumChunkSize/16)},
	} {
		for _, compressed := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/compressed=%t", test.name, compressed), func(t *testing.T) {
				s := memory.NewStore(memory.Config{})
				conn := serve(t, s)
				data := test.data

				blob := fmt.Sprintf("blobs/%s/%d", hashOf(data), len(data))
				compressedBlob := fmt.Sprintf("compressed-blobs/zstd/%s/%d", hashOf(data), len(data))

				name, sent := "uploads/1/"+blob, data
				if compressed {
					name, sent = "uploads/1/"+compressedBlob, compress(t, data)
				}

				if _, err := write(t, conn, name, sent); err != nil {
					t.Fatal(err)
				}

				if got, err := read(t, conn, &bytestream.ReadRequest{ResourceName: blob}); err != nil || !bytes.Equal(got, data) {
					t.Fatalf("got a blob that isn't what was written: %v", err)
				}

				if got, err := read(t, conn, &bytestream.ReadRequest{ResourceName: blob, ReadOffset: 5}); err != nil || !bytes.Equal(got, data[5:]) {
					t.Fatalf("got a blob from an offset that isn't what was written: %v", err)
				}

				got, err := read(t, conn, &bytestream.ReadRequest{ResourceName: compressedBlob})
				if err != nil {
					t.Fatal(err)
				}

				decoder, err := zstd.NewReader(bytes.NewReader(got))
				if err != nil {
					t.Fatal(err)
				}
				defer decoder.Close()

				if decompressed, err := io.ReadAll(decoder); err != nil || !bytes.Equal(decompressed, data) {
					t.Fatalf("got a compressed blob that isn't what was written: %v", err)
				}

				other := []byte("another blob")

				response, err := executionv2.NewContentAddressableStorageClient(conn).FindMissingBlobs(ctx, &executionv2.FindMissingBlobsRequest{
					BlobDigests: []*executionv2.Digest{
						{Hash: hashOf(data), SizeBytes: int64(len(data))},
						{Hash: hashOf(other), SizeBytes: int64(len(other))},
						{Hash: hashOf(nil)},
					},
				})
				if err != nil {
					t.Fatal(err)
				}

				if got := response.GetMissingBlobDigests(); len(got) != 1 || got[0].GetHash() != hashOf(other) {
					t.Fatalf("got %v missing, want only %s", got, hashOf(other))
				}
			})
		}
	}
}

// compress compresses `data` with zstd, the way Bazel does before it sends a blob.
func compress(t *testing.T, data []byte) []byte {
	t.Helper()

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

	return compressed.Bytes()
}

// TestWriteCorrupt checks that a blob that isn't what its name says is refused and can't be read
// back, since every build would read it by that name.
func TestWriteCorrupt(t *testing.T) {
	data := []byte("hello")
	conn := serve(t, memory.NewStore(memory.Config{}))
	blob := fmt.Sprintf("blobs/%s/%d", hashOf(data), len(data))

	if _, err := write(t, conn, "uploads/1/"+blob, []byte("other")); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("got %v, want InvalidArgument", err)
	}

	if _, err := read(t, conn, &bytestream.ReadRequest{ResourceName: blob}); status.Code(err) != codes.NotFound {
		t.Fatalf("got %v, want NotFound", err)
	}

	if _, err := write(t, conn, "uploads/1/blobs/nothash/5", data); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("got %v, want InvalidArgument", err)
	}
}

// TestCorruptEntry checks that an entry the store returns that isn't what its name says is a miss,
// and is deleted so that it's stored again.
func TestCorruptEntry(t *testing.T) {
	ctx := context.Background()
	data := []byte("hello")

	s := memory.NewStore(memory.Config{
		Entries: map[string][]byte{"bazel/chunks/" + hashOf(data): []byte("not the chunk")},
	})
	conn := serve(t, s)

	if _, err := read(t, conn, &bytestream.ReadRequest{ResourceName: fmt.Sprintf("blobs/%s/%d", hashOf(data), len(data))}); status.Code(err) != codes.NotFound {
		t.Fatalf("got %v, want NotFound", err)
	}

	if _, err := s.Stat(ctx, "bazel/chunks/"+hashOf(data)); err != store.ErrNotFound {
		t.Fatalf("got %v, want the entry to be deleted", err)
	}
}

// TestFetchBlob checks that a file with a checksum is downloaded once and then answered from the
// store, that a file without one, which Bazel asks not to be answered from a cache, is downloaded
// every time, and that the headers Bazel asks for are sent.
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

	sum := sha256.Sum256(data)

	for _, test := range []struct {
		name     string
		checksum string
		want     int64
	}{
		{name: "checksum", checksum: "sha256-" + base64.StdEncoding.EncodeToString(sum[:]), want: 2},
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
			} else {
				request.OldestContentAccepted = timestamppb.New(time.Now().Add(time.Hour))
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
// downloaded, fails the request, which is when Bazel downloads it itself.
func TestFetchBlobFails(t *testing.T) {
	ctx := context.Background()
	data := []byte("an archive")

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, _ = writer.Write(data)
	}))
	defer server.Close()

	conn := serve(t, memory.NewStore(memory.Config{}))
	other := sha256.Sum256([]byte("another archive"))

	for _, request := range []*assetv1.FetchBlobRequest{
		{
			Uris:       []string{server.URL},
			Qualifiers: []*assetv1.Qualifier{{Name: "checksum.sri", Value: "sha256-" + base64.StdEncoding.EncodeToString(other[:])}},
		},
		{Uris: []string{"http://127.0.0.1:1/archive"}},
		{Uris: []string{"file:///etc/hosts"}},
	} {
		if _, err := assetv1.NewFetchClient(conn).FetchBlob(ctx, request); err == nil {
			t.Fatalf("got no error for %v", request.GetUris())
		}
	}

	// The download is stored under what it hashes to, which is harmless. It's what the checksum names
	// that must not be answered.
	if _, err := read(t, conn, &bytestream.ReadRequest{ResourceName: fmt.Sprintf("blobs/%s/%d", hex.EncodeToString(other[:]), len(data))}); status.Code(err) != codes.NotFound {
		t.Fatalf("got %v, want NotFound", err)
	}
}

// countingStore counts the entries looked up in the store it wraps.
type countingStore struct {
	store.Store
	stats atomic.Int64
}

func (s *countingStore) Stat(ctx context.Context, key string) (int64, error) {
	s.stats.Add(1)

	return s.Store.Stat(ctx, key)
}

// TestFindMissingBlobsRemembersStored checks that a blob the store has is looked up once however
// often Bazel asks about it, and that one it doesn't have is looked up every time, since it may be
// stored by then.
func TestFindMissingBlobsRemembersStored(t *testing.T) {
	ctx := context.Background()
	stored, missing := []byte("a stored blob"), []byte("a missing blob")

	s := &countingStore{Store: memory.NewStore(memory.Config{})}
	conn := serve(t, s)

	if _, err := write(t, conn, fmt.Sprintf("uploads/1/blobs/%s/%d", hashOf(stored), len(stored)), stored); err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		data      []byte
		wantStats int64
	}{
		{data: stored, wantStats: 1},
		{data: missing, wantStats: 3},
	} {
		s.stats.Store(0)

		for range 3 {
			response, err := executionv2.NewContentAddressableStorageClient(conn).FindMissingBlobs(ctx, &executionv2.FindMissingBlobsRequest{
				BlobDigests: []*executionv2.Digest{{Hash: hashOf(test.data), SizeBytes: int64(len(test.data))}},
			})
			if err != nil {
				t.Fatal(err)
			}

			if got, want := len(response.GetMissingBlobDigests()) == 1, bytes.Equal(test.data, missing); got != want {
				t.Fatalf("got missing %t for %q, want %t", got, test.data, want)
			}
		}

		if got := s.stats.Load(); got != test.wantStats {
			t.Fatalf("got %d lookups of %q, want %d", got, test.data, test.wantStats)
		}
	}
}
