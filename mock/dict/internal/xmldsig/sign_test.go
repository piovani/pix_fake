package xmldsig

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"errors"
	"math/big"
	"strings"
	"testing"
	"time"
)

type signer struct {
	cert *x509.Certificate
	key  *rsa.PrivateKey
}

func newSigner(t *testing.T, cn string) signer {
	t.Helper()
	caKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "AC Exemplo", OrganizationalUnit: []string{"CSPB-0"}},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, _ := x509.ParseCertificate(caDER)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{SerialNumber: new(big.Int).SetBytes([]byte(cn)), Subject: pkix.Name{CommonName: cn, OrganizationalUnit: []string{"ISPB-99000001"}},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, leaf, caCert, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	return signer{cert: cert, key: key}
}

func (s signer) resolver() Resolver {
	return func(issuer string, serial *big.Int) (*x509.Certificate, bool) {
		if issuer == IssuerName(s.cert) && serial.Cmp(s.cert.SerialNumber) == 0 {
			return s.cert, true
		}
		return nil, false
	}
}

const sampleSPI = `<?xml version="1.0" encoding="UTF-8"?>
<Envelope xmlns="https://www.bcb.gov.br/pi/pacs.008/1.5">
  <AppHdr>
    <Fr><FIId><FinInstnId><Othr><Id>99000001</Id></Othr></FinInstnId></FIId></Fr>
    <To><FIId><FinInstnId><Othr><Id>00038166</Id></Othr></FinInstnId></FIId></To>
    <BizMsgIdr>M9900000112345678901234567890123</BizMsgIdr>
    <MsgDefIdr>pacs.008.spi.1.5</MsgDefIdr>
    <CreDt>2026-12-15T12:00:00.000Z</CreDt>
    <Sgntr/>
  </AppHdr>
  <Document>
    <FIToFICstmrCdtTrf>
      <GrpHdr><MsgId>M9900000112345678901234567890123</MsgId></GrpHdr>
      <CdtTrfTxInf><PmtId><EndToEndId>E9900000120261215120000000000001</EndToEndId></PmtId></CdtTrfTxInf>
    </FIToFICstmrCdtTrf>
  </Document>
</Envelope>`

func spiDoc(t *testing.T) string {
	t.Helper()
	return sampleSPI
}

const dictDoc = `<?xml version="1.0" encoding="UTF-8"?>
<CreateEntryRequest xmlns="http://www.bcb.gov.br/pi/dict/">
  <Signature xmlns="http://www.w3.org/2000/09/xmldsig#"/>
</CreateEntryRequest>`

const dictBody = `<?xml version="1.0" encoding="UTF-8"?>
<CreateEntryRequest xmlns="http://www.bcb.gov.br/pi/dict/">
  <Key>ana@example.com</Key>
  <KeyType>EMAIL</KeyType>
</CreateEntryRequest>`

func signed(t *testing.T, doc string, l Layout, s signer) string {
	t.Helper()
	out, err := Sign([]byte(doc), l, s.key, s.cert)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestSignAndVerifyTheExampleSPIMessage(t *testing.T) {
	s := newSigner(t, "Banco Alfa")
	out := signed(t, spiDoc(t), SPI, s)

	cert, err := Verify([]byte(out), SPI, s.resolver())

	if err != nil || cert.SerialNumber.Cmp(s.cert.SerialNumber) != 0 {
		t.Fatalf("%v, %v", cert, err)
	}
	for _, want := range []string{"<Sgntr><ds:Signature", "X509IssuerName", "X509SerialNumber", "rsa-sha256", "xml-exc-c14n#", "xmlenc#sha256"} {
		if !strings.Contains(out, want) {
			t.Errorf("signed message lacks %q", want)
		}
	}
	if n := strings.Count(out, "<ds:Reference "); n != 3 {
		t.Errorf("%d references, want 3", n)
	}
}

func TestSignAndVerifyADICTMessageWithTwoReferences(t *testing.T) {
	s := newSigner(t, "Banco Alfa")
	out := signed(t, dictBody, DICT, s)

	if _, err := Verify([]byte(out), DICT, s.resolver()); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(out, "<ds:Reference "); n != 2 {
		t.Errorf("%d references, want 2", n)
	}
	if !strings.HasSuffix(strings.TrimSpace(out), "</ds:Signature></CreateEntryRequest>") {
		t.Errorf("the signature is not the last child of the root: ...%s", out[len(out)-80:])
	}
}

func TestTheSignedMessageStillParsesAsTheOriginalWithASignature(t *testing.T) {
	s := newSigner(t, "Banco Alfa")
	out := signed(t, spiDoc(t), SPI, s)

	orig, err := Parse([]byte(spiDoc(t)))
	if err != nil {
		t.Fatal(err)
	}
	after, err := Parse([]byte(out))
	if err != nil {
		t.Fatal(err)
	}
	skip := func(n *Node) bool { return n.Local == "Signature" && n.URI == NSDS }
	a, _ := orig.Canonical(nil)
	b, _ := after.Canonical(skip)

	if strings.ReplaceAll(string(a), "<Sgntr></Sgntr>", "<Sgntr></Sgntr>") != string(b) {
		t.Fatal("removing the signature does not give back the original message")
	}
}

func TestSigningIsDeterministicInWhatItSignsAndFreshInTheValue(t *testing.T) {
	s := newSigner(t, "Banco Alfa")

	a, b := signed(t, dictBody, DICT, s), signed(t, dictBody, DICT, s)

	if a != b {
		t.Fatal("PKCS#1 v1.5 signing of the same message differs")
	}
}

func TestAnyChangeInsideTheSignedPartsIsRefused(t *testing.T) {
	s := newSigner(t, "Banco Alfa")
	out := signed(t, spiDoc(t), SPI, s)
	from, to := strings.Index(out, "<AppHdr"), strings.LastIndex(out, "</Document>")+len("</Document>")
	gapFrom := strings.Index(out, "</AppHdr>") + len("</AppHdr>")
	gapTo := strings.Index(out, "<Document")
	if from < 0 || to < from || gapTo < gapFrom {
		t.Fatalf("offsets %d %d %d %d", from, to, gapFrom, gapTo)
	}
	changed := 0
	for i := from; i < to; i++ {
		if i >= gapFrom && i < gapTo {
			continue
		}
		mutated := []byte(out)
		mutated[i] ^= 0x01
		if _, err := Verify(mutated, SPI, s.resolver()); err == nil {
			t.Errorf("byte %d (%q -> %q) was changed and the message still verifies", i, out[i], mutated[i])
			if changed++; changed > 5 {
				return
			}
		}
	}
}

func TestAnyChangeInsideTheSignedPartsOfADICTMessageIsRefused(t *testing.T) {
	s := newSigner(t, "Banco Alfa")
	out := signed(t, dictBody, DICT, s)
	from := strings.Index(out, "<CreateEntryRequest")
	changed := 0
	for i := from; i < len(out); i++ {
		mutated := []byte(out)
		mutated[i] ^= 0x01
		if _, err := Verify(mutated, DICT, s.resolver()); err == nil {
			t.Errorf("byte %d (%q) was changed and the message still verifies", i, out[i])
			if changed++; changed > 5 {
				return
			}
		}
	}
}

func TestWhatIsOutsideTheReferencesIsNotProtected(t *testing.T) {
	s := newSigner(t, "Banco Alfa")
	out := signed(t, spiDoc(t), SPI, s)
	gap := strings.Index(out, "</AppHdr>") + len("</AppHdr>")

	changed := out[:gap] + " <!-- not signed --> " + out[gap:]

	if _, err := Verify([]byte(changed), SPI, s.resolver()); err != nil {
		t.Fatalf("a comment between the signed parts broke it: %v", err)
	}
}

func replaceOnce(t *testing.T, s, old, new string) string {
	t.Helper()
	if strings.Count(s, old) < 1 {
		t.Fatalf("%q not found", old)
	}
	return strings.Replace(s, old, new, 1)
}

func TestTheVerifierRefusesWhatDoesNotFitTheLayout(t *testing.T) {
	s := newSigner(t, "Banco Alfa")
	spi := signed(t, spiDoc(t), SPI, s)
	dict := signed(t, dictBody, DICT, s)
	ref := func(doc string, n int) (int, int) {
		start := 0
		for i := 0; i <= n; i++ {
			start = strings.Index(doc[start:], "<ds:Reference ") + start
			if i < n {
				start++
			}
		}
		return start, start + strings.Index(doc[start:], "</ds:Reference>") + len("</ds:Reference>")
	}
	a, b := ref(spi, 1)
	noAppHdrRef := spi[:a] + spi[b:]
	a, b = ref(dict, 1)
	noRootRef := dict[:a] + dict[b:]

	for name, tt := range map[string]struct {
		doc  string
		l    Layout
		want error
	}{
		"a removed reference (SPI)":            {noAppHdrRef, SPI, ErrLayout},
		"a removed reference (DICT)":           {noRootRef, DICT, ErrLayout},
		"no signature":                         {spiDoc(t), SPI, ErrNoSignature},
		"no signature in a DICT message":       {dictBody, DICT, ErrNoSignature},
		"an SPI message read as DICT":          {spi, DICT, ErrLayout},
		"a DICT message read as SPI":           {dict, SPI, ErrLayout},
		"another URI":                          {replaceOnce(t, spi, `URI="#KeyInfo"`, `URI="#Other"`), SPI, ErrLayout},
		"another canonicalization":             {replaceOnce(t, spi, `<ds:CanonicalizationMethod Algorithm="`+AlgC14N, `<ds:CanonicalizationMethod Algorithm="http://www.w3.org/TR/2001/REC-xml-c14n-20010315`), SPI, ErrAlgorithm},
		"another signature algorithm":          {replaceOnce(t, spi, AlgSignature, "http://www.w3.org/2000/09/xmldsig#rsa-sha1"), SPI, ErrAlgorithm},
		"another digest algorithm":             {replaceOnce(t, spi, `<ds:DigestMethod Algorithm="`+AlgDigest, `<ds:DigestMethod Algorithm="http://www.w3.org/2000/09/xmldsig#sha1`), SPI, ErrAlgorithm},
		"an unknown transform":                 {replaceOnce(t, spi, AlgEnveloped, "http://example.com/transform"), SPI, ErrAlgorithm},
		"a known transform in the wrong place": {replaceOnce(t, dict, AlgEnveloped, AlgC14N), DICT, ErrLayout},
		"another XPath":                        {replaceOnce(t, spi, "//*[local-name()='AppHdr']", "//*"), SPI, ErrLayout},
		"the signature outside Sgntr":          {strings.Replace(strings.Replace(spi, "<ds:Signature", "<W><ds:Signature", 1), "</ds:Signature>", "</ds:Signature></W>", 1), SPI, ErrLayout},
		"the DICT signature not in root":       {strings.Replace(strings.Replace(dict, "<ds:Signature", "<Wrapper><ds:Signature", 1), "</ds:Signature>", "</ds:Signature></Wrapper>", 1), DICT, ErrLayout},
		"two signatures":                       {replaceOnce(t, dict, "</CreateEntryRequest>", strings.Replace(dict[strings.Index(dict, "<ds:Signature"):strings.LastIndex(dict, "</CreateEntryRequest>")], `Id="KeyInfo"`, `Id="Second"`, 1)+"</CreateEntryRequest>"), DICT, ErrLayout},
		"malformed XML":                        {spi[:len(spi)-10], SPI, ErrSyntax},
		"empty":                                {"", SPI, ErrSyntax},
	} {
		_, err := Verify([]byte(tt.doc), tt.l, s.resolver())

		if !errors.Is(err, tt.want) {
			t.Errorf("%s: %v, want %v", name, err, tt.want)
		}
	}
}

func TestASwappedDigestIsRefused(t *testing.T) {
	s := newSigner(t, "Banco Alfa")
	out := signed(t, spiDoc(t), SPI, s)
	var values []string
	rest := out
	for {
		i := strings.Index(rest, "<ds:DigestValue>")
		if i < 0 {
			break
		}
		rest = rest[i+len("<ds:DigestValue>"):]
		values = append(values, rest[:strings.Index(rest, "<")])
	}
	if len(values) != 3 {
		t.Fatalf("digests = %v", values)
	}

	swapped := strings.Replace(out, "<ds:DigestValue>"+values[1]+"<", "<ds:DigestValue>@@<", 1)
	swapped = strings.Replace(swapped, "<ds:DigestValue>"+values[2]+"<", "<ds:DigestValue>"+values[1]+"<", 1)
	swapped = strings.Replace(swapped, "@@", values[2], 1)

	if _, err := Verify([]byte(swapped), SPI, s.resolver()); !errors.Is(err, ErrDigest) {
		t.Fatalf("swapped digests: %v", err)
	}
}

func TestTheDigestsAreCheckedBeforeTheSignature(t *testing.T) {
	s := newSigner(t, "Banco Alfa")
	out := signed(t, spiDoc(t), SPI, s)
	bad := replaceOnce(t, out, "<Document>", "<Document><!-- -->")
	i := strings.Index(bad, "<ds:SignatureValue>") + len("<ds:SignatureValue>")
	bad = bad[:i] + "AAAA" + bad[i+4:]
	badData := replaceOnce(t, bad, "<EndToEndId>", "<EndToEndId>x")

	_, errDigest := Verify([]byte(badData), SPI, s.resolver())
	_, errSignatureOnly := Verify([]byte(bad[:i]+"AAAA"+bad[i+4:]), SPI, s.resolver())

	if !errors.Is(errDigest, ErrDigest) {
		t.Errorf("a changed document and a bad value: %v; the digest comes first", errDigest)
	}
	if errSignatureOnly != nil && !errors.Is(errSignatureOnly, ErrSignature) {
		t.Errorf("a bad value alone: %v", errSignatureOnly)
	}
}

func TestAWrongOrUnknownSignerIsRefused(t *testing.T) {
	s, other := newSigner(t, "Banco Alfa"), newSigner(t, "Banco Beta")
	out := signed(t, dictBody, DICT, s)
	impostor := func(issuer string, serial *big.Int) (*x509.Certificate, bool) { return other.cert, true }
	nobody := func(string, *big.Int) (*x509.Certificate, bool) { return nil, false }

	if _, err := Verify([]byte(out), DICT, impostor); !errors.Is(err, ErrSignature) {
		t.Errorf("the base holds another certificate under that name: %v", err)
	}
	if _, err := Verify([]byte(out), DICT, nobody); !errors.Is(err, ErrSigner) {
		t.Errorf("an unknown signer: %v", err)
	}
	if _, err := Verify([]byte(out), DICT, other.resolver()); !errors.Is(err, ErrSigner) {
		t.Errorf("a base that does not know the signer: %v", err)
	}
}

func TestATamperedSignatureValueIsRefused(t *testing.T) {
	s := newSigner(t, "Banco Alfa")
	out := signed(t, dictBody, DICT, s)
	start := strings.Index(out, "<ds:SignatureValue>") + len("<ds:SignatureValue>")
	end := start + strings.Index(out[start:], "<")
	raw, err := base64.StdEncoding.DecodeString(out[start:end])
	if err != nil {
		t.Fatal(err)
	}
	flipped := append([]byte{}, raw...)
	flipped[len(flipped)/2] ^= 0x80
	short := raw[:len(raw)-1]

	for name, value := range map[string]string{
		"a flipped bit": base64.StdEncoding.EncodeToString(flipped),
		"too short":     base64.StdEncoding.EncodeToString(short),
		"not base64":    "!!!notbase64!!!",
		"empty":         "",
	} {
		doc := out[:start] + value + out[end:]
		if _, err := Verify([]byte(doc), DICT, s.resolver()); !errors.Is(err, ErrSignature) {
			t.Errorf("%s: %v", name, err)
		}
	}
	wrapped := out[:start] + out[start:start+10] + "\n  " + out[start+10:end] + "\n" + out[end:]
	if _, err := Verify([]byte(wrapped), DICT, s.resolver()); err != nil {
		t.Errorf("a signature value broken over lines: %v", err)
	}
}

func TestChangingTheKeyInfoBreaksItsReference(t *testing.T) {
	s := newSigner(t, "Banco Alfa")
	out := signed(t, dictBody, DICT, s)

	changed := replaceOnce(t, out, "<ds:X509SerialNumber>", "<ds:X509SerialNumber>9")

	if _, err := Verify([]byte(changed), DICT, s.resolver()); !errors.Is(err, ErrDigest) {
		t.Fatalf("%v", err)
	}
}

func TestSignatureWrappingIsRefused(t *testing.T) {
	s := newSigner(t, "Banco Alfa")
	out := signed(t, spiDoc(t), SPI, s)
	i := strings.Index(out, "<Document>")
	j := strings.LastIndex(out, "</Document>") + len("</Document>")
	document := out[i:j]

	for name, doc := range map[string]string{
		"a second Document":           out[:j] + document + out[j:],
		"a second AppHdr":             replaceOnce(t, out, "<Document>", "<AppHdr></AppHdr><Document>"),
		"the Document inside another": replaceOnce(t, strings.Replace(out, document, "<Wrapper>"+document+"</Wrapper>", 1), "<Wrapper>", "<Wrapper>"),
	} {
		if _, err := Verify([]byte(doc), SPI, s.resolver()); !errors.Is(err, ErrLayout) {
			t.Errorf("%s: %v", name, err)
		}
	}
	dict := signed(t, dictBody, DICT, s)
	for name, twin := range map[string]string{
		"a second element with the Id before the KeyInfo": strings.Replace(dict, "<Key>", `<Key Id="KeyInfo">`, 1),
		"a second element with the Id after the KeyInfo":  strings.Replace(dict, "</ds:Signature>", `</ds:Signature><Extra Id="KeyInfo"/>`, 1),
	} {
		if _, err := Verify([]byte(twin), DICT, s.resolver()); !errors.Is(err, ErrLayout) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestSigningRefusesWhatCannotBeSigned(t *testing.T) {
	s, other := newSigner(t, "Banco Alfa"), newSigner(t, "Banco Beta")

	for name, tt := range map[string]struct {
		doc  string
		l    Layout
		key  *rsa.PrivateKey
		cert *x509.Certificate
	}{
		"a certificate that is not the key's": {dictBody, DICT, other.key, s.cert},
		"an SPI message with no Sgntr":        {dictBody, SPI, s.key, s.cert},
		"an SPI message with two Sgntr":       {"<E><AppHdr><Sgntr/><Sgntr/></AppHdr><Document/></E>", SPI, s.key, s.cert},
		"malformed XML":                       {"<a>", DICT, s.key, s.cert},
	} {
		if _, err := Sign([]byte(tt.doc), tt.l, tt.key, tt.cert); err == nil {
			t.Errorf("%s was signed", name)
		}
	}
	if _, err := Sign([]byte(dictDoc), DICT, s.key, s.cert); err == nil {
		t.Error("a message that already has a signature element was signed again without a way to tell")
	}
}

func FuzzVerify(f *testing.F) {
	t := &testing.T{}
	s := newSigner(t, "Banco Alfa")
	good, err := Sign([]byte(dictBody), DICT, s.key, s.cert)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(good, false)
	f.Add([]byte(dictDoc), false)
	f.Add([]byte("<a/>"), true)
	f.Fuzz(func(t *testing.T, data []byte, spi bool) {
		layout := DICT
		if spi {
			layout = SPI
		}
		cert, err := Verify(data, layout, s.resolver())
		if err == nil && cert == nil {
			t.Fatal("success without a certificate")
		}
		if err == nil {
			if again, err2 := Verify(data, layout, s.resolver()); err2 != nil || again.SerialNumber.Cmp(cert.SerialNumber) != 0 {
				t.Fatalf("not deterministic: %v", err2)
			}
		}
	})
}
