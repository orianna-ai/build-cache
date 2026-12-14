package cmd

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/resource"
)

// TestNewResource checks that every resource gets a `service.instance.id` of its own, and that
// `OTEL_RESOURCE_ATTRIBUTES` adds attributes and overrides the ones set by default.
func TestNewResource(t *testing.T) {
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "repository=owner/name")

	first := newTestResource(t)
	second := newTestResource(t)

	firstID, _ := first.Set().Value("service.instance.id")
	secondID, _ := second.Set().Value("service.instance.id")

	if firstID.AsString() == "" {
		t.Fatal("got no service.instance.id")
	}

	if firstID == secondID {
		t.Fatalf("got service.instance.id %q twice, want one per resource", firstID.AsString())
	}

	want := map[attribute.Key]string{
		"repository":   "owner/name",
		"service.name": "build-cache",
	}
	for key, value := range want {
		if got, _ := first.Set().Value(key); got.AsString() != value {
			t.Errorf("got %s %q, want %q", key, got.AsString(), value)
		}
	}

	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "service.instance.id=host-1")

	if got, _ := newTestResource(t).Set().Value("service.instance.id"); got.AsString() != "host-1" {
		t.Errorf("got service.instance.id %q, want %q", got.AsString(), "host-1")
	}
}

// newTestResource returns `newResource`'s resource, and fails the test if it returns an error.
func newTestResource(t *testing.T) *resource.Resource {
	t.Helper()

	res, err := newResource(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	return res
}
