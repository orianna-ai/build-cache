# build-cache

A remote build cache for Xcode, Bazel, ccache and Gradle, backed by any S3-compatible store.

| Tool | Protocol | Served on |
|---|---|---|
| Xcode | LLVM's compilation cache, over gRPC | `~/.build-cache/llvm.sock` |
| Bazel, ccache, Gradle | HTTP cache | `127.0.0.1:12321` |

## Getting started

```sh
go install github.com/orianna-ai/build-cache@latest

export AWS_ACCESS_KEY_ID=...
export AWS_SECRET_ACCESS_KEY=...
build-cache serve s3 --bucket my-build-cache &

echo "try-import $(build-cache setup bazel)" >>~/.bazelrc
build-cache setup ccache
build-cache setup gradle
export XCODE_XCCONFIG_FILE="$(build-cache setup xcode)"
```

Binaries for macOS and Linux are also on
[Releases](https://github.com/orianna-ai/build-cache/releases).

## Stores

| Command | Store |
|---|---|
| `build-cache serve s3` | An S3 bucket, or a bucket in any service that speaks S3's API |
| `build-cache serve memory` | Memory, until the command stops |

`serve s3` takes these flags:

| Flag | |
|---|---|
| `--bucket` | Bucket to store the cache in. Required. |
| `--endpoint` | URL of a service that speaks S3's API, to use instead of AWS. |
| `--region` | Region of the bucket. Defaults to the environment's. |
| `--prefix` | Prepended to every key, so several repositories can share a bucket. |
| `--max-connections` | Concurrent connections to the bucket. Defaults to 256. |

Credentials come from the standard AWS configuration: `AWS_ACCESS_KEY_ID` and
`AWS_SECRET_ACCESS_KEY`, or a profile in `~/.aws`. For Cloudflare R2, use an R2 API token's access
key id and secret access key, with the account's endpoint and R2's `auto` region:

```sh
build-cache serve s3 \
	--bucket my-build-cache \
	--endpoint https://<account>.r2.cloudflarestorage.com \
	--region auto
```

## How it works

build-cache runs on every build machine, next to the build, and talks to the bucket directly:

```mermaid
flowchart LR
  subgraph machineA["build machine A"]
    toolsA["Xcode, Bazel, ccache, Gradle"] <--> cacheA["build-cache"]
  end
  subgraph machineB["build machine B"]
    toolsB["Xcode, Bazel, ccache, Gradle"] <--> cacheB["build-cache"]
  end
  cacheA <--> bucket[("S3-compatible bucket")]
  cacheB <--> bucket
```

- **No cache server to run.** There's nothing to deploy, scale or keep up between the build machines
  and the bucket, so adding build machines adds no load anywhere but the bucket.
- **Builds talk to localhost.** Build tools reach the cache over a local socket and port, and only
  build-cache holds the bucket's credentials, so a build never sees them.
- **Every machine shares every result.** A compilation done on one machine is a cache hit on all
  the others, and on the next run of the same machine.
- **A miss is never an error.** On a miss the build does the work itself. If the bucket can't be
  reached, build-cache answers with an error (`502 Bad Gateway` over HTTP, `ERROR` to Xcode) rather
  than a wrong result.

Every tool's entries go in the same bucket, each under its own keys:

| Key | Entry |
|---|---|
| `http/<path>` | The body of a `PUT` to `<path>` on the HTTP cache. |
| `llvm/kv/<hex key>` | The ids of the objects a compilation produced. |
| `llvm/cas/<hex hash>` | An object, by the BLAKE3 hash LLVM identifies it with. |

LLVM objects are stored exactly as LLVM hashes them, so every object read back is checked against
its id, and a corrupt one is an error rather than a wrong build. Connections to the bucket are
capped, because a build makes thousands of requests at once, and on macOS a TLS handshake for each
would exhaust the process's threads.

## Making changes

```sh
go build ./...
go test ./...
go generate ./api  # after changing the protos
```

Pushing a `v*` tag releases binaries with [GoReleaser](https://goreleaser.com).

| Package | |
|---|---|
| `cmd` | The command line: `serve` and `setup`. |
| `cache` | `NewServer`, which serves a store on the HTTP address and LLVM socket. |
| `cache/http`, `cache/llvm` | A `Cache` for each protocol. |
| `store` | The `Store` interface. |
| `store/memory`, `store/s3` | A `Store` for each place entries can be kept. |
| `api` | LLVM's compilation cache protocol, and the Go generated from it. |

The protos in `api/` are copied, with a `go_package` option added, from
[`swiftlang/llvm-project`](https://github.com/swiftlang/llvm-project/tree/next/llvm/lib/RemoteCachingService/RemoteCacheProto)
(Apache-2.0 WITH LLVM-exception).
