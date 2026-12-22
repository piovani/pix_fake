package channel

import (
	"crypto/x509"
	"fmt"
	"net/url"
	"os"
	"strings"

	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/platform/config"
	"pixfake/wallet/internal/xmldsig"
)

type Clients struct {
	Dict    []pix.DictOption
	SPI     []pix.SPIOption
	Channel *Channel
	Bacen   *Bacen
	// Locations is what reading a dynamic QR code asks for besides https.
	Locations []pix.LocationOption
}

func Setup(cfg config.Config) (Clients, error) {
	switch cfg.PKIMode {
	case "off":
		return Clients{}, nil
	case "on":
	default:
		return Clients{}, fmt.Errorf("channel: WALLET_PKI_MODE is on or off, not %q", cfg.PKIMode)
	}
	hosts := map[string]string{}
	for name, raw := range map[string]string{"DICT_BASE_URL": cfg.DictBaseURL, "SPI_BASE_URL": cfg.SPIBaseURL} {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" {
			return Clients{}, fmt.Errorf("channel: with WALLET_PKI_MODE=on %s must be an https URL, not %q", name, raw)
		}
		hosts[name] = u.Hostname()
	}
	if cfg.TLSCertFile == "" || cfg.TLSKeyFile == "" || cfg.TLSRootsFile == "" {
		return Clients{}, fmt.Errorf("channel: WALLET_TLS_CERT, WALLET_TLS_KEY and WALLET_TLS_ROOTS are required with WALLET_PKI_MODE=on")
	}
	if cfg.PIACertFile == "" || cfg.PIAKeyFile == "" {
		return Clients{}, fmt.Errorf("channel: WALLET_PIA_CERT and WALLET_PIA_KEY are required with WALLET_PKI_MODE=on")
	}
	sign, err := NewSigner(cfg.PIACertFile, cfg.PIAKeyFile, xmldsig.SPI)
	if err != nil {
		return Clients{}, err
	}
	signDict, err := NewSigner(cfg.PIACertFile, cfg.PIAKeyFile, xmldsig.DICT)
	if err != nil {
		return Clients{}, err
	}
	bacen := NewBacen(cfg.STAURL, nil, cfg.BacenRefresh, nil)
	ch, err := New(Config{CertFile: cfg.TLSCertFile, KeyFile: cfg.TLSKeyFile, RootsFile: cfg.TLSRootsFile,
		Active: bacen.Active})
	if err != nil {
		return Clients{}, err
	}
	roots, err := rootsOf(cfg.TLSRootsFile)
	if err != nil {
		return Clients{}, err
	}
	qrHosts, err := parseHosts(cfg.QRHosts)
	if err != nil {
		return Clients{}, err
	}
	sites := NewSites(cfg.STAURL, cfg.STAEnv, nil, cfg.SitesRefresh, nil)
	return Clients{
		Locations: []pix.LocationOption{pix.WithSiteCheck(pix.SiteCheck{Roots: roots, Listed: sites.Check, Hosts: qrHosts})},
		Dict: []pix.DictOption{pix.WithTLSConfig(ch.TLSConfig(or(cfg.DICTServerName, hosts["DICT_BASE_URL"]))), pix.WithDictSigner(signDict),
			pix.WithDictVerifier(bacen.VerifyDictMessage)},
		SPI:     []pix.SPIOption{pix.WithSPITLSConfig(ch.TLSConfig(or(cfg.SPIServerName, hosts["SPI_BASE_URL"]))), pix.WithSPISigner(sign), pix.WithSPIVerifier(bacen.VerifyMessage)},
		Channel: ch,
		Bacen:   bacen,
	}, nil
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func rootsOf(file string) (*x509.CertPool, error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("channel: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(raw) {
		return nil, fmt.Errorf("channel: %s has no certificate", file)
	}
	return pool, nil
}

func parseHosts(list string) (map[string]string, error) {
	hosts := map[string]string{}
	for entry := range strings.SplitSeq(list, ",") {
		if entry = strings.TrimSpace(entry); entry == "" {
			continue
		}
		name, address, found := strings.Cut(entry, "=")
		if !found || name == "" || address == "" {
			return nil, fmt.Errorf("channel: WALLET_QR_HOSTS is name=address,..., not %q", entry)
		}
		hosts[name] = address
	}
	return hosts, nil
}
