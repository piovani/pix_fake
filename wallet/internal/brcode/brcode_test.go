package brcode

import (
	"errors"
	"strings"
	"testing"
)

// The examples of the Manual de Padrões para Iniciação do Pix 2.10.0, sections 2.6.3 and 2.7.2.
const (
	manualStatic  = "00020126580014br.gov.bcb.pix0136123e4567-e12b-12d1-a456-4266554400005204000053039865802BR5913Fulano de Tal6008BRASILIA62070503***63041D3D"
	manualDynamic = "00020101021226700014br.gov.bcb.pix2548pix.example.com/8b3da2f39a4140d1a91abd93113bd4415204000053039865802BR5913Fulano de Tal6008BRASILIA62070503***630464E4"
)

func TestManualExamples(t *testing.T) {
	static := Code{Key: "123e4567-e12b-12d1-a456-426655440000", Name: "Fulano de Tal", City: "BRASILIA"}
	if got, err := Encode(static); err != nil || got != manualStatic {
		t.Fatalf("Encode(static) = %q, %v", got, err)
	}
	dynamic := Code{URL: "pix.example.com/8b3da2f39a4140d1a91abd93113bd441", Name: "Fulano de Tal", City: "BRASILIA", OneUse: true}
	if got, err := Encode(dynamic); err != nil || got != manualDynamic {
		t.Fatalf("Encode(dynamic) = %q, %v", got, err)
	}

	c, err := Parse(manualStatic)
	static.MCC = "0000"
	if err != nil || c != static || c.Dynamic() {
		t.Fatalf("Parse(static) = %+v, %v", c, err)
	}
	c, err = Parse(manualDynamic)
	dynamic.MCC = "0000"
	if err != nil || c != dynamic || !c.Dynamic() {
		t.Fatalf("Parse(dynamic) = %+v, %v", c, err)
	}
}

func TestRoundTrip(t *testing.T) {
	in := Code{Key: "+5561912345678", Info: "Pedido 42", AmountCents: 12345, TxID: "pedido42", Name: "João Conceição", City: "São Paulo", MCC: "5812"}
	s, err := Encode(in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s, "5406123.45") || !strings.Contains(s, "5914Joao Conceicao") || !strings.Contains(s, "6009Sao Paulo") {
		t.Fatalf("payload = %s", s)
	}
	out, err := Parse(" " + strings.ToLower(s[:len(s)-4]) + s[len(s)-4:] + "\n")
	if err == nil {
		t.Fatalf("a payload changed in case must fail the CRC: %+v", out)
	}
	out, err = Parse(s + "\n")
	in.Name, in.City = "Joao Conceicao", "Sao Paulo"
	if err != nil || out != in {
		t.Fatalf("Parse = %+v, %v; want %+v", out, err, in)
	}
}

func TestEncodeInvalid(t *testing.T) {
	ok := Code{Key: "k@example.com", Name: "Ana", City: "Recife"}
	tests := map[string]func(*Code){
		"no key":            func(c *Code) { c.Key = "" },
		"key and URL":       func(c *Code) { c.URL = "pix.example.com/x" },
		"long key":          func(c *Code) { c.Key = strings.Repeat("k", 78) },
		"URL with protocol": func(c *Code) { c.Key, c.URL = "", "https://pix.example.com/x" },
		"negative amount":   func(c *Code) { c.AmountCents = -1 },
		"long txid":         func(c *Code) { c.TxID = strings.Repeat("a", 26) },
		"txid with symbol":  func(c *Code) { c.TxID = "pedido-42" },
		"no name":           func(c *Code) { c.Name = "" },
		"long name":         func(c *Code) { c.Name = strings.Repeat("n", 26) },
		"long city":         func(c *Code) { c.City = strings.Repeat("c", 16) },
		"bad MCC":           func(c *Code) { c.MCC = "58" },
		"template overflow": func(c *Code) { c.Key, c.Info = strings.Repeat("k", 70), strings.Repeat("i", 20) },
		"control character": func(c *Code) { c.Info = "a\tb" },
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			c := ok
			mutate(&c)
			if _, err := Encode(c); !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v; want ErrInvalid", err)
			}
		})
	}
}

// withCRC replaces the CRC of a payload built by hand.
func withCRC(body string) string { return body + "6304" + crcOf(body+"6304") }

func TestParseInvalid(t *testing.T) {
	head := "000201"
	pixKey := "26330014br.gov.bcb.pix0111123456789005204000053039865802BR5903Ana6006Recife"
	tests := map[string]struct {
		payload string
		want    error
	}{
		"empty":               {"", ErrInvalid},
		"bad CRC":             {manualStatic[:len(manualStatic)-1] + "E", ErrInvalid},
		"no CRC":              {manualStatic[:len(manualStatic)-8], ErrInvalid},
		"non ASCII":           {withCRC(head + "5903Ané"), ErrInvalid},
		"wrong format":        {withCRC("000202" + pixKey), ErrInvalid},
		"truncated field":     {withCRC(head + "5910Ana"), ErrInvalid},
		"zero length":         {withCRC(head + "5900"), ErrInvalid},
		"no Pix template":     {withCRC(head + "26180014br.gov.bcb.xyz5204000053039865802BR5903Ana6006Recife"), ErrInvalid},
		"other template only": {withCRC(head + "27080004abcd5204000053039865802BR5903Ana6006Recife"), ErrInvalid},
		"currency":            {withCRC(head + strings.Replace(pixKey, "5303986", "5303840", 1)), ErrInvalid},
		"country":             {withCRC(head + strings.Replace(pixKey, "5802BR", "5802US", 1)), ErrInvalid},
		"no city":             {withCRC(head + strings.TrimSuffix(pixKey, "6006Recife")), ErrInvalid},
		"repeated field":      {withCRC(head + pixKey + "5903Bia"), ErrInvalid},
		"point of initiation": {withCRC(head + "010213" + pixKey), ErrInvalid},
		"zero amount":         {withCRC(head + pixKey + "54040.00"), ErrInvalid},
		"bad amount":          {withCRC(head + pixKey + "54031,0"), ErrInvalid},
		"txid with symbol":    {withCRC(head + pixKey + "62090505a-b-c"), ErrInvalid},
		"long static txid":    {withCRC(head + pixKey + "62300526" + strings.Repeat("a", 26)), ErrInvalid},
		"key and URL":         {withCRC(head + "26540014br.gov.bcb.pix0111123456789002517pix.example.com/x" + pixKey[37:]), ErrInvalid},
		"two Pix templates":   {withCRC(head + "27" + pixKey[2:37] + pixKey), ErrInvalid},
		"URL with protocol":   {withCRC(head + "26430014br.gov.bcb.pix2521https://example.com/x" + pixKey[37:]), ErrInvalid},
		"short fss":           {withCRC(head + "26440014br.gov.bcb.pix01111234567890003079999999" + pixKey[37:]), ErrInvalid},
		"URL and fss":         {withCRC(head + "26500014br.gov.bcb.pix2516example.com/cobx0308999999995204000053039865802BR5903Ana6006Recife"), ErrInvalid},
		"recurrence no URL":   {withCRC(head + pixKey + "80180014br.gov.bcb.pix"), ErrInvalid},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			c, err := Parse(tt.payload)
			if !errors.Is(err, tt.want) {
				t.Fatalf("Parse = %+v, %v; want %v", c, err, tt.want)
			}
		})
	}
	if c, err := Parse(withCRC(head + pixKey + "62090505abc12")); err != nil || c.TxID != "abc12" || c.Key != "12345678900" {
		t.Fatalf("valid hand-made payload: %+v, %v", c, err)
	}
	if c, err := Parse(withCRC(head + "27080004abcd" + pixKey)); err != nil || c.Key != "12345678900" {
		t.Fatalf("another arrangement's template is skipped: %+v, %v", c, err)
	}
}

func TestFold(t *testing.T) {
	if got := Fold("Açaí da Conceição — Ñandú ✓"); got != "Acai da Conceicao  Nandu " {
		t.Fatalf("Fold = %q", got)
	}
}

func TestName(t *testing.T) {
	cases := map[string]string{
		"Ana Souza de Albuquerque Cavalcanti": "Ana Souza de Albuquerque",
		"João da Conceição":                   "Joao da Conceicao",
		"Ana":                                 "Ana",
		"":                                    "",
	}
	for in, want := range cases {
		if got := Name(in); got != want {
			t.Errorf("Name(%q) = %q, want %q", in, got, want)
		}
	}
}

// A static code with the facilitator (fss) is of a Pix Saque (section 2.6.1).
func TestWithdrawalFacilitator(t *testing.T) {
	in := Code{Key: "12345678900", Info: "Saque", FSS: "99999999", AmountCents: 5000, Name: "Ana", City: "Recife", MCC: "0000"}
	s, err := Encode(in)
	if err != nil || !strings.Contains(s, "0205Saque030899999999") {
		t.Fatalf("Encode = %q, %v", s, err)
	}
	if got, err := Parse(s); err != nil || got != in {
		t.Fatalf("Parse = %+v, %v", got, err)
	}
	in.FSS = "123"
	if _, err := Encode(in); !errors.Is(err, ErrInvalid) {
		t.Fatalf("short fss: %v", err)
	}
	in.FSS, in.Info = "99999999", strings.Repeat("a", 60) // alone it fits, not beside the fss
	if _, err := Encode(in); !errors.Is(err, ErrInvalid) {
		t.Fatalf("over the template: %v", err)
	}
}

// The three examples of composite QR codes of the manual (section 2.8.5), CRC included.
func TestComposite(t *testing.T) {
	const rec = "pix.example.com/rec/2353c790eefb11eaadc10242ac120002"
	tail := "5802BR5913Fulano de Tal6008BRASILIA62070503***80740014br.gov.bcb.pix2552" + rec
	for payload, want := range map[string]Code{
		"00020126180014br.gov.bcb.pix520400005303986" + tail + "6304F2DA": {RecURL: rec},
		"00020126580014br.gov.bcb.pix0136123e4567-e12b-12d1-a456-426655440000520400005303986" + "5406100.50" + tail + "63042875": {
			Key: "123e4567-e12b-12d1-a456-426655440000", AmountCents: 10050, RecURL: rec},
		"00020101021226700014br.gov.bcb.pix2548pix.example.com/8b3da2f39a4140d1a91abd93113bd441520400005303986" + tail + "6304FB42": {
			URL: "pix.example.com/8b3da2f39a4140d1a91abd93113bd441", RecURL: rec, OneUse: true},
	} {
		want.Name, want.City, want.MCC = "Fulano de Tal", "BRASILIA", "0000"
		got, err := Parse(payload)
		if err != nil || got != want {
			t.Errorf("Parse(%s) = %+v, %v; want %+v", payload, got, err, want)
			continue
		}
		if again, err := Encode(got); err != nil || again != payload {
			t.Errorf("Encode = %s, %v; want %s", again, err, payload)
		}
	}
}
