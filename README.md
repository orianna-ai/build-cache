# build-cache

A remote build cache for Xcode, Bazel, ccache, sccache, Gradle, Metro and Turborepo, backed by
any S3-compatible store.

## Getting started

Install build-cache with Go, or download it from the latest release:

```sh
# go
go install github.com/orianna-ai/build-cache@latest

# curl
curl -fsSL "https://github.com/orianna-ai/build-cache/releases/latest/download/build-cache-$(uname -s | tr A-Z a-z)-$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/').tar.gz" | tar -xz -C /usr/local/bin build-cache
```

Point your build tools at the cache, all at once or one at a time:

```sh
# all
eval "$(build-cache setup all)"

# bazel
echo "try-import $(build-cache setup bazel)" >>~/.bazelrc

# ccache
export CCACHE_REMOTE_STORAGE="$(build-cache setup ccache)"

# expo
export EXPO_OVERRIDE_METRO_CONFIG="$(build-cache setup metro)"

# gradle
build-cache setup gradle

# metro
npx react-native start --config "$(build-cache setup metro)"

# sccache
export SCCACHE_CONF="$(build-cache setup sccache)"

# turborepo
export TURBO_API=http://127.0.0.1:12321/turbo TURBO_TEAM=build-cache TURBO_TOKEN=build-cache

# xcode
export XCODE_XCCONFIG_FILE="$(build-cache setup xcode)"
```

Serve the build cache while you build:

```sh
export AWS_ACCESS_KEY_ID=...
export AWS_SECRET_ACCESS_KEY=...

# s3
build-cache serve s3 --bucket my-build-cache

# r2
build-cache serve s3 --bucket my-build-cache --endpoint https://<account>.r2.cloudflarestorage.com --region auto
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

To release, push a `vX.Y.Z` tag on `main`. The release workflow builds macOS and Linux binaries with
[GoReleaser](https://goreleaser.com) and publishes them on
[Releases](https://github.com/orianna-ai/build-cache/releases).
