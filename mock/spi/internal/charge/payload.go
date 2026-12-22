package charge

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"
	"time"
)

// Payload is the JSON of an immediate charge read at its location (CobPayload of the API Pix).
type Payload struct {
	Revisao    int `json:"revisao"`
	Calendario struct {
		Criacao      string `json:"criacao"`
		Apresentacao string `json:"apresentacao"`
		Expiracao    int    `json:"expiracao"`
	} `json:"calendario"`
	Valor struct {
		Original            string    `json:"original"`
		ModalidadeAlteracao int       `json:"modalidadeAlteracao,omitempty"`
		Retirada            *retirada `json:"retirada,omitempty"`
	} `json:"valor"`
	Chave              string `json:"chave"`
	TxID               string `json:"txid"`
	SolicitacaoPagador string `json:"solicitacaoPagador,omitempty"`
	Status             string `json:"status"`
}

func (s *Service) payloadOf(c Charge) Payload {
	var p Payload
	p.Calendario.Criacao = c.CreatedAt.UTC().Format(time.RFC3339Nano)
	p.Calendario.Apresentacao = s.now().UTC().Format(time.RFC3339Nano)
	p.Calendario.Expiracao = c.Expiration
	p.Valor.Original = fmt.Sprintf("%d.%02d", c.AmountCents/100, c.AmountCents%100)
	if c.Editable {
		p.Valor.ModalidadeAlteracao = 1
	}
	p.Valor.Retirada = retiradaOf(c.Withdrawal)
	p.Chave, p.TxID, p.SolicitacaoPagador, p.Status = c.Key, c.TxID, c.PayerRequest, c.Status
	return p
}

// Signed returns the JWS (compact serialization) of the charge whose location token is given.
func (s *Service) Signed(ctx context.Context, participant, token string) (string, error) {
	c, err := s.store.ChargeByToken(ctx, token)
	if err != nil {
		return "", err
	}
	if c.Participant != participant || c.Due() {
		return "", ErrNotFound
	}
	body, err := json.Marshal(s.payloadOf(c))
	if err != nil {
		return "", err
	}
	return s.signerOf(participant).sign(body, s.jku(participant))
}

// DuePayload is the JSON of a charge with a due date read at its location (CobVPayload of the API Pix), computed for a
// payment date.
type DuePayload struct {
	Revisao    int `json:"revisao"`
	Calendario struct {
		Criacao                string `json:"criacao"`
		Apresentacao           string `json:"apresentacao"`
		DataDeVencimento       string `json:"dataDeVencimento"`
		ValidadeAposVencimento int    `json:"validadeAposVencimento"`
	} `json:"calendario"`
	Devedor   person `json:"devedor"`
	Recebedor person `json:"recebedor"`
	Valor     struct {
		Original   string `json:"original"`
		Multa      string `json:"multa,omitempty"`
		Juros      string `json:"juros,omitempty"`
		Abatimento string `json:"abatimento,omitempty"`
		Desconto   string `json:"desconto,omitempty"`
		Final      string `json:"final"`
	} `json:"valor"`
	Chave              string `json:"chave"`
	TxID               string `json:"txid"`
	SolicitacaoPagador string `json:"solicitacaoPagador,omitempty"`
	Status             string `json:"status"`
}

type person struct {
	CPF  string `json:"cpf,omitempty"`
	CNPJ string `json:"cnpj,omitempty"`
	Nome string `json:"nome"`
}

func personOf(name, taxID string) person {
	if len(taxID) == 11 {
		return person{CPF: taxID, Nome: name}
	}
	return person{CNPJ: taxID, Nome: name}
}

// SignedDue returns the JWS of the cobv whose location token is given, computed for the payment date dpp (YYYY-MM-DD),
// as the API Pix's GET /cobv/{pixUrlAccessToken} does: without dpp, the due date while it has not passed and today after.
// ErrPaymentDate when dpp is not a date, is before today or after the last day the charge can be paid, or codMun is not
// a 7-digit IBGE code.
func (s *Service) SignedDue(ctx context.Context, participant, token, dpp, codMun string) (string, error) {
	c, err := s.store.ChargeByToken(ctx, token)
	if err != nil {
		return "", err
	}
	if c.Participant != participant || !c.Due() {
		return "", ErrNotFound
	}
	if codMun != "" && !municipality.MatchString(codMun) {
		return "", fmt.Errorf("%w: codMun %q", ErrPaymentDate, codMun)
	}
	today := Today(s.now())
	due, _ := ParseDate(c.DueDate)
	day := today
	switch {
	case dpp == "" && !today.After(due):
		day = due
	case dpp != "":
		if day, err = ParseDate(dpp); err != nil || day.Before(today) {
			return "", fmt.Errorf("%w: DPP %q", ErrPaymentDate, dpp)
		}
	}
	if day.After(c.LastPayableDay()) {
		return "", fmt.Errorf("%w: payable up to %s", ErrPaymentDate, FormatDate(c.LastPayableDay()))
	}
	acct, err := s.accounts.GetAccount(ctx, c.Participant, c.Account)
	if err != nil {
		return "", err
	}
	var p DuePayload
	p.Calendario.Criacao = c.CreatedAt.UTC().Format(time.RFC3339Nano)
	p.Calendario.Apresentacao = s.now().UTC().Format(time.RFC3339Nano)
	p.Calendario.DataDeVencimento, p.Calendario.ValidadeAposVencimento = c.DueDate, c.ValidityAfterDue
	p.Devedor, p.Recebedor = personOf(c.DebtorName, c.DebtorTaxID), personOf(acct.HolderName, acct.HolderTaxID)
	a := c.DueAmount(day)
	p.Valor.Original, p.Valor.Final = amount(a.Original), amount(a.Final)
	p.Valor.Multa, p.Valor.Juros, p.Valor.Abatimento, p.Valor.Desconto = nonZero(a.Fine), nonZero(a.Interest), nonZero(a.Rebate), nonZero(a.Discount)
	p.Chave, p.TxID, p.SolicitacaoPagador, p.Status = c.Key, c.TxID, c.PayerRequest, c.Status
	body, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	return s.signerOf(participant).sign(body, s.jku(participant))
}

func amount(cents int64) string { return fmt.Sprintf("%d.%02d", cents/100, cents%100) }

func nonZero(cents int64) string {
	if cents == 0 {
		return ""
	}
	return amount(cents)
}

// JWKS returns the public keys of the simulated bank, read by the payer through the header's jku.
func (s *Service) JWKS(participant string) ([]byte, error) {
	if !s.participants.Simulated(participant) {
		return nil, ErrNotFound
	}
	k := s.signerOf(participant)
	pub := k.key.PublicKey
	return json.Marshal(map[string]any{"keys": []map[string]string{{
		"kty": "RSA", "use": "sig", "alg": "RS256", "kid": k.kid,
		"n": b64(pub.N.Bytes()), "e": b64(big.NewInt(int64(pub.E)).Bytes()),
	}}})
}

type signer struct {
	key *rsa.PrivateKey
	kid string
	x5c []string
}

func (s *Service) signerOf(participant string) *signer {
	s.mu.Lock()
	defer s.mu.Unlock()
	if k, ok := s.keys[participant]; ok {
		return k
	}
	key, chain := s.identity(participant)
	if key == nil {
		var err error
		if key, err = rsa.GenerateKey(rand.Reader, 2048); err != nil {
			panic(err) // the system's randomness failed
		}
	}
	k := &signer{key: key, kid: participant + "-" + randomText(8)}
	for _, der := range chain {
		k.x5c = append(k.x5c, base64.StdEncoding.EncodeToString(der))
	}
	s.keys[participant] = k
	return k
}

// identity is the certificate, with its chain, a simulated bank signs with when there is one (PKI_MODE=on).
func (s *Service) identity(participant string) (*rsa.PrivateKey, [][]byte) {
	if s.certs == nil {
		return nil, nil
	}
	key, chain, err := s.certs(participant)
	if err != nil {
		return nil, nil // signed with a key no certificate vouches for, which a payer with PKI on refuses
	}
	return key, chain
}

// sign makes a JWS RS256 with kid and jku in the header, as the API Pix's example of a location shows, and the x5c of
// the Bacen's security manual when the bank has a certificate.
func (k *signer) sign(payload []byte, jku string) (string, error) {
	fields := map[string]any{"alg": "RS256", "typ": "JWS", "kid": k.kid, "jku": jku}
	if len(k.x5c) > 0 {
		fields["x5c"] = k.x5c
	}
	header, err := json.Marshal(fields)
	if err != nil {
		return "", err
	}
	input := b64(header) + "." + b64(payload)
	sum := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(nil, k.key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return input + "." + b64(sig), nil
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// BRCode is the dynamic QR code of c (Manual de Padrões para Iniciação do Pix 2.10.0, section 2.7.2).
func (s *Service) BRCode(c Charge) (string, error) {
	name := fold(c.Name)
	if len(name) > 25 {
		name = name[:25]
	}
	if name == "" {
		name = "RECEBEDOR"
	}
	loc := s.Location(c)
	if len(loc) > maxLocation {
		return "", fmt.Errorf("%w: location over %d characters: %s", ErrInvalid, maxLocation, loc)
	}
	var b strings.Builder
	field(&b, "00", "01")
	field(&b, "01", "12")
	field(&b, "26", tlv("00", "br.gov.bcb.pix")+tlv("25", loc))
	field(&b, "52", "0000")
	field(&b, "53", "986")
	field(&b, "58", "BR")
	field(&b, "59", name)
	field(&b, "60", "BRASILIA")
	field(&b, "62", tlv("05", "***"))
	b.WriteString("6304")
	return b.String() + crc16(b.String()), nil
}

func tlv(id, value string) string { return fmt.Sprintf("%s%02d%s", id, len(value), value) }

func field(b *strings.Builder, id, value string) { b.WriteString(tlv(id, value)) }

// crc16 is CRC-16/CCITT-FALSE in four uppercase hex digits.
func crc16(s string) string {
	crc := uint16(0xFFFF)
	for i := 0; i < len(s); i++ {
		crc ^= uint16(s[i]) << 8
		for range 8 {
			if crc&0x8000 != 0 {
				crc = crc<<1 ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return fmt.Sprintf("%04X", crc)
}

var accents = strings.NewReplacer(
	"á", "a", "à", "a", "â", "a", "ã", "a", "é", "e", "ê", "e", "í", "i", "ó", "o", "ô", "o", "õ", "o", "ú", "u", "ü", "u", "ç", "c",
	"Á", "A", "À", "A", "Â", "A", "Ã", "A", "É", "E", "Ê", "E", "Í", "I", "Ó", "O", "Ô", "O", "Õ", "O", "Ú", "U", "Ü", "U", "Ç", "C",
)

func fold(s string) string {
	s = accents.Replace(s)
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x20 && s[i] <= 0x7E {
			b.WriteByte(s[i])
		}
	}
	return b.String()
}
