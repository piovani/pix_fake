package xmldsig

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"strings"
)

const (
	NSDS            = "http://www.w3.org/2000/09/xmldsig#"
	AlgC14N         = "http://www.w3.org/2001/10/xml-exc-c14n#"
	AlgSignature    = "http://www.w3.org/2001/04/xmldsig-more#rsa-sha256"
	AlgDigest       = "http://www.w3.org/2001/04/xmlenc#sha256"
	AlgEnveloped    = "http://www.w3.org/2000/09/xmldsig#enveloped-signature"
	AlgXPath        = "http://www.w3.org/TR/1999/REC-xpath-19991116"
	keyInfoID       = "KeyInfo"
	xpathSelectForm = "//*[local-name()='%s']"
)

var (
	ErrNoSignature = errors.New("xmldsig: no signature")
	ErrLayout      = errors.New("xmldsig: the signature does not have the layout of this interface")
	ErrAlgorithm   = errors.New("xmldsig: algorithm not accepted")
	ErrDigest      = errors.New("xmldsig: digest does not match")
	ErrSigner      = errors.New("xmldsig: signer unknown")
	ErrSignature   = errors.New("xmldsig: signature does not verify")
)

type Ref struct {
	KeyInfo   bool
	Select    string
	Enveloped bool
}

type Layout struct {
	Name string
	Refs []Ref
	SPI  bool
}

var (
	SPI  = Layout{Name: "SPI", SPI: true, Refs: []Ref{{KeyInfo: true}, {Select: "AppHdr", Enveloped: true}, {Select: "Document"}}}
	DICT = Layout{Name: "DICT", Refs: []Ref{{KeyInfo: true}, {Enveloped: true}}}
)

type Resolver func(issuer string, serial *big.Int) (*x509.Certificate, bool)

func IssuerName(cert *x509.Certificate) string { return cert.Issuer.String() }

func (r Ref) uri() string {
	if r.KeyInfo {
		return "#" + keyInfoID
	}
	return ""
}

func (r Ref) transforms() []transform {
	var ts []transform
	if r.Select != "" {
		ts = append(ts, transform{Algorithm: AlgXPath, XPath: fmt.Sprintf(xpathSelectForm, r.Select)})
	}
	if r.Enveloped {
		ts = append(ts, transform{Algorithm: AlgEnveloped})
	}
	return append(ts, transform{Algorithm: AlgC14N})
}

type transform struct{ Algorithm, XPath string }

func xmlEscape(s string) string {
	var b strings.Builder
	escapeText(&b, s)
	return b.String()
}

func signatureXML(l Layout, cert *x509.Certificate, digests []string, value string) string {
	var b strings.Builder
	b.WriteString(`<ds:Signature xmlns:ds="` + NSDS + `"><ds:SignedInfo>`)
	b.WriteString(`<ds:CanonicalizationMethod Algorithm="` + AlgC14N + `"></ds:CanonicalizationMethod>`)
	b.WriteString(`<ds:SignatureMethod Algorithm="` + AlgSignature + `"></ds:SignatureMethod>`)
	for i, r := range l.Refs {
		b.WriteString(`<ds:Reference URI="` + r.uri() + `"><ds:Transforms>`)
		for _, t := range r.transforms() {
			b.WriteString(`<ds:Transform Algorithm="` + t.Algorithm + `">`)
			if t.XPath != "" {
				b.WriteString("<ds:XPath>" + xmlEscape(t.XPath) + "</ds:XPath>")
			}
			b.WriteString(`</ds:Transform>`)
		}
		b.WriteString(`</ds:Transforms><ds:DigestMethod Algorithm="` + AlgDigest + `"></ds:DigestMethod>`)
		b.WriteString("<ds:DigestValue>" + digests[i] + "</ds:DigestValue></ds:Reference>")
	}
	b.WriteString("</ds:SignedInfo><ds:SignatureValue>" + value + "</ds:SignatureValue>")
	b.WriteString(`<ds:KeyInfo Id="` + keyInfoID + `"><ds:X509Data><ds:X509IssuerSerial><ds:X509IssuerName>` +
		xmlEscape(IssuerName(cert)) + "</ds:X509IssuerName><ds:X509SerialNumber>" + cert.SerialNumber.String() +
		"</ds:X509SerialNumber></ds:X509IssuerSerial></ds:X509Data></ds:KeyInfo></ds:Signature>")
	return b.String()
}

func insert(l Layout, doc, signature string) (string, error) {
	if l.SPI {
		for _, empty := range []string{"<Sgntr/>", "<Sgntr></Sgntr>"} {
			if strings.Count(doc, empty) == 1 {
				return strings.Replace(doc, empty, "<Sgntr>"+signature+"</Sgntr>", 1), nil
			}
		}
		return "", fmt.Errorf("%w: the message has no single empty Sgntr to hold the signature", ErrLayout)
	}
	root, err := Parse([]byte(doc))
	if err != nil {
		return "", err
	}
	closing := "</" + qualified(root.Prefix, root.Local) + ">"
	i := strings.LastIndex(doc, closing)
	if i < 0 {
		return "", fmt.Errorf("%w: no closing tag for the root", ErrLayout)
	}
	return doc[:i] + signature + doc[i:], nil
}

func digestOf(canonical []byte) string {
	sum := sha256.Sum256(canonical)
	return base64.StdEncoding.EncodeToString(sum[:])
}

func Sign(doc []byte, l Layout, key *rsa.PrivateKey, cert *x509.Certificate) ([]byte, error) {
	if pub, ok := cert.PublicKey.(*rsa.PublicKey); !ok || !pub.Equal(&key.PublicKey) {
		return nil, fmt.Errorf("%w: the certificate is not the key's", ErrSigner)
	}
	placeholder := make([]string, len(l.Refs))
	text, err := insert(l, string(doc), signatureXML(l, cert, placeholder, ""))
	if err != nil {
		return nil, err
	}
	root, err := Parse([]byte(text))
	if err != nil {
		return nil, err
	}
	sig, err := findSignature(root, l)
	if err != nil {
		return nil, err
	}
	digests := make([]string, len(l.Refs))
	for i, r := range l.Refs {
		canonical, err := evaluate(root, sig, r)
		if err != nil {
			return nil, err
		}
		digests[i] = digestOf(canonical)
	}
	withDigests, err := insert(l, string(doc), signatureXML(l, cert, digests, ""))
	if err != nil {
		return nil, err
	}
	root, err = Parse([]byte(withDigests))
	if err != nil {
		return nil, err
	}
	sig, err = findSignature(root, l)
	if err != nil {
		return nil, err
	}
	signedInfo, err := child(sig, "SignedInfo")
	if err != nil {
		return nil, err
	}
	canonical, err := signedInfo.Canonical(nil)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(canonical)
	value, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		return nil, err
	}
	out, err := insert(l, string(doc), signatureXML(l, cert, digests, base64.StdEncoding.EncodeToString(value)))
	return []byte(out), err
}

func elements(n *Node) ([]*Node, error) {
	var out []*Node
	for _, c := range n.Children {
		switch c.Kind {
		case Element:
			out = append(out, c)
		case Text:
			if strings.TrimSpace(c.Text) != "" {
				return nil, fmt.Errorf("%w: text inside %s", ErrLayout, n.Local)
			}
		default:
			return nil, fmt.Errorf("%w: processing instruction inside %s", ErrLayout, n.Local)
		}
	}
	return out, nil
}

func child(n *Node, local string) (*Node, error) {
	list, err := elements(n)
	if err != nil {
		return nil, err
	}
	var found *Node
	for _, c := range list {
		if c.Local == local && c.URI == NSDS {
			if found != nil {
				return nil, fmt.Errorf("%w: %s twice", ErrLayout, local)
			}
			found = c
		}
	}
	if found == nil {
		return nil, fmt.Errorf("%w: no %s", ErrLayout, local)
	}
	return found, nil
}

func textOf(n *Node) (string, error) {
	var b strings.Builder
	for _, c := range n.Children {
		if c.Kind != Text {
			return "", fmt.Errorf("%w: %s holds more than text", ErrLayout, n.Local)
		}
		b.WriteString(c.Text)
	}
	return strings.TrimSpace(b.String()), nil
}

func all(n *Node, visit func(*Node)) {
	if n.Kind != Element {
		return
	}
	visit(n)
	for _, c := range n.Children {
		all(c, visit)
	}
}

func findSignature(root *Node, l Layout) (*Node, error) {
	var sigs []*Node
	all(root, func(n *Node) {
		if n.Local == "Signature" && n.URI == NSDS {
			sigs = append(sigs, n)
		}
	})
	switch len(sigs) {
	case 0:
		return nil, ErrNoSignature
	case 1:
	default:
		return nil, fmt.Errorf("%w: %d signatures", ErrLayout, len(sigs))
	}
	sig, p := sigs[0], sigs[0].Parent
	if l.SPI {
		if p == nil || p.Local != "Sgntr" || p.Parent == nil || p.Parent.Local != "AppHdr" || p.Parent.Parent != root {
			return nil, fmt.Errorf("%w: the signature is not in Envelope/AppHdr/Sgntr", ErrLayout)
		}
	} else if p != root {
		return nil, fmt.Errorf("%w: the signature is not a child of the root", ErrLayout)
	}
	return sig, nil
}

func idAttr(n *Node) (string, bool) {
	for _, a := range n.Attrs {
		if a.Prefix == "" && a.Local == "Id" {
			return a.Value, true
		}
	}
	return "", false
}

func evaluate(root, sig *Node, r Ref) ([]byte, error) {
	var target *Node
	switch {
	case r.KeyInfo:
		var withID []*Node
		all(root, func(n *Node) {
			if id, ok := idAttr(n); ok && id == keyInfoID {
				withID = append(withID, n)
			}
		})
		if len(withID) != 1 || withID[0].Local != "KeyInfo" || withID[0].URI != NSDS || withID[0].Parent != sig {
			return nil, fmt.Errorf("%w: the Id %s must name the one KeyInfo of the signature", ErrLayout, keyInfoID)
		}
		target = withID[0]
	case r.Select != "":
		var matches []*Node
		all(root, func(n *Node) {
			if n.Local == r.Select {
				matches = append(matches, n)
			}
		})
		if len(matches) != 1 || matches[0].Parent != root {
			return nil, fmt.Errorf("%w: %s must be the one child of the root with that name", ErrLayout, r.Select)
		}
		target = matches[0]
	default:
		target = root
	}
	var skip func(*Node) bool
	if r.Enveloped {
		skip = func(n *Node) bool { return n == sig }
	}
	return target.Canonical(skip)
}

type declared struct {
	uri        string
	transforms []transform
	digestAlg  string
	digest     string
}

func readReference(ref *Node) (declared, error) {
	var d declared
	for _, a := range ref.Attrs {
		if a.Prefix == "" && a.Local == "URI" {
			d.uri = a.Value
		}
	}
	parts, err := elements(ref)
	if err != nil {
		return d, err
	}
	if len(parts) != 3 || parts[0].Local != "Transforms" || parts[1].Local != "DigestMethod" || parts[2].Local != "DigestValue" {
		return d, fmt.Errorf("%w: a Reference has Transforms, DigestMethod and DigestValue", ErrLayout)
	}
	ts, err := elements(parts[0])
	if err != nil {
		return d, err
	}
	for _, t := range ts {
		x := transform{Algorithm: algorithm(t)}
		if inner, err := elements(t); err != nil {
			return d, err
		} else if len(inner) == 1 && inner[0].Local == "XPath" {
			if x.XPath, err = textOf(inner[0]); err != nil {
				return d, err
			}
		} else if len(inner) != 0 {
			return d, fmt.Errorf("%w: a Transform holds only an XPath", ErrLayout)
		}
		d.transforms = append(d.transforms, x)
	}
	d.digestAlg = algorithm(parts[1])
	d.digest, err = textOf(parts[2])
	return d, err
}

func algorithm(n *Node) string {
	for _, a := range n.Attrs {
		if a.Prefix == "" && a.Local == "Algorithm" {
			return a.Value
		}
	}
	return ""
}

var known = map[string]bool{AlgC14N: true, AlgSignature: true, AlgDigest: true, AlgEnveloped: true, AlgXPath: true}

func Verify(doc []byte, l Layout, resolve Resolver) (*x509.Certificate, error) {
	root, err := Parse(doc)
	if err != nil {
		return nil, err
	}
	sig, err := findSignature(root, l)
	if err != nil {
		return nil, err
	}
	parts, err := elements(sig)
	if err != nil {
		return nil, err
	}
	if len(parts) != 3 || parts[0].Local != "SignedInfo" || parts[1].Local != "SignatureValue" || parts[2].Local != "KeyInfo" {
		return nil, fmt.Errorf("%w: a Signature has SignedInfo, SignatureValue and KeyInfo", ErrLayout)
	}
	signedInfo, valueNode, keyInfo := parts[0], parts[1], parts[2]
	infoParts, err := elements(signedInfo)
	if err != nil {
		return nil, err
	}
	if len(infoParts) != 2+len(l.Refs) || infoParts[0].Local != "CanonicalizationMethod" || infoParts[1].Local != "SignatureMethod" {
		return nil, fmt.Errorf("%w: SignedInfo has the methods and %d references", ErrLayout, len(l.Refs))
	}
	if a := algorithm(infoParts[0]); a != AlgC14N {
		return nil, algorithmError("canonicalization", a)
	}
	if a := algorithm(infoParts[1]); a != AlgSignature {
		return nil, algorithmError("signature", a)
	}
	var declaredDigests []declared
	for i, r := range l.Refs {
		node := infoParts[2+i]
		if node.Local != "Reference" {
			return nil, fmt.Errorf("%w: reference %d", ErrLayout, i+1)
		}
		d, err := readReference(node)
		if err != nil {
			return nil, err
		}
		if d.digestAlg != AlgDigest {
			return nil, algorithmError("digest", d.digestAlg)
		}
		if err := matchReference(i, r, d); err != nil {
			return nil, err
		}
		declaredDigests = append(declaredDigests, d)
	}
	for i, r := range l.Refs {
		canonical, err := evaluate(root, sig, r)
		if err != nil {
			return nil, err
		}
		if digestOf(canonical) != declaredDigests[i].digest {
			return nil, fmt.Errorf("%w: reference %d", ErrDigest, i+1)
		}
	}
	cert, err := signerOf(keyInfo, resolve)
	if err != nil {
		return nil, err
	}
	pub, ok := cert.PublicKey.(*rsa.PublicKey)
	if !ok {
		return nil, fmt.Errorf("%w: not an RSA key", ErrSigner)
	}
	text, err := textOf(valueNode)
	if err != nil {
		return nil, err
	}
	value, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(text), ""))
	if err != nil {
		return nil, fmt.Errorf("%w: SignatureValue is not base64", ErrSignature)
	}
	canonical, err := signedInfo.Canonical(nil)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(canonical)
	if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], value); err != nil {
		return nil, ErrSignature
	}
	return cert, nil
}

func algorithmError(what, got string) error {
	return fmt.Errorf("%w: %s algorithm %q", ErrAlgorithm, what, got)
}

func matchReference(i int, want Ref, got declared) error {
	if got.uri != want.uri() {
		return fmt.Errorf("%w: reference %d has URI %q", ErrLayout, i+1, got.uri)
	}
	expected := want.transforms()
	if len(got.transforms) != len(expected) {
		return fmt.Errorf("%w: reference %d has %d transforms", ErrLayout, i+1, len(got.transforms))
	}
	for j, t := range got.transforms {
		if !known[t.Algorithm] {
			return algorithmError("transform", t.Algorithm)
		}
		if t != expected[j] {
			return fmt.Errorf("%w: transform %d of reference %d", ErrLayout, j+1, i+1)
		}
	}
	return nil
}

func signerOf(keyInfo *Node, resolve Resolver) (*x509.Certificate, error) {
	x509Data, err := child(keyInfo, "X509Data")
	if err != nil {
		return nil, err
	}
	is, err := child(x509Data, "X509IssuerSerial")
	if err != nil {
		return nil, err
	}
	nameNode, err := child(is, "X509IssuerName")
	if err != nil {
		return nil, err
	}
	serialNode, err := child(is, "X509SerialNumber")
	if err != nil {
		return nil, err
	}
	name, err := textOf(nameNode)
	if err != nil {
		return nil, err
	}
	serialText, err := textOf(serialNode)
	if err != nil {
		return nil, err
	}
	serial, ok := new(big.Int).SetString(serialText, 10)
	if !ok {
		return nil, fmt.Errorf("%w: serial %q", ErrSigner, serialText)
	}
	cert, found := resolve(name, serial)
	if !found {
		return nil, fmt.Errorf("%w: %s %s", ErrSigner, name, serialText)
	}
	return cert, nil
}
