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

## Serve

`build-cache serve` serves a store to build tools. Choose the store with a subcommand, and
configure it with that subcommand's flags.

| Command | Store | Flags |
|---|---|---|
| `build-cache serve s3` | An S3 bucket, or a bucket in any service that speaks S3's API | `--bucket` (required), `--endpoint`, `--region`, `--prefix`, `--max-connections` |
| `build-cache serve memory` | Memory, until the command stops; for trying it out | |

Credentials for `s3` come from the standard AWS configuration: `AWS_ACCESS_KEY_ID` and
`AWS_SECRET_ACCESS_KEY`, or a profile in `~/.aws`. For Cloudflare R2, use an R2 API token's
access key id and secret access key, the account's endpoint, and R2's `auto` region:

```sh
export AWS_ACCESS_KEY_ID=...
export AWS_SECRET_ACCESS_KEY=...

build-cache serve s3 \
	--bucket omni-cache \
	--endpoint https://<account>.r2.cloudflarestorage.com \
	--region auto \
	--prefix orianna-ai/orianna
```

`--prefix` is prepended to every key, so several repositories can share a bucket without sharing
entries. `--max-connections` (256 by default) bounds the concurrent connections to the bucket.
Without a bound, a build's burst of requests opens a connection per request, and on macOS the TLS
handshakes for thousands of them exhaust the process's threads.

`serve` always serves the HTTP cache on `127.0.0.1:12321` and the LLVM cache on the Unix socket
`~/.build-cache/llvm.sock`. They're fixed, so `setup` always points build tools where `serve`
serves.

Run any command with `--help` for details.

## Setup

```sh
echo "try-import $(build-cache setup bazel)" >>~/.bazelrc
build-cache setup ccache
build-cache setup gradle
export XCODE_XCCONFIG_FILE="$(build-cache setup xcode)"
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
| `cmd` | The command line: `serve`, with a subcommand for each store, and `setup`, with a subcommand for each build tool. |
| `cache` | `NewServer`, which serves a store on the HTTP address and LLVM socket. |
| `cache/http`, `cache/llvm` | A `Cache` for each protocol. |
| `store` | The `Store` interface. |
| `store/memory`, `store/s3` | A `Store` for each place entries can be kept. |
| `api` | LLVM's compilation cache protocol, and the Go generated from it. |

The protos in `api/` are copied, with a `go_package` option added, from
[`swiftlang/llvm-project`](https://github.com/swiftlang/llvm-project/tree/next/llvm/lib/RemoteCachingService/RemoteCacheProto)
(Apache-2.0 WITH LLVM-exception).
