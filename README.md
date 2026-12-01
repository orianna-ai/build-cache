# build-cache

A remote build cache for Xcode, Bazel, ccache and Gradle, backed by any S3-compatible store.

## Getting started

Install build-cache, then point your build tools at it:

```sh
go install github.com/orianna-ai/build-cache@latest

echo "try-import $(build-cache setup bazel)" >>~/.bazelrc
build-cache setup ccache
build-cache setup gradle
export XCODE_XCCONFIG_FILE="$(build-cache setup xcode)"
```

Then serve your bucket while you build. Credentials come from the standard AWS environment
variables, or a profile in `~/.aws`:

```sh
export AWS_ACCESS_KEY_ID=...
export AWS_SECRET_ACCESS_KEY=...

build-cache serve s3 --bucket my-build-cache
```

For Cloudflare R2, use an R2 API token's access key id and secret access key, and add
`--endpoint https://<account>.r2.cloudflarestorage.com --region auto`. Run `build-cache serve s3
--help` for the other options.

To export metrics, set the standard OpenTelemetry environment variables, for example
`OTEL_METRICS_EXPORTER=otlp` and `OTEL_EXPORTER_OTLP_ENDPOINT`, or `OTEL_METRICS_EXPORTER=prometheus`
to serve them on `localhost:9464/metrics`. build-cache records each request's duration and outcome
(`hit`, `miss`, `ok` or `error`) as `build_cache.http.request.duration` and
`build_cache.llvm.request.duration`, requests in flight as `build_cache.http.active_requests` and
`build_cache.llvm.active_requests`, and each request to the bucket as
`build_cache.store.request.duration` and `http.client.request.duration`.

Binaries for macOS and Linux are also on
[Releases](https://github.com/orianna-ai/build-cache/releases).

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

To release, push a `vX.Y.Z` tag on `main`. The release workflow builds macOS and Linux binaries with
[GoReleaser](https://goreleaser.com) and publishes them on
[Releases](https://github.com/orianna-ai/build-cache/releases).
