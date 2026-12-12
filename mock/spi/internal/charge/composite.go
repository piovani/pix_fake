package charge

import (
	"fmt"
	"strings"
)

// What the simulated banks need to serve the composite QR codes of the Pix Automático (Manual de Padrões para Iniciação
// do Pix 2.10.0, section 2.8), whose recurrences package automatic keeps.

// RecurrenceLocation is where the payload of a recurrence is read, without the scheme.
func (s *Service) RecurrenceLocation(participant, token string) string {
	return s.host() + "/qr/v2/" + participant + "/rec/" + token
}

// NewToken makes the access token of a location.
func NewToken() string { return randomText(tokenLen) }

// SignPayload signs the payload of a location with the key of the simulated bank, as for its charges.
func (s *Service) SignPayload(participant string, payload []byte) (string, error) {
	return s.signerOf(participant).sign(payload, s.jku(participant))
}

// Composite is the content of a composite QR code: the recurrence's location with the payment of a charge's location,
// of a static key, or none.
type Composite struct {
	Name        string
	Location    string // of the charge
	Key         string
	AmountCents int64 // with a key
	RecLocation string
}

// BRCode writes the code.
func (c Composite) BRCode() (string, error) {
	name := fold(c.Name)
	if len(name) > 25 {
		name = name[:25]
	}
	if name == "" {
		name = "RECEBEDOR"
	}
	account := tlv("00", "br.gov.bcb.pix")
	switch {
	case c.Location != "":
		account += tlv("25", c.Location)
	case c.Key != "":
		account += tlv("01", c.Key)
	}
	if len(account) > 99 || len(c.RecLocation) > maxLocation {
		return "", fmt.Errorf("%w: does not fit in a composite QR code", ErrInvalid)
	}
	var b strings.Builder
	field(&b, "00", "01")
	if c.Location != "" {
		field(&b, "01", "12")
	}
	field(&b, "26", account)
	field(&b, "52", "0000")
	field(&b, "53", "986")
	if c.Key != "" && c.AmountCents > 0 {
		field(&b, "54", amount(c.AmountCents))
	}
	field(&b, "58", "BR")
	field(&b, "59", name)
	field(&b, "60", "BRASILIA")
	field(&b, "62", tlv("05", "***"))
	field(&b, "80", tlv("00", "br.gov.bcb.pix")+tlv("25", c.RecLocation))
	b.WriteString("6304")
	return b.String() + crc16(b.String()), nil
}
