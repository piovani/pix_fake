package redact_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"pixfake/wallet/internal/platform/redact"
)

func TestKinds(t *testing.T) {
	for _, c := range []struct {
		fn       func(string) string
		in, want string
	}{
		{redact.TaxID, "52998224725", "***.982.247-**"},
		{redact.TaxID, "11222333000181", "**.222.***/****-**"},
		{redact.TaxID, "123", "***"},
		{redact.TaxID, "", ""},
		{redact.Email, "maria@example.com", "m***@example.com"},
		{redact.Email, "érica@exemplo.com.br", "é***@exemplo.com.br"},
		{redact.Email, "@x", "***"},
		{redact.Phone, "+5561988887777", "+55***77"},
		{redact.Phone, "+1", "***"},
		{redact.Key, "5c1f4ac6-8d2e-4f6b-9a4e-1f2d3c4b5a69", "5c1f4ac6***"},
		{redact.Key, "short", "***"},
		{redact.Name, "João  da Silva", "J*** d*** S***"},
		{redact.Name, "", ""},
	} {
		if got := c.fn(c.in); got != c.want {
			t.Errorf("%q = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestText(t *testing.T) {
	for in, want := range map[string]string{
		`Get "https://dict/api/v2/entries/%2B5561988887777": refused`:    `Get "https://dict/api/v2/entries/+55***77": refused`,
		"/api/v2/persons/52998224725/statistics?x=11222333000181":        "/api/v2/persons/***.982.247-**/statistics?x=**.222.***/****-**",
		"key maria@example.com of 52998224725":                           "key m***@example.com of ***.982.247-**",
		"/api/v2/entries/5c1f4ac6-8d2e-4f6b-9a4e-1f2d3c4b5a69":           "/api/v2/entries/5c1f4ac6***",
		"E99000001202612220731K0qAgBVs16c 99000001 2026-12-22T07:31:00Z": "E99000001202612220731K0qAgBVs16c 99000001 2026-12-22T07:31:00Z",
		"postgres://wallet:wallet@localhost:5434/wallet":                 "postgres://wallet:wallet@localhost:5434/wallet",
		"payment 5c1f4ac6-8d2e-4f6b-9a4e-123456789012 settled":           "payment 5c1f4ac6-8d2e-4f6b-9a4e-123456789012 settled",
	} {
		if got := redact.Text(in); got != want {
			t.Errorf("Text(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestHandlerAndSpans(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(redact.Handler(slog.NewTextHandler(&buf, nil))).With("who", "52998224725")
	log.Error("lookup of maria@example.com", "err", errors.New("no key +5561988887777"), slog.Group("g", "tax", "52998224725"), "n", 3)
	for _, leak := range []string{"52998224725", "maria@", "988887777"} {
		if strings.Contains(buf.String(), leak) {
			t.Errorf("the log has %q: %s", leak, buf.String())
		}
	}

	memory := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(redact.Spans(memory)))
	_, span := tp.Tracer("t").Start(context.Background(), "op")
	span.SetAttributes(attribute.String("url.full", "http://dict/entries/52998224725"))
	span.RecordError(errors.New("maria@example.com not found"))
	span.End()
	got := memory.GetSpans()[0]
	if got.Attributes[0].Value.AsString() != "http://dict/entries/***.982.247-**" {
		t.Errorf("attributes = %v", got.Attributes)
	}
	for _, a := range got.Events[0].Attributes {
		if strings.Contains(a.Value.AsString(), "maria@") {
			t.Errorf("event = %v", a)
		}
	}
}
