package pix

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"pixfake/wallet/internal/jws"
)

type location struct {
	srv     *httptest.Server
	signer  *jws.Signer
	payload string
	status  int
	raw     string // served instead of a signed payload, when set
}

func newLocation(t *testing.T) (*location, string) {
	t.Helper()
	l := &location{status: http.StatusOK}
	mux := http.NewServeMux()
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(l.signer.JWKS()) })
	mux.HandleFunc("/qr/v2/cob/tok", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/jose")
		w.WriteHeader(l.status)
		if l.raw != "" {
			_, _ = w.Write([]byte(l.raw))
			return
		}
		token, _ := l.signer.Sign([]byte(l.payload))
		_, _ = w.Write([]byte(token))
	})
	l.srv = httptest.NewServer(mux)
	t.Cleanup(l.srv.Close)
	var err error
	if l.signer, err = jws.NewSigner(l.srv.URL + "/jwks"); err != nil {
		t.Fatal(err)
	}
	return l, strings.TrimPrefix(l.srv.URL, "http://") + "/qr/v2/cob/tok"
}

const cobJSON = `{"revisao":1,"calendario":{"criacao":"2026-12-04T12:00:00.000Z","apresentacao":"2026-12-04T12:05:00Z","expiracao":3600},
	"valor":{"original":"12.00","modalidadeAlteracao":1},"chave":"+5521999990003","txid":"abcdefghijklmnopqrstuvwxyz012",
	"solicitacaoPagador":"Pedido?","infoAdicionais":[{"nome":"Mesa","valor":"7"}],"status":"ATIVA"}`

func TestReadCharge(t *testing.T) {
	l, loc := newLocation(t)
	l.payload = cobJSON
	p, err := NewLocationClient("http").ReadCharge(context.Background(), loc)
	if err != nil {
		t.Fatal(err)
	}
	if p.TxID != "abcdefghijklmnopqrstuvwxyz012" || p.Chave != "+5521999990003" || p.Valor.Original != "12.00" ||
		p.Valor.ModalidadeAlteracao != 1 || p.Status != CobActive || p.Revisao != 1 || p.SolicitacaoPagador != "Pedido?" ||
		len(p.InfoAdicionais) != 1 || p.InfoAdicionais[0].Valor != "7" {
		t.Fatalf("payload = %+v", p)
	}
	if want := time.Date(2026, 12, 4, 13, 0, 0, 0, time.UTC); !p.ExpiresAt().Equal(want) {
		t.Fatalf("ExpiresAt = %v", p.ExpiresAt())
	}
	p.Calendario.Expiracao = 0
	if want := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC); !p.ExpiresAt().Equal(want) {
		t.Fatalf("default expiry = %v", p.ExpiresAt())
	}
}

func TestReadChargeRefused(t *testing.T) {
	ctx := context.Background()
	tests := map[string]struct {
		set  func(*location)
		want error
	}{
		"not found":   {func(l *location) { l.status = http.StatusNotFound }, ErrChargeNotFound},
		"gone":        {func(l *location) { l.status = http.StatusGone }, ErrChargeNotFound},
		"down":        {func(l *location) { l.status = http.StatusServiceUnavailable }, ErrUnavailable},
		"not signed":  {func(l *location) { l.raw = cobJSON }, ErrChargeInvalid},
		"not JSON":    {func(l *location) { l.payload = "nope" }, ErrChargeInvalid},
		"no txid":     {func(l *location) { l.payload = strings.Replace(cobJSON, `"txid"`, `"x"`, 1) }, ErrChargeInvalid},
		"no creation": {func(l *location) { l.payload = strings.Replace(cobJSON, `"criacao"`, `"x"`, 1) }, ErrChargeInvalid},
		"signed by another": {func(l *location) {
			other, _ := jws.NewSigner(l.srv.URL + "/jwks")
			l.raw, _ = other.Sign([]byte(cobJSON))
		}, ErrChargeInvalid},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			l, loc := newLocation(t)
			l.payload = cobJSON
			tt.set(l)
			if _, err := NewLocationClient("http").ReadCharge(ctx, loc); !errors.Is(err, tt.want) {
				t.Fatalf("err = %v; want %v", err, tt.want)
			}
		})
	}

	l, loc := newLocation(t)
	l.payload = cobJSON
	if _, err := NewLocationClient("https").ReadCharge(ctx, loc); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("https to a plain server: %v", err)
	}
	if _, err := NewLocationClient("http").ReadCharge(ctx, "/no-host"); !errors.Is(err, ErrChargeInvalid) {
		t.Fatalf("no host: %v", err)
	}
	l.srv.Close()
	if _, err := NewLocationClient("http").ReadCharge(ctx, loc); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("site gone: %v", err)
	}
}
