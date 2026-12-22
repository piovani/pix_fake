package redact

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// Spans masks what the spans carry before they are exported: the HTTP instrumentation records whole URLs, and the
// DICT's paths have keys and tax ids in them.
func Spans(next sdktrace.SpanExporter) sdktrace.SpanExporter { return exporter{next} }

type exporter struct{ sdktrace.SpanExporter }

func (e exporter) ExportSpans(ctx context.Context, spans []sdktrace.ReadOnlySpan) error {
	out := make([]sdktrace.ReadOnlySpan, len(spans))
	for i, s := range spans {
		out[i] = span{s}
	}
	return e.SpanExporter.ExportSpans(ctx, out)
}

type span struct{ sdktrace.ReadOnlySpan }

func attributes(kv []attribute.KeyValue) []attribute.KeyValue {
	out := make([]attribute.KeyValue, len(kv))
	for i, a := range kv {
		if a.Value.Type() == attribute.STRING {
			a = a.Key.String(Text(a.Value.AsString()))
		}
		out[i] = a
	}
	return out
}

func (s span) Attributes() []attribute.KeyValue { return attributes(s.ReadOnlySpan.Attributes()) }

func (s span) Events() []sdktrace.Event {
	events := s.ReadOnlySpan.Events()
	out := make([]sdktrace.Event, len(events))
	for i, e := range events {
		e.Attributes = attributes(e.Attributes)
		out[i] = e
	}
	return out
}

func (s span) Status() sdktrace.Status {
	status := s.ReadOnlySpan.Status()
	status.Description = Text(status.Description)
	return status
}
