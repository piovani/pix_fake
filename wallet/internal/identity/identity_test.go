package identity

import (
	"context"
	"net/url"
	"testing"
)

func TestParsePrincipal(t *testing.T) {
	const id = "0a1b2c3d-0001-4000-8000-000000000001"
	for uri, want := range map[string]Principal{
		"urn:pixfake:customer:" + id:        {Customer, id},
		"urn:pixfake:operator:simulator":    {Operator, "simulator"},
		"urn:pixfake:operator:back-office2": {Operator, "back-office2"},
	} {
		got, err := ParsePrincipal(mustURL(t, uri))
		if err != nil || got != want {
			t.Errorf("ParsePrincipal(%q) = %v, %v; want %v", uri, got, err, want)
		}
	}
	for _, uri := range []string{
		"", "urn:pixfake:other:x", "urn:pixfake:customer:not-a-uuid", "urn:pixfake:customer:" + id + "/x",
		"https://example.com/customer/" + id, "urn:pixfake:operator:Simulator", "urn:pixfake:operator:a", "urn:pixfake:operator:",
	} {
		if got, err := ParsePrincipal(mustURL(t, uri)); err == nil {
			t.Errorf("ParsePrincipal(%q) = %v; want an error", uri, got)
		}
	}
}

func TestThePrincipalTravelsInTheContext(t *testing.T) {
	if _, ok := FromContext(context.Background()); ok {
		t.Fatal("an empty context names a principal")
	}
	want := Principal{Customer, "0a1b2c3d-0001-4000-8000-000000000001"}

	got, ok := FromContext(WithPrincipal(context.Background(), want))

	if !ok || got != want {
		t.Fatalf("FromContext = %v, %v; want %v", got, ok, want)
	}
}

func mustURL(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}
