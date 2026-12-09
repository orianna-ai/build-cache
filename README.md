# build-cache

A remote build cache for Xcode, Bazel, ccache, sccache, Gradle, Metro, Nx and Turborepo, backed
by any S3-compatible store.

## Getting started

Install build-cache with Go, or download it from the latest release:

```sh
# go
go install github.com/orianna-ai/build-cache@latest

# curl
curl -fsSL "https://github.com/orianna-ai/build-cache/releases/latest/download/build-cache-$(uname -s | tr A-Z a-z)-$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/').tar.gz" | tar -xz -C /usr/local/bin build-cache
```

Point your build tools at the cache:

```sh
eval "$(build-cache setup all)"
eval "$(build-cache setup bazel)"
eval "$(build-cache setup ccache)"
eval "$(build-cache setup gradle)"
eval "$(build-cache setup metro)"
eval "$(build-cache setup nx)"
eval "$(build-cache setup sccache)"
eval "$(build-cache setup turbo)"
eval "$(build-cache setup xcode)"
```

With Bazel 8.7 or later, `setup bazel` also shares the files Bazel downloads for external
repositories, which it otherwise keeps in its repository cache. An older Bazel warns about a line
of the bazelrc it doesn't know and keeps the HTTP cache.

Serve the build cache while you build:

```sh
export AWS_ACCESS_KEY_ID=...
export AWS_SECRET_ACCESS_KEY=...

# s3
build-cache serve s3 --bucket my-build-cache

# r2
build-cache serve s3 \
  --bucket my-build-cache \
  --endpoint https://<account>.r2.cloudflarestorage.com \
  --region auto \
  --read-endpoint https://build-cache.example.com \
  --read-headers x-build-cache-key=...
```

If the read endpoint is behind a CDN, its cache must respect the origin's `Cache-Control` headers.
An entry is stored with the `Cache-Control` header of the request that wrote it, and `build-cache run`
saves its entries as `no-store`, because `run --reset` and corrupt entries replace what's under a key
and a CDN that overrode the header would keep serving the old entry.

Or serve it in the background, and wait until build tools can reach it:

```sh
nohup build-cache serve s3 --bucket my-build-cache >build-cache.log 2>&1 &
build-cache ready --wait
```

Cache a command's output under a key, or restore it if it's already cached:

```sh
build-cache run --key "$key" --output build/MyApp.app -- build_my_app
```

A key can hold several outputs. Outputs are saved in one tar archive, each under its path, so they
are restored to the paths they were saved from:

```sh
build-cache run --key "$key" --output DerivedData --output node_modules -- build_my_app
```

Export metrics with OpenTelemetry's standard environment variables:

```sh
export OTEL_METRICS_EXPORTER=otlp
export OTEL_EXPORTER_OTLP_ENDPOINT=https://otel-collector.example.com
```

## How it works

```mermaid
flowchart LR
  subgraph machineB["build machine B"]
    toolsB["Xcode, Bazel, ccache, Gradle"] <--> cacheB["build-cache"]
  end
  subgraph machineA["build machine A"]
    toolsA["Xcode, Bazel, ccache, Gradle"] <--> cacheA["build-cache"]
  end
  cacheB <--> bucket[("S3-compatible bucket")]
  cacheA <--> bucket
```

Each build machine runs its own build-cache, which reads and writes the bucket directly. This means:

- **There's no server to run.** Nothing sits between the build machines and the bucket, so there's
  nothing to deploy or scale, and adding machines only adds load on the bucket.
- **Builds stay local.** Build tools talk to build-cache on localhost, and only build-cache holds
  the bucket's credentials.
- **Every result is shared.** Anything one machine builds is a cache hit on every other machine,
  and on its own next build.
- **A broken cache never breaks a build.** On a miss, the build tool does the work itself. If the
  bucket can't be reached, build-cache answers with an error instead of a wrong result, and the tool
  builds without the cache.

## Making changes

```sh
# build
go build ./...

# test
go test ./...

# protoc
go generate ./api

# release
git fetch origin main && git tag vX.Y.Z origin/main && git push origin vX.Y.Z
```
