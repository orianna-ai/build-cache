package bazel

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"github.com/klauspost/compress/zstd"
	"google.golang.org/genproto/googleapis/bytestream"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/orianna-ai/build-cache/store"
)

// chunkSize is how much of a blob is sent in one message, well under gRPC's 4 MiB limit.
const chunkSize = 256 * 1024

// resource is the blob a `ByteStream` resource name refers to.
type resource struct {
	// compressed is whether the blob is sent compressed with zstd, which Bazel does with
	// `--remote_cache_compression`. The store always keeps it as it is.
	compressed bool

	hash string

	// size is the size in bytes of the blob as it is, not compressed.
	size int64
}

// parseResource reads the name of a blob to read, `{instance}/blobs/{hash}/{size}`, or to write,
// `{instance}/uploads/{uuid}/blobs/{hash}/{size}`, either with `compressed-blobs/zstd` in place of
// `blobs`. The instance name can be empty or have slashes of its own, and is ignored.
func parseResource(name string) (resource, error) {
	parts := strings.Split(name, "/")

	if index := slices.Index(parts, "compressed-blobs"); index >= 0 && len(parts) > index+3 && parts[index+1] == "zstd" {
		parts = parts[index+2:]

		return newResource(name, parts[0], parts[1], true)
	}

	if index := slices.Index(parts, "blobs"); index >= 0 && len(parts) > index+2 {
		parts = parts[index+1:]

		return newResource(name, parts[0], parts[1], false)
	}

	return resource{}, status.Errorf(codes.InvalidArgument, "%q is not the name of a blob", name)
}

func newResource(name string, hash string, size string, compressed bool) (resource, error) {
	bytes, err := strconv.ParseInt(size, 10, 64)
	if err != nil || bytes < 0 || !validHash(hash) {
		return resource{}, status.Errorf(codes.InvalidArgument, "%q is not the name of a blob", name)
	}

	return resource{compressed: compressed, hash: hash, size: bytes}, nil
}

// byteStreamService serves `ByteStream`, which Bazel sends and reads blobs over, a chunk at a time,
// so a blob of any size is streamed to and from the store rather than held in memory.
type byteStreamService struct {
	bytestream.UnimplementedByteStreamServer
	*Cache
}

// Read sends the blob a resource name refers to, from `read_offset` and at most `read_limit` bytes
// of it, both of which count bytes of the blob as it is even when it's sent compressed. A blob the
// store fails to read is answered as `NotFound`, which Bazel treats as a miss.
func (b *byteStreamService) Read(request *bytestream.ReadRequest, stream bytestream.ByteStream_ReadServer) error {
	blob, err := parseResource(request.GetResourceName())
	if err != nil {
		return err
	}

	offset, limit := request.GetReadOffset(), request.GetReadLimit()
	if offset < 0 || limit < 0 {
		return status.Error(codes.OutOfRange, "read_offset and read_limit can't be negative")
	}

	var body io.Reader = strings.NewReader("")

	if blob.hash != emptyHash {
		entry, _, err := b.Store.Get(stream.Context(), blobKey(blob.hash))
		if err != nil {
			if !errors.Is(err, store.ErrNotFound) {
				b.Logger.Warn("failed to get blob", slog.String("hash", blob.hash), slog.Any("error", err))
			}

			return status.Error(codes.NotFound, "blob not found")
		}
		defer entry.Close()

		body = entry
	}

	if skipped, err := io.CopyN(io.Discard, body, offset); err == io.EOF && skipped < offset {
		return status.Error(codes.OutOfRange, "read_offset is past the end of the blob")
	} else if err != nil && err != io.EOF {
		return status.Error(codes.Unavailable, err.Error())
	}

	if limit > 0 {
		body = io.LimitReader(body, limit)
	}

	chunks := bufio.NewWriterSize(&chunkWriter{stream: stream}, chunkSize)

	if blob.compressed {
		encoder, err := zstd.NewWriter(chunks)
		if err != nil {
			return status.Error(codes.Internal, err.Error())
		}

		if _, err := io.Copy(encoder, body); err != nil {
			encoder.Close()
			return status.Error(codes.Unavailable, err.Error())
		}

		if err := encoder.Close(); err != nil {
			return status.Error(codes.Unavailable, err.Error())
		}
	} else if _, err := io.Copy(chunks, body); err != nil {
		return status.Error(codes.Unavailable, err.Error())
	}

	if err := chunks.Flush(); err != nil {
		return status.Error(codes.Unavailable, err.Error())
	}

	return nil
}

// Write stores the blob a resource name refers to, unless it's already stored, in which case it
// answers before the blob has been sent. The blob is hashed as it's stored, and one that isn't what
// its name says is deleted and refused, since every build would read it by that name.
func (b *byteStreamService) Write(stream bytestream.ByteStream_WriteServer) error {
	first, err := stream.Recv()
	if err != nil {
		return err
	}

	blob, err := parseResource(first.GetResourceName())
	if err != nil {
		return err
	}

	if first.GetWriteOffset() != 0 {
		return status.Error(codes.InvalidArgument, "a write can't be resumed, only started again")
	}

	if b.has(stream.Context(), blob.hash) {
		committed := blob.size
		if blob.compressed {
			committed = -1
		}

		return stream.SendAndClose(&bytestream.WriteResponse{CommittedSize: committed})
	}

	requests := &requestReader{
		stream:   stream,
		data:     first.GetData(),
		finished: first.GetFinishWrite(),
		received: int64(len(first.GetData())),
	}

	var body io.Reader = requests

	if blob.compressed {
		decoder, err := zstd.NewReader(requests)
		if err != nil {
			return status.Error(codes.Internal, err.Error())
		}
		defer decoder.Close()

		body = decoder
	}

	hash := sha256.New()

	if err := b.Store.Put(stream.Context(), blobKey(blob.hash), io.TeeReader(body, hash), blob.size); err != nil {
		return status.Error(codes.Unavailable, err.Error())
	}

	// Whatever the store didn't read is hashed too, so a blob that's longer than its name says is
	// refused like any other that doesn't match.
	if _, err := io.Copy(hash, body); err != nil {
		return status.Error(codes.Unavailable, err.Error())
	}

	if got := hex.EncodeToString(hash.Sum(nil)); got != blob.hash {
		if err := b.Store.Delete(stream.Context(), blobKey(blob.hash)); err != nil {
			b.Logger.Warn("failed to delete blob", slog.String("hash", blob.hash), slog.Any("error", err))
		}

		return status.Error(codes.InvalidArgument, fmt.Sprintf("blob hashes to %s, not %s", got, blob.hash))
	}

	committed := blob.size
	if blob.compressed {
		committed = requests.received
	}

	return stream.SendAndClose(&bytestream.WriteResponse{CommittedSize: committed})
}

// chunkWriter sends what's written to it as the chunks of a read, none of them larger than
// `chunkSize`, however much is written at once.
type chunkWriter struct {
	stream bytestream.ByteStream_ReadServer
}

func (c *chunkWriter) Write(data []byte) (int, error) {
	written := 0

	for chunk := range slices.Chunk(data, chunkSize) {
		if err := c.stream.Send(&bytestream.ReadResponse{Data: chunk}); err != nil {
			return written, err
		}

		written += len(chunk)
	}

	return written, nil
}

// requestReader reads the chunks of a write as one stream, which ends when the client says the
// write is finished. A client that stops sending before then fails the read.
type requestReader struct {
	stream bytestream.ByteStream_WriteServer

	// data is what's left to read of the last chunk received.
	data []byte

	finished bool

	// received is how many bytes have been received, as they were sent.
	received int64
}

func (r *requestReader) Read(buffer []byte) (int, error) {
	for len(r.data) == 0 {
		if r.finished {
			return 0, io.EOF
		}

		request, err := r.stream.Recv()
		if err == io.EOF {
			return 0, io.ErrUnexpectedEOF
		} else if err != nil {
			return 0, err
		}

		r.data = request.GetData()
		r.finished = request.GetFinishWrite()
		r.received += int64(len(r.data))
	}

	read := copy(buffer, r.data)
	r.data = r.data[read:]

	return read, nil
}
