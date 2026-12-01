# build-cache

A remote build cache. It runs next to a build and serves a store, such as an S3 or Cloudflare R2
bucket, to each build tool in the protocol that tool speaks:

- **Xcode**: LLVM's compilation cache, over gRPC on a Unix socket.
- **ccache, Gradle and Bazel**: an HTTP cache on a local port.

## Install

```sh
go install github.com/orianna-ai/build-cache@latest
```

Or download a binary for macOS or Linux from
[Releases](https://github.com/orianna-ai/build-cache/releases). Pushing a `v*` tag builds and
publishes one with [GoReleaser](https://goreleaser.com).

## Run

Choose a store with a subcommand, and configure it with that subcommand's flags.

| Command | Store | Flags |
|---|---|---|
| `build-cache s3` | An S3 bucket, or a bucket in any service that speaks S3's API | `--bucket` (required), `--endpoint`, `--region`, `--prefix`, `--max-connections` |
| `build-cache memory` | Memory, until the command stops; for trying it out | |

Credentials for `s3` come from the standard AWS configuration: `AWS_ACCESS_KEY_ID` and
`AWS_SECRET_ACCESS_KEY`, or a profile in `~/.aws`. For Cloudflare R2, use an R2 API token's
access key id and secret access key, the account's endpoint, and R2's `auto` region:

```sh
export AWS_ACCESS_KEY_ID=...
export AWS_SECRET_ACCESS_KEY=...

build-cache s3 \
	--bucket omni-cache \
	--endpoint https://<account>.r2.cloudflarestorage.com \
	--region auto \
	--prefix orianna-ai/orianna
```

`--prefix` is prepended to every key, so several repositories can share a bucket without sharing
entries. `--max-connections` (256 by default) bounds the concurrent connections to the bucket.
Without a bound, a build's burst of requests opens a connection per request, and on macOS the TLS
handshakes for thousands of them exhaust the process's threads.

Every command also takes these flags, either of which can be set to an empty string to turn that
cache off:

| Flag | Default | |
|---|---|---|
| `--http-address` | `127.0.0.1:12321` | Address of the HTTP cache. |
| `--llvm-socket` | `~/.build-cache/llvm.sock` | Unix socket of the LLVM cache. |

Run any command with `--help` for details.

## Use

**Xcode** (26 or later): set these build settings, for example in an `.xcconfig`:

```
COMPILATION_CACHE_ENABLE_CACHING = YES
COMPILATION_CACHE_ENABLE_PLUGIN = YES
COMPILATION_CACHE_REMOTE_SERVICE_PATH = $(HOME)/.build-cache/llvm.sock
```

**ccache**:

```sh
export CCACHE_REMOTE_STORAGE="http://127.0.0.1:12321/ccache"
```

**Gradle**, in `settings.gradle`:

```groovy
buildCache {
    remote(HttpBuildCache) {
        url = "http://127.0.0.1:12321/gradle/"
        allowInsecureProtocol = true
        push = true
    }
}
```

**Bazel**:

```sh
bazel build --remote_cache=http://127.0.0.1:12321/bazel //...
```

## How it works

Every cache keeps its entries in the same store, each under its own keys:

| Keys | Entry |
|---|---|
| `http/<path>` | The body of a `PUT` to `<path>` on the HTTP cache. |
| `llvm/kv/<hex key>` | The ids of the objects a compilation produced, by the compilation's key. |
| `llvm/cas/<hex hash>` | An object, by the BLAKE3 hash LLVM identifies it with. |

A miss is never an error: the HTTP cache answers `404 Not Found`, and the LLVM cache answers
`KEY_NOT_FOUND` or `OBJECT_NOT_FOUND`, so the build does the work itself. If the store can't be
reached, the HTTP cache answers `502 Bad Gateway` and the LLVM cache answers `ERROR`.

LLVM objects are stored exactly as LLVM hashes them: the number of references, each reference's
hash, the size of the data, and then the data. Every object read back is checked against its id,
so a corrupt one is an error rather than a wrong build.

## Develop

```sh
go build ./...
go test ./...
go generate ./api  # after changing the protos
```

| Package | |
|---|---|
| `cmd` | The command line: a subcommand for each store. |
| `cache` | `NewServer`, which serves a store on the HTTP address and LLVM socket. |
| `cache/http`, `cache/llvm` | A `Cache` for each protocol. |
| `store` | The `Store` interface. |
| `store/memory`, `store/s3` | A `Store` for each place entries can be kept. |
| `api` | LLVM's compilation cache protocol, and the Go generated from it. |

The protos in `api/` are copied, with a `go_package` option added, from
[`swiftlang/llvm-project`](https://github.com/swiftlang/llvm-project/tree/next/llvm/lib/RemoteCachingService/RemoteCacheProto)
(Apache-2.0 WITH LLVM-exception).
