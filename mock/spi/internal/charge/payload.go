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
		Original            string `json:"original"`
		ModalidadeAlteracao int    `json:"modalidadeAlteracao,omitempty"`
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
	p.Chave, p.TxID, p.SolicitacaoPagador, p.Status = c.Key, c.TxID, c.PayerRequest, c.Status
	return p
}

// Signed returns the JWS (compact serialization) of the charge whose location token is given.
func (s *Service) Signed(ctx context.Context, participant, token string) (string, error) {
	c, err := s.store.ChargeByToken(ctx, token)
	if err != nil {
		return "", err
	}
	if c.Participant != participant {
		return "", ErrNotFound
	}
	body, err := json.Marshal(s.payloadOf(c))
	if err != nil {
		return "", err
	}
	return s.signerOf(participant).sign(body, s.jku(participant))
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
}

func (s *Service) signerOf(participant string) *signer {
	s.mu.Lock()
	defer s.mu.Unlock()
	if k, ok := s.keys[participant]; ok {
		return k
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err) // the system's randomness failed
	}
	k := &signer{key: key, kid: participant + "-" + randomText(8)}
	s.keys[participant] = k
	return k
}

// sign makes a JWS RS256 with kid and jku in the header, as the API Pix's example of a location shows. There are no
// certificates in the mock, so no x5t.
func (k *signer) sign(payload []byte, jku string) (string, error) {
	header, err := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWS", "kid": k.kid, "jku": jku})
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
