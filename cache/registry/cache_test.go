package registry

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/go-containerregistry/pkg/name"
	ggcrregistry "github.com/google/go-containerregistry/pkg/registry"
	"github.com/google/go-containerregistry/pkg/v1/random"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/validate"

	"github.com/orianna-ai/build-cache/store/memory"
)

// TestPullThrough pulls a multi-platform image through the mirror, then pulls it again while the
// upstream registry rate limits every request, which only works if the first pull stored the
// tag's digest, every manifest and every layer.
func TestPullThrough(t *testing.T) {
	var limited atomic.Bool

	registry := ggcrregistry.New()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if limited.Load() {
			http.Error(w, "rate exceeded", http.StatusTooManyRequests)
			return
		}

		registry.ServeHTTP(w, r)
	}))
	defer upstream.Close()

	index, err := random.Index(256, 2, 2)
	if err != nil {
		t.Fatal(err)
	}

	upstreamHost := strings.TrimPrefix(upstream.URL, "http://")
	upstreamRef, err := name.ParseReference(upstreamHost + "/test/image:v1")
	if err != nil {
		t.Fatal(err)
	}

	if err := remote.WriteIndex(upstreamRef, index); err != nil {
		t.Fatal(err)
	}

	mirror := httptest.NewServer(&Cache{
		DefaultRegistry: upstreamHost,
		Logger:          slog.New(slog.DiscardHandler),
		Store:           memory.NewStore(memory.Config{}),
	})
	defer mirror.Close()

	want, err := index.Digest()
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name    string
		limited bool
	}{
		{name: "from upstream", limited: false},
		{name: "while upstream rate limits", limited: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			limited.Store(test.limited)

			ref, err := name.ParseReference(strings.TrimPrefix(mirror.URL, "http://") + "/test/image:v1")
			if err != nil {
				t.Fatal(err)
			}

			pulled, err := remote.Index(ref)
			if err != nil {
				t.Fatal(err)
			}

			got, err := pulled.Digest()
			if err != nil {
				t.Fatal(err)
			}

			if got != want {
				t.Fatalf("pulled %s, want %s", got, want)
			}

			if err := validate.Index(pulled); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestUpstreamName checks that a repository whose first component is a host is mirrored from that
// host, and any other repository from Docker Hub.
func TestUpstreamName(t *testing.T) {
	cache := &Cache{}

	for repository, want := range map[string]string{
		"library/nginx":                    "index.docker.io/library/nginx",
		"public.ecr.aws/supabase/postgres": "public.ecr.aws/supabase/postgres",
		"localhost:5000/team/app":          "localhost:5000/team/app",
		"localhost/team/app":               "localhost/team/app",
	} {
		if got := cache.upstreamName(repository); got != want {
			t.Errorf("upstreamName(%q) = %q, want %q", repository, got, want)
		}
	}
}
