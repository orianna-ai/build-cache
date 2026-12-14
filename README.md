# build-cache

A remote build cache for Xcode, Bazel, Go, ccache, sccache, Gradle, Metro, Nx and Turborepo,
backed by any S3-compatible store.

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
eval "$(build-cache setup go)"
eval "$(build-cache setup gradle)"
eval "$(build-cache setup metro)"
eval "$(build-cache setup nx)"
eval "$(build-cache setup sccache)"
eval "$(build-cache setup supabase)"
eval "$(build-cache setup turbo)"
eval "$(build-cache setup xcode)"
```

With Bazel 8.7 or later, `setup bazel` also shares the files Bazel downloads for external
repositories, which it otherwise keeps in its repository cache. An older Bazel warns about a line
of the bazelrc it doesn't know and keeps the HTTP cache.

`serve` also runs a pull-through mirror of container registries on 127.0.0.1:12323, which keeps
every layer it pulls in the bucket. `setup supabase` points the Supabase CLI's image pulls at it.
Docker uses it for Docker Hub images when dockerd runs with `--registry-mirror
http://127.0.0.1:12323`, and for any other registry's image when its name is prefixed with the
mirror, as in `127.0.0.1:12323/ghcr.io/org/app`.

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

Or serve it in the background, and wait until build tools can reach it:

```sh
nohup build-cache serve s3 --bucket my-build-cache >build-cache.log 2>&1 &
build-cache ready --wait
```

Restore a build's outputs from the cache, or build them and save them:

```sh
set -e

key="deps-$(git rev-parse HEAD)"

# restore, falling back to the outputs saved most recently under a prefix
restored=$(build-cache artifact restore \
  --key "$key" \
  --restore-prefix deps- \
  --output DerivedData \
  --output node_modules)

# build and save, unless the key itself was restored
if [ "$restored" != "$key" ]; then
  build_my_app

  build-cache artifact save \
    --key "$key" \
    --output DerivedData \
    --output node_modules
fi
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
