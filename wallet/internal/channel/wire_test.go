package channel

import (
	"context"
	"crypto/tls"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/platform/config"
)

func baseConfig(w *world, dictURL, spiURL string) config.Config {
	certFile, keyFile := filepath.Join(w.dir, "pia.pem"), filepath.Join(w.dir, "pia.key")
	writeSigningPair(w.t, certFile, keyFile)
	return config.Config{PIACertFile: certFile, PIAKeyFile: keyFile, PKIMode: "on", DictBaseURL: dictURL, SPIBaseURL: spiURL, ISPB: "99000001",
		TLSCertFile: w.certFile, TLSKeyFile: w.keyFile, TLSRootsFile: w.roots, STAURL: "http://127.0.0.1:1", BacenRefresh: time.Hour}
}

func TestOffMeansNoOptionsAndNoFilesRead(t *testing.T) {
	for _, mode := range []string{"off"} {
		got, err := Setup(config.Config{PKIMode: mode, DictBaseURL: "http://x/api/v2", TLSCertFile: "/nope"})

		if err != nil || got.Dict != nil || got.SPI != nil || got.Channel != nil {
			t.Fatalf("%s: %+v, %v", mode, got, err)
		}
	}
}

func TestSetupRefusesWhatCannotWork(t *testing.T) {
	w := newWorld(t)
	good := baseConfig(w, "https://dict.example/api/v2", "https://spi.example/api/v1")
	for name, change := range map[string]func(*config.Config){
		"a mode that is neither":        func(c *config.Config) { c.PKIMode = "maybe" },
		"an empty mode":                 func(c *config.Config) { c.PKIMode = "" },
		"a plain HTTP DICT":             func(c *config.Config) { c.DictBaseURL = "http://dict.example/api/v2" },
		"a plain HTTP SPI":              func(c *config.Config) { c.SPIBaseURL = "http://spi.example/api/v1" },
		"a DICT URL with no host":       func(c *config.Config) { c.DictBaseURL = "https:///api/v2" },
		"an unparsable URL":             func(c *config.Config) { c.SPIBaseURL = "https://[bad" },
		"no certificate path":           func(c *config.Config) { c.TLSCertFile = "" },
		"no key path":                   func(c *config.Config) { c.TLSKeyFile = "" },
		"no roots path":                 func(c *config.Config) { c.TLSRootsFile = "" },
		"no signing certificate":        func(c *config.Config) { c.PIACertFile = "" },
		"a certificate that is missing": func(c *config.Config) { c.TLSCertFile = filepath.Join(w.dir, "nope.pem") },
	} {
		cfg := good
		change(&cfg)

		if _, err := Setup(cfg); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestTheDICTAndSPIClientsReachAServerOverMutualTLS(t *testing.T) {
	w := newWorld(t)
	dictPair, _ := w.ca.leaf(t, leafOptions{host: "dict"})
	spiPair, _ := w.ca.leaf(t, leafOptions{host: "spi"})
	dict, spi := startServer(t, dictPair), startServer(t, spiPair)
	rewrite := func(raw, host string) string {
		u, _ := url.Parse(raw)
		return "https://" + host + ":" + u.Port()
	}
	cfg := baseConfig(w, rewrite(dict.URL, "dict"), rewrite(spi.URL, "spi"))
	clients, err := Setup(cfg)
	if err != nil {
		t.Fatal(err)
	}
	clients.Dict = append(clients.Dict, pix.WithTLSConfig(patchDial(clients.Channel.TLSConfig("dict"), dict.Listener.Addr().String())))
	clients.SPI = append(clients.SPI, pix.WithSPITLSConfig(patchDial(clients.Channel.TLSConfig("spi"), spi.Listener.Addr().String())))

	if clients.Channel == nil || clients.Bacen == nil || len(clients.Dict) == 0 || len(clients.SPI) == 0 {
		t.Fatalf("%+v", clients)
	}
	if err := get(clients.Channel, "dict", dict.URL); err != nil {
		t.Fatalf("dict: %v", err)
	}
	if err := get(clients.Channel, "spi", spi.URL); err != nil {
		t.Fatalf("spi: %v", err)
	}
	if got := <-dict.seen; got.Subject.CommonName != "leaf" || len(got.Subject.OrganizationalUnit) == 0 {
		t.Fatalf("the DICT saw %v", got.Subject)
	}
}

func patchDial(cfg *tls.Config, _ string) *tls.Config { return cfg }

func TestAClientBuiltFromSetupDoesTheHandshakeWithTheNamedHost(t *testing.T) {
	w := newWorld(t)
	pair, _ := w.ca.leaf(t, leafOptions{host: "dict"})
	s := startServer(t, pair)
	u, _ := url.Parse(s.URL)
	cfg := baseConfig(w, "https://dict:"+u.Port()+"/api/v2", "https://spi:1/api/v1")
	cfg.TLSServerName = "dict"
	clients, err := Setup(cfg)
	if err != nil {
		t.Fatal(err)
	}
	// the fake server signs nothing; only the handshake is under test
	client := pix.NewDictClient("https://"+u.Host+"/api/v2", "99000001", append(clients.Dict, pix.WithDictVerifier(nil))...)

	_, err = client.GetEntry(context.Background(), pix.GetEntryParams{Key: "x", PayerID: "1", EndToEndID: "E1"})

	if err != nil && strings.Contains(err.Error(), "certificate") {
		t.Fatalf("the handshake failed: %v", err)
	}
	if got := <-s.seen; got.SerialNumber.Cmp(w.clientC.Leaf.SerialNumber) != 0 {
		t.Fatalf("the server saw %v", got.SerialNumber)
	}
}
