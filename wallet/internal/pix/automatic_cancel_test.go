package pix

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCancellationRoundTrip(t *testing.T) {
	now := time.Date(2026, 12, 10, 13, 0, 0, 0, time.UTC)
	id, err := NewCancellationID("99000001", now)
	if err != nil || len(id) != 29 || id[:18] != "CA9900000120261210" {
		t.Fatalf("id %q, %v", id, err)
	}
	for _, fromPayer := range []bool{true, false} {
		want := CancellationRequest{
			ID: id, TxID: "abcdefghijklmnopqrstuvwxyz12", EndToEndID: "E9900000320261212150012345678901",
			Originator: "52998224725", Reason: "SLBD", FromPayer: fromPayer, From: "99000001", To: "99000003", At: now,
		}
		_, body, err := NewCamt055("99000001", want, now)
		if err != nil {
			t.Fatal(err)
		}
		checkSchema(t, body)
		if kind, _ := MessageKind(body); kind != KindCamt055 {
			t.Fatalf("kind %s", kind)
		}
		got, err := ParseCamt055(body)
		if err != nil || got != want {
			t.Fatalf("camt.055 = %+v, %v", got, err)
		}
	}
	for _, rejection := range []string{"", "FBRD"} {
		want := CancellationAnswer{
			ID: id, TxID: "abcdefghijklmnopqrstuvwxyz12", EndToEndID: "E9900000320261212150012345678901",
			Rejection: rejection, From: "99000003", To: "99000001", At: now,
		}
		_, body, err := NewCamt029("99000003", want, now)
		if err != nil {
			t.Fatal(err)
		}
		checkSchema(t, body)
		got, err := ParseCamt029(body)
		if err != nil || got != want {
			t.Fatalf("camt.029 = %+v, %v", got, err)
		}
	}
}

func TestCancellationCatalogExamples(t *testing.T) {
	dir := filepath.Join("..", "..", "..", "mock", "spi", "docs", "catalog", "spi.5.13.2", "exemplos")
	read := func(name string) []byte {
		body, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Skip("catalog not available:", err)
		}
		return body
	}
	r, err := ParseCamt055(read("camt055/camt.055_SOLIC_PAGADOR_msg.xml"))
	if err != nil || !r.FromPayer || r.Reason != "SLBD" || r.From != "11111111" || r.To != "22222222" || r.At.IsZero() {
		t.Fatalf("camt.055 = %+v, %v", r, err)
	}
	if r, err = ParseCamt055(read("camt055/camt.055_SOLIC_RECEBEDOR_msg.xml")); err != nil || r.FromPayer || r.Reason != "SLCR" {
		t.Fatalf("camt.055 = %+v, %v", r, err)
	}
	a, err := ParseCamt029(read("camt029/camt.029_ACEITA_CANCELAMENTO_msg.xml"))
	if err != nil || a.Rejection != "" || a.ID != "CA22222222202408300001y6j6mt9" {
		t.Fatalf("camt.029 = %+v, %v", a, err)
	}
	if a, err = ParseCamt029(read("camt029/camt.029_PSP_Pagador_Rejeita_Cancelamento.xml")); err != nil || a.Rejection != "FBRD" {
		t.Fatalf("camt.029 = %+v, %v", a, err)
	}
}
