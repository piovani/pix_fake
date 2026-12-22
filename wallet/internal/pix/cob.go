package pix

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"pixfake/wallet/internal/jws"
)

var (
	ErrChargeNotFound = errors.New("pix: charge not found at the location")
	ErrChargeInvalid  = errors.New("pix: charge payload invalid")
)

// Status of an immediate charge (CobStatus of the API Pix 2.10.0).
const (
	CobActive         = "ATIVA"
	CobConcluded      = "CONCLUIDA"
	CobRemovedByUser  = "REMOVIDA_PELO_USUARIO_RECEBEDOR"
	CobRemovedByPSP   = "REMOVIDA_PELO_PSP"
	DefaultExpiration = 86400
)

// CobPayload is what the location of a dynamic QR code serves (CobPayload of the API Pix 2.10.0; Manual de Padrões para
// Iniciação do Pix 2.10.0, section 2.7.1.1).
type CobPayload struct {
	Revisao    int `json:"revisao"`
	Calendario struct {
		Criacao      time.Time `json:"criacao"`
		Apresentacao time.Time `json:"apresentacao"`
		Expiracao    int       `json:"expiracao,omitempty"`
	} `json:"calendario"`
	Devedor *Devedor `json:"devedor,omitempty"`
	Valor   struct {
		Original            string    `json:"original"`
		ModalidadeAlteracao int       `json:"modalidadeAlteracao,omitempty"`
		Retirada            *Retirada `json:"retirada,omitempty"`
	} `json:"valor"`
	Chave              string          `json:"chave"`
	TxID               string          `json:"txid"`
	SolicitacaoPagador string          `json:"solicitacaoPagador,omitempty"`
	InfoAdicionais     []InfoAdicional `json:"infoAdicionais,omitempty"`
	Status             string          `json:"status"`
}

// Devedor is the debtor of a charge; the address and the email are of a cobv (DadosDevedor of the API Pix).
type Devedor struct {
	CPF        string `json:"cpf,omitempty"`
	CNPJ       string `json:"cnpj,omitempty"`
	Nome       string `json:"nome,omitempty"`
	Email      string `json:"email,omitempty"`
	Logradouro string `json:"logradouro,omitempty"`
	Cidade     string `json:"cidade,omitempty"`
	UF         string `json:"uf,omitempty"`
	CEP        string `json:"cep,omitempty"`
}

type InfoAdicional struct {
	Nome  string `json:"nome"`
	Valor string `json:"valor"`
}

// ExpiresAt is when the charge stops taking payments: its creation plus expiracao (24 hours when left out).
func (p CobPayload) ExpiresAt() time.Time {
	exp := p.Calendario.Expiracao
	if exp <= 0 {
		exp = DefaultExpiration
	}
	return p.Calendario.Criacao.Add(time.Duration(exp) * time.Second)
}

// LocationClient reads the payload of a dynamic QR code at its location and checks its signature.
type LocationClient struct {
	client   *http.Client
	scheme   string
	verifier jws.Verifier
}

// NewLocationClient reads locations over scheme: https in the real world, http against the mocks. Neither the location
// nor the jku is followed through a redirect: a 3xx counts as unavailable. Over https the client refuses to connect to a
// loopback, private, link-local, CGNAT or unspecified address, whatever name or notation led to it; over http, the
// local mode, it reaches the mocks on the same machine.
func NewLocationClient(scheme string, opts ...LocationOption) *LocationClient {
	c := jws.NoRedirectClient(5 * time.Second)
	if scheme == "https" {
		t := http.DefaultTransport.(*http.Transport).Clone()
		t.Proxy = nil
		t.DialContext = (&net.Dialer{Timeout: 5 * time.Second, Control: refuseNonPublic}).DialContext
		c.Transport = t
	}
	lc := &LocationClient{client: c, scheme: scheme, verifier: jws.Verifier{Client: c, Scheme: scheme, Cache: jws.NewKeyCache(5 * time.Minute)}}
	for _, o := range opts {
		o(lc)
	}
	return lc
}

type LocationOption func(*LocationClient)

// SiteCheck is what the Bacen asks of a QR code site and of its JWS (Vol. II 4 and 5.1).
type SiteCheck struct {
	Roots *x509.CertPool
	// Listed refuses a site certificate that is not in the published list.
	Listed func(context.Context, *x509.Certificate) error
	// Hosts maps a host name to the address it is reached at, for names that only exist in development. Such a host
	// may be on a local address.
	Hosts map[string]string
}

// WithSiteCheck makes the client require, over https, a listed certificate of the chain for the site and an x5c of the
// chain for the JWS.
func WithSiteCheck(check SiteCheck) LocationOption {
	return func(c *LocationClient) {
		t := http.DefaultTransport.(*http.Transport).Clone()
		t.Proxy = nil
		public := &net.Dialer{Timeout: 5 * time.Second, Control: refuseNonPublic}
		t.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			if host, port, err := net.SplitHostPort(address); err == nil && check.Hosts[host] != "" {
				return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, net.JoinHostPort(check.Hosts[host], port))
			}
			return public.DialContext(ctx, network, address)
		}
		t.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: check.Roots,
			VerifyConnection: func(cs tls.ConnectionState) error {
				leaf := cs.PeerCertificates[0]
				// Go accepts a wildcard; a QR code site must not have one
				if slices.ContainsFunc(leaf.DNSNames, func(n string) bool { return strings.Contains(n, "*") }) {
					return errors.New("the site certificate has a wildcard host")
				}
				return check.Listed(context.Background(), leaf)
			}}
		c.client.Transport = t
		c.verifier.Roots = check.Roots
	}
}

// ReadCharge also returns the signed token as served, which the payer's PSP keeps to settle disputes with the receiver's
// (Manual de Padrões para Iniciação do Pix 2.10.0, section 2.7.1.1).
func (c *LocationClient) ReadCharge(ctx context.Context, location string) (CobPayload, string, error) {
	raw, token, err := c.read(ctx, location, "")
	if err != nil {
		return CobPayload{}, "", err
	}
	var p CobPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return CobPayload{}, "", fmt.Errorf("%w: %v", ErrChargeInvalid, err)
	}
	if p.TxID == "" || p.Chave == "" || p.Status == "" || p.Calendario.Criacao.IsZero() || p.Valor.Original == "" {
		return CobPayload{}, "", fmt.Errorf("%w: txid, chave, status, calendario.criacao and valor.original are required", ErrChargeInvalid)
	}
	return p, token, nil
}

// ReadDueCharge reads a charge with a due date (a /cobv/ location) as computed for payment on dpp by a payer of the
// municipality codMun (section 2.7.1.2). A 400 of the location is ErrChargeDateRefused.
func (c *LocationClient) ReadDueCharge(ctx context.Context, location string, dpp time.Time, codMun string) (CobVPayload, string, error) {
	q := url.Values{"DPP": {FormatDate(dpp)}}
	if codMun != "" {
		q.Set("codMun", codMun)
	}
	raw, token, err := c.read(ctx, location, q.Encode())
	if err != nil {
		return CobVPayload{}, "", err
	}
	var p CobVPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return CobVPayload{}, "", fmt.Errorf("%w: %v", ErrChargeInvalid, err)
	}
	if p.TxID == "" || p.Chave == "" || p.Status == "" || p.Calendario.Criacao.IsZero() || p.Valor.Final == "" ||
		p.Calendario.DataDeVencimento == "" {
		return CobVPayload{}, "", fmt.Errorf("%w: txid, chave, status, calendario.criacao, calendario.dataDeVencimento and valor.final are required", ErrChargeInvalid)
	}
	return p, token, nil
}

// read fetches the location, with query added after the location is checked, and verifies its JWS.
func (c *LocationClient) read(ctx context.Context, location, query string) ([]byte, string, error) {
	u, err := c.locationURL(location)
	if err != nil {
		return nil, "", fmt.Errorf("%w: location %q: %v", ErrChargeInvalid, location, err)
	}
	u.RawQuery = query
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, "", fmt.Errorf("%w: location %q", ErrChargeInvalid, location)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("%w: location: %v", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	switch {
	case err != nil:
		return nil, "", fmt.Errorf("%w: location: %v", ErrUnavailable, err)
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		return nil, "", ErrChargeNotFound
	case resp.StatusCode == http.StatusBadRequest && query != "":
		return nil, "", ErrChargeDateRefused
	case resp.StatusCode != http.StatusOK:
		return nil, "", fmt.Errorf("%w: location answered %d", ErrUnavailable, resp.StatusCode)
	case !strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "application/jose"):
		return nil, "", fmt.Errorf("%w: location is not application/jose", ErrChargeInvalid)
	}

	token := string(body)
	raw, err := c.verifier.Verify(ctx, token, u.Host)
	switch {
	case errors.Is(err, jws.ErrUnavailable):
		return nil, "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	case err != nil:
		return nil, "", fmt.Errorf("%w: %v", ErrChargeInvalid, err)
	}
	return raw, token, nil
}

var carrierGradeNAT = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

func nonPublic(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() ||
		ip.IsUnspecified() || carrierGradeNAT.Contains(ip)
}

func refuseNonPublic(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(host); ip == nil || nonPublic(ip) {
		return fmt.Errorf("address %s is not a public one", host)
	}
	return nil
}

var (
	dnsName  = regexp.MustCompile(`^[A-Za-z0-9.-]+$`)
	pathChar = regexp.MustCompile(`^[A-Za-z0-9._~/-]*$`)
	digits   = regexp.MustCompile(`^[0-9]+$`)
)

// locationURL checks every part of the URL before any request, as the Manual de Padrões para Iniciação do Pix 2.10.0
// asks (section 2.5.2, note 14).
func (c *LocationClient) locationURL(location string) (*url.URL, error) {
	if strings.ContainsAny(location, "\\ @?#") {
		return nil, errors.New("backslash, space, userinfo, query or fragment")
	}
	u, err := url.Parse(c.scheme + "://" + location)
	if err != nil {
		return nil, err
	}
	hostname := u.Hostname()
	if hostname == "" {
		return nil, errors.New("no host")
	}
	if net.ParseIP(hostname) == nil && !validDNSName(hostname) {
		return nil, errors.New("host is neither a DNS name nor an IP")
	}
	if port := u.Port(); (port == "" && strings.HasSuffix(u.Host, ":")) || (port != "" && !digits.MatchString(port)) {
		return nil, errors.New("port is not numeric")
	}
	path := u.EscapedPath()
	if !strings.HasPrefix(path, "/") || !pathChar.MatchString(path) {
		return nil, errors.New("path must start with / and use only letters, digits and ._~/-")
	}
	for _, seg := range strings.Split(path, "/") {
		if seg == ".." {
			return nil, errors.New("path has a .. segment")
		}
	}
	return u, nil
}

func validDNSName(name string) bool {
	if !dnsName.MatchString(name) {
		return false
	}
	for _, label := range strings.Split(name, ".") {
		if label == "" || len(label) > 63 {
			return false
		}
	}
	return true
}
