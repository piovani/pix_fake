package telemetry

import (
	"net/http"
	"strings"
	"unicode"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

func Handler(h http.Handler, service string) http.Handler {
	return otelhttp.NewHandler(h, service,
		otelhttp.WithFilter(func(r *http.Request) bool {
			return r.URL.Path != "/healthz" && !(r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/stream/"))
		}),
		otelhttp.WithSpanNameFormatter(func(_ string, r *http.Request) string { return r.Method + " " + route(r.URL.Path) }))
}

func route(path string) string {
	parts := strings.Split(path, "/")
	for i, p := range parts {
		hasDigit := strings.IndexFunc(p, unicode.IsDigit) >= 0
		if strings.ContainsAny(p, "@+%") || (hasDigit && len(p) > 3) {
			parts[i] = "{id}"
		}
	}
	return strings.Join(parts, "/")
}
