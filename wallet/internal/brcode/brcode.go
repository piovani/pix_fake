// Package brcode reads and writes the BR Code of a Pix QR code (EMV QRCPS Merchant Presented Mode), as the Manual de
// Padrões para Iniciação do Pix 2.10.0 defines it (section 2). The same text is the "Pix Copia e Cola".
package brcode

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

var ErrInvalid = errors.New("brcode: invalid")

const (
	GUI = "br.gov.bcb.pix"

	MaxKey        = 77
	MaxURL        = 77
	MaxName       = 25
	MaxCity       = 15
	MaxStaticTxID = 25
	// what the chave, infoAdicional and fss share inside the merchant account template
	maxTemplate = 99

	noTxID = "***"
)

var (
	txIDPattern   = regexp.MustCompile(`^[a-zA-Z0-9]+$`)
	amountPattern = regexp.MustCompile(`^[0-9]{1,10}(\.[0-9]{1,2})?$`)
	ispbPattern   = regexp.MustCompile(`^[0-9]{8}$`)
)

// Code is a static QR code (Key set) or a dynamic one (URL set, the location of the charge's payload). A composite code
// (RecURL set, section 2.8) offers a recurrence of the Pix Automático, with either of those payments or with none.
type Code struct {
	Key  string
	Info string // infoAdicional, shown to the payer
	URL  string // without the protocol
	// RecURL is the location of the recurrence's payload, without the protocol.
	RecURL string
	// FSS is the ISPB of the withdrawal service facilitator: a static code that has one is of a Pix Saque (section 2.6.1).
	FSS string
	// 0 lets the payer type it. In a dynamic code the payload's amount prevails.
	AmountCents int64
	// The receiver's reconciliation id; empty is "***". In a dynamic code the payload's txid prevails.
	TxID string
	Name string
	City string
	MCC  string // "0000" when not informed
	// The code must not be paid twice (point of initiation 12).
	OneUse bool
}

func (c Code) Dynamic() bool { return c.URL != "" }

func (c Code) Composite() bool { return c.RecURL != "" }

// Name is the holder's name as the BR Code takes it. The cut can leave a space at its end, which TrimSpace drops.
func Name(s string) string {
	s = Fold(s)
	if len(s) > MaxName {
		s = s[:MaxName]
	}
	return strings.TrimSpace(s)
}

// Encode writes the payload. Name and city lose their accents, as the BR Code takes ASCII only.
func Encode(c Code) (string, error) {
	c.Name, c.City = Fold(c.Name), Fold(c.City)
	if c.MCC == "" {
		c.MCC = "0000"
	}
	if err := c.check(); err != nil {
		return "", err
	}

	var account strings.Builder
	field(&account, "00", GUI)
	if c.Dynamic() {
		field(&account, "25", c.URL)
	} else if c.Key != "" {
		field(&account, "01", c.Key)
		if c.Info != "" {
			field(&account, "02", c.Info)
		}
		if c.FSS != "" {
			field(&account, "03", c.FSS)
		}
	}
	if account.Len() > maxTemplate {
		return "", fmt.Errorf("%w: key, info and fss do not fit in %d characters", ErrInvalid, maxTemplate)
	}

	var b strings.Builder
	field(&b, "00", "01")
	if c.OneUse {
		field(&b, "01", "12")
	}
	field(&b, "26", account.String())
	field(&b, "52", c.MCC)
	field(&b, "53", "986")
	if c.AmountCents > 0 {
		field(&b, "54", fmt.Sprintf("%d.%02d", c.AmountCents/100, c.AmountCents%100))
	}
	field(&b, "58", "BR")
	field(&b, "59", c.Name)
	field(&b, "60", c.City)
	txID := c.TxID
	if txID == "" {
		txID = noTxID
	}
	var extra strings.Builder
	field(&extra, "05", txID)
	field(&b, "62", extra.String())
	if c.Composite() {
		var rec strings.Builder
		field(&rec, "00", GUI)
		field(&rec, "25", c.RecURL)
		field(&b, "80", rec.String())
	}
	b.WriteString("6304")
	return b.String() + crcOf(b.String()), nil
}

func (c Code) check() error {
	switch {
	case c.Dynamic() && (c.Key != "" || c.Info != "" || c.FSS != ""):
		return fmt.Errorf("%w: a dynamic code carries the URL only", ErrInvalid)
	case !c.Dynamic() && c.Key == "" && !c.Composite():
		return fmt.Errorf("%w: key or URL required", ErrInvalid)
	case c.Key == "" && (c.Info != "" || c.FSS != ""):
		return fmt.Errorf("%w: info and fss go with a key", ErrInvalid)
	case c.Composite() && c.FSS != "":
		return fmt.Errorf("%w: a composite code has no Pix Saque", ErrInvalid)
	case len(c.RecURL) > MaxURL || strings.Contains(c.RecURL, "://"):
		return fmt.Errorf("%w: recurrence URL without protocol, up to %d characters", ErrInvalid, MaxURL)
	case c.FSS != "" && !ispbPattern.MatchString(c.FSS):
		return fmt.Errorf("%w: fss is the ISPB of 8 digits", ErrInvalid)
	case len(c.Key) > MaxKey:
		return fmt.Errorf("%w: key over %d characters", ErrInvalid, MaxKey)
	case len(c.URL) > MaxURL || strings.Contains(c.URL, "://"):
		return fmt.Errorf("%w: URL without protocol, up to %d characters", ErrInvalid, MaxURL)
	case c.AmountCents < 0 || c.AmountCents > 999_999_999_999:
		return fmt.Errorf("%w: amount out of range", ErrInvalid)
	case c.TxID != "" && (len(c.TxID) > MaxStaticTxID || !txIDPattern.MatchString(c.TxID)):
		return fmt.Errorf("%w: txid has up to %d letters and digits", ErrInvalid, MaxStaticTxID)
	case c.Name == "" || len(c.Name) > MaxName:
		return fmt.Errorf("%w: name required, up to %d characters", ErrInvalid, MaxName)
	case c.City == "" || len(c.City) > MaxCity:
		return fmt.Errorf("%w: city required, up to %d characters", ErrInvalid, MaxCity)
	case len(c.MCC) != 4 || !digits(c.MCC):
		return fmt.Errorf("%w: MCC has 4 digits", ErrInvalid)
	}
	for _, s := range []string{c.Key, c.Info, c.URL, c.RecURL, c.Name, c.City} {
		if !printable(s) {
			return fmt.Errorf("%w: only printable ASCII", ErrInvalid)
		}
	}
	return nil
}

// Parse reads a payload.
func Parse(payload string) (Code, error) {
	payload = strings.TrimSpace(payload)
	if !printable(payload) {
		return Code{}, fmt.Errorf("%w: only printable ASCII", ErrInvalid)
	}
	n := len(payload)
	if n < 8 || payload[n-8:n-4] != "6304" {
		return Code{}, fmt.Errorf("%w: CRC must be the last field", ErrInvalid)
	}
	if want := crcOf(payload[:n-4]); !strings.EqualFold(payload[n-4:], want) {
		return Code{}, fmt.Errorf("%w: CRC does not match", ErrInvalid)
	}
	fields, err := tlv(payload[:n-8])
	if err != nil {
		return Code{}, err
	}
	if len(fields) == 0 || fields[0].id != "00" || fields[0].value != "01" {
		return Code{}, fmt.Errorf("%w: must start with payload format 01", ErrInvalid)
	}

	var c Code
	pix := false
	seen := map[string]bool{}
	for _, f := range fields[1:] {
		if seen[f.id] {
			return Code{}, fmt.Errorf("%w: field %s repeated", ErrInvalid, f.id)
		}
		seen[f.id] = true
		id, _ := strconv.Atoi(f.id)
		switch {
		case f.id == "01":
			if f.value != "11" && f.value != "12" {
				return Code{}, fmt.Errorf("%w: point of initiation must be 11 or 12", ErrInvalid)
			}
			c.OneUse = f.value == "12"
		case id >= 26 && id <= 51:
			ok, err := c.account(f.value)
			if err != nil {
				return Code{}, err
			}
			if ok && pix {
				return Code{}, fmt.Errorf("%w: two Pix templates", ErrInvalid)
			}
			pix = pix || ok
		case id >= 80 && id <= 99:
			if err := c.recurrence(f.value); err != nil {
				return Code{}, err
			}
		case f.id == "52":
			c.MCC = f.value
		case f.id == "53":
			if f.value != "986" {
				return Code{}, fmt.Errorf("%w: currency must be 986", ErrInvalid)
			}
		case f.id == "54":
			if c.AmountCents, err = parseAmount(f.value); err != nil {
				return Code{}, err
			}
		case f.id == "58":
			if f.value != "BR" {
				return Code{}, fmt.Errorf("%w: country must be BR", ErrInvalid)
			}
		case f.id == "59":
			c.Name = f.value
		case f.id == "60":
			c.City = f.value
		case f.id == "62":
			if err := c.additional(f.value); err != nil {
				return Code{}, err
			}
		}
	}
	switch {
	case !pix:
		return Code{}, fmt.Errorf("%w: no Pix template (%s)", ErrInvalid, GUI)
	case !seen["52"] || !seen["53"] || !seen["58"] || c.Name == "" || c.City == "":
		return Code{}, fmt.Errorf("%w: MCC, currency, country, name and city are required", ErrInvalid)
	}
	// what Encode would refuse is not a code Parse may accept
	if err := c.check(); err != nil {
		return Code{}, err
	}
	return c, nil
}

// account reads a merchant account template; it is not Pix's when its GUI is another.
func (c *Code) account(v string) (bool, error) {
	sub, err := tlv(v)
	if err != nil {
		return false, err
	}
	if len(sub) == 0 || sub[0].id != "00" || !strings.EqualFold(sub[0].value, GUI) {
		return false, nil
	}
	for _, f := range sub[1:] {
		switch f.id {
		case "01":
			c.Key = f.value
		case "02":
			c.Info = f.value
		case "03":
			c.FSS = f.value
		case "25":
			c.URL = f.value
		}
	}
	// neither is a composite code that only offers a recurrence: check refuses it otherwise
	switch {
	case c.Key != "" && c.URL != "":
		return false, fmt.Errorf("%w: Pix template with both key and URL", ErrInvalid)
	case len(c.Key) > MaxKey || len(c.URL) > MaxURL:
		return false, fmt.Errorf("%w: key or URL too long", ErrInvalid)
	case strings.Contains(c.URL, "://"):
		return false, fmt.Errorf("%w: URL must come without protocol", ErrInvalid)
	}
	return true, nil
}

// recurrence reads an unreserved template; one of another GUI is not read.
func (c *Code) recurrence(v string) error {
	sub, err := tlv(v)
	if err != nil || len(sub) == 0 || sub[0].id != "00" || !strings.EqualFold(sub[0].value, GUI) {
		return nil
	}
	url := ""
	for _, f := range sub[1:] {
		if f.id == "25" {
			url = f.value
		}
	}
	switch {
	case url == "":
		return fmt.Errorf("%w: recurrence template without URL", ErrInvalid)
	case c.RecURL != "":
		return fmt.Errorf("%w: two recurrence templates", ErrInvalid)
	}
	c.RecURL = url
	return nil
}

func (c *Code) additional(v string) error {
	sub, err := tlv(v)
	if err != nil {
		return err
	}
	for _, f := range sub {
		if f.id != "05" || f.value == noTxID {
			continue
		}
		if !txIDPattern.MatchString(f.value) {
			return fmt.Errorf("%w: txid has letters and digits only", ErrInvalid)
		}
		c.TxID = f.value
	}
	return nil
}

type tlvField struct{ id, value string }

func tlv(s string) ([]tlvField, error) {
	var out []tlvField
	for len(s) > 0 {
		if len(s) < 4 || !digits(s[:4]) {
			return nil, fmt.Errorf("%w: malformed field", ErrInvalid)
		}
		n, _ := strconv.Atoi(s[2:4])
		if n == 0 || len(s) < 4+n {
			return nil, fmt.Errorf("%w: field %s is shorter than its length", ErrInvalid, s[:2])
		}
		out = append(out, tlvField{s[:2], s[4 : 4+n]})
		s = s[4+n:]
	}
	return out, nil
}

func field(b *strings.Builder, id, value string) {
	fmt.Fprintf(b, "%s%02d%s", id, len(value), value)
}

func parseAmount(s string) (int64, error) {
	if !amountPattern.MatchString(s) {
		return 0, fmt.Errorf("%w: amount %q", ErrInvalid, s)
	}
	whole, frac, _ := strings.Cut(s, ".")
	frac = (frac + "00")[:2]
	cents, err := strconv.ParseInt(whole+frac, 10, 64)
	if err != nil || cents == 0 {
		return 0, fmt.Errorf("%w: amount %q", ErrInvalid, s)
	}
	return cents, nil
}

// crcOf is CRC-16/CCITT-FALSE (polynomial 0x1021, initial 0xFFFF) in four uppercase hex digits.
func crcOf(s string) string {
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

func digits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func printable(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7E {
			return false
		}
	}
	return true
}

var accents = strings.NewReplacer(
	"á", "a", "à", "a", "â", "a", "ã", "a", "ä", "a", "é", "e", "è", "e", "ê", "e", "ë", "e",
	"í", "i", "ì", "i", "î", "i", "ï", "i", "ó", "o", "ò", "o", "ô", "o", "õ", "o", "ö", "o",
	"ú", "u", "ù", "u", "û", "u", "ü", "u", "ç", "c", "ñ", "n",
	"Á", "A", "À", "A", "Â", "A", "Ã", "A", "Ä", "A", "É", "E", "È", "E", "Ê", "E", "Ë", "E",
	"Í", "I", "Ì", "I", "Î", "I", "Ï", "I", "Ó", "O", "Ò", "O", "Ô", "O", "Õ", "O", "Ö", "O",
	"Ú", "U", "Ù", "U", "Û", "U", "Ü", "U", "Ç", "C", "Ñ", "N",
)

// Fold drops the accents of Portuguese text and any other character outside printable ASCII.
func Fold(s string) string {
	s = accents.Replace(s)
	if printable(s) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if r < utf8.RuneSelf && printable(string(r)) {
			b.WriteRune(r)
		}
	}
	return b.String()
}
