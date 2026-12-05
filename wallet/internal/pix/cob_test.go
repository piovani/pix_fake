package pix

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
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
	ctype   string // Content-Type of the location; empty serves none
	hits    atomic.Int32
	// where the location and the JWKS redirect to, when set
	redirect, jwksRedirect string
}

func newLocation(t *testing.T) (*location, string) {
	t.Helper()
	l := &location{status: http.StatusOK, ctype: "application/jose"}
	mux := http.NewServeMux()
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		if l.jwksRedirect != "" {
			http.Redirect(w, r, l.jwksRedirect, http.StatusFound)
			return
		}
		_, _ = w.Write(l.signer.JWKS())
	})
	mux.HandleFunc("/qr/v2/cob/tok", func(w http.ResponseWriter, r *http.Request) {
		if l.redirect != "" {
			http.Redirect(w, r, l.redirect, http.StatusFound)
			return
		}
		if l.ctype != "" {
			w.Header().Set("Content-Type", l.ctype)
		} else {
			w.Header()["Content-Type"] = nil // no header at all, so the server does not sniff one
		}
		w.WriteHeader(l.status)
		if l.raw != "" {
			_, _ = w.Write([]byte(l.raw))
			return
		}
		token, _ := l.signer.Sign([]byte(l.payload))
		_, _ = w.Write([]byte(token))
	})
	l.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		l.hits.Add(1)
		mux.ServeHTTP(w, r)
	}))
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
	p, token, err := NewLocationClient("http").ReadCharge(context.Background(), loc)
	if err != nil {
		t.Fatal(err)
	}
	if parts := strings.Split(token, "."); len(parts) != 3 {
		t.Fatalf("token = %q; want the compact JWS served", token)
	} else if body, err := base64.RawURLEncoding.DecodeString(parts[1]); err != nil || string(body) != cobJSON {
		t.Fatalf("token payload = %q, %v; want the charge", body, err)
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
		"JSON type":   {func(l *location) { l.ctype = "application/json" }, ErrChargeInvalid},
		"no type":     {func(l *location) { l.ctype = "" }, ErrChargeInvalid},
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
			if _, _, err := NewLocationClient("http").ReadCharge(ctx, loc); !errors.Is(err, tt.want) {
				t.Fatalf("err = %v; want %v", err, tt.want)
			}
		})
	}

	l, loc := newLocation(t)
	l.payload = cobJSON
	if _, _, err := NewLocationClient("https").ReadCharge(ctx, loc); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("https to a plain server: %v", err)
	}
	if _, _, err := NewLocationClient("http").ReadCharge(ctx, "/no-host"); !errors.Is(err, ErrChargeInvalid) {
		t.Fatalf("no host: %v", err)
	}
	l.srv.Close()
	if _, _, err := NewLocationClient("http").ReadCharge(ctx, loc); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("site gone: %v", err)
	}
}

func TestReadChargeDoesNotFollowRedirects(t *testing.T) {
	ctx := context.Background()

	l, loc := newLocation(t)
	other, otherLoc := newLocation(t)
	other.payload = cobJSON
	l.redirect = "http://" + otherLoc
	if _, _, err := NewLocationClient("http").ReadCharge(ctx, loc); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("location redirected: %v", err)
	}
	if n := other.hits.Load(); n != 0 {
		t.Fatalf("the redirect was followed: %d requests", n)
	}

	l, loc = newLocation(t)
	other, _ = newLocation(t)
	l.payload = cobJSON
	l.jwksRedirect = other.srv.URL + "/jwks"
	other.signer = l.signer // the key served elsewhere is the right one: only the redirect is wrong
	p, _, err := NewLocationClient("http").ReadCharge(ctx, loc)
	if err == nil || p.TxID != "" {
		t.Fatalf("jku redirected: payload %+v, err %v", p, err)
	}
	if n := other.hits.Load(); n != 0 {
		t.Fatalf("the jku redirect was followed: %d requests", n)
	}
}

func TestReadChargeRefusesBadLocation(t *testing.T) {
	l, loc := newLocation(t)
	l.payload = cobJSON
	host, _, _ := strings.Cut(loc, "/")
	for _, bad := range []string{
		"user@" + host + "/x",
		host + "/x?a=1",
		host + "/x#f",
		host + "/../x",
		host + "/x/%2e%2e/y",
		host + "/x\\y",
		"ho st/x",
		"127.0.0.1:abc/x",
		host + ":/x",
		host,
		"/no-host",
		"bad_host.example/x",
		strings.Repeat("a", 64) + ".example/x",
		"a..b/x",
	} {
		t.Run(bad, func(t *testing.T) {
			if _, _, err := NewLocationClient("http").ReadCharge(context.Background(), bad); !errors.Is(err, ErrChargeInvalid) {
				t.Fatalf("err = %v; want ErrChargeInvalid", err)
			}
		})
	}
	if n := l.hits.Load(); n != 0 {
		t.Fatalf("%d requests made for invalid locations", n)
	}
	if _, _, err := NewLocationClient("http").ReadCharge(context.Background(), loc); err != nil {
		t.Fatalf("valid location: %v", err)
	}
}
