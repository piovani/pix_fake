package e2e

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

func serviceBlock(t *testing.T, compose, name string) string {
	t.Helper()
	start := strings.Index(compose, "\n  "+name+":\n")
	if start < 0 {
		t.Fatalf("service %s not found", name)
	}
	rest := compose[start+1:]
	if end := regexp.MustCompile(`\n  \S|\n\S`).FindStringIndex(rest[len(name)+4:]); end != nil {
		return rest[:len(name)+4+end[0]]
	}
	return rest
}

func TestJDefense_TheLoginlessGrafanaIsPublishedOnLoopbackOnly(t *testing.T) {
	raw, err := os.ReadFile("../docker-compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	block := serviceBlock(t, string(raw), "lgtm")

	ports := regexp.MustCompile(`(?m)^\s+- "([^"]+)"`).FindAllStringSubmatch(block[strings.Index(block, "ports:"):], -1)

	if len(ports) < 2 {
		t.Fatalf("lgtm publishes %d ports; want Grafana and OTLP", len(ports))
	}
	for _, p := range ports {
		if !strings.HasPrefix(p[1], "127.0.0.1:") {
			t.Errorf("port %q of the loginless Grafana stack is published on every interface", p[1])
		}
	}
}
