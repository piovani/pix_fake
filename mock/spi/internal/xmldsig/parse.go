package xmldsig

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

var (
	ErrSyntax      = errors.New("xmldsig: malformed XML")
	ErrUnsupported = errors.New("xmldsig: XML feature not supported")
)

type Kind int

const (
	Element Kind = iota
	Text
	ProcInst
)

type Attr struct {
	Prefix string
	Local  string
	Value  string
	URI    string
}

type NS struct {
	Prefix string
	URI    string
}

type Node struct {
	Kind     Kind
	Prefix   string
	Local    string
	URI      string
	Attrs    []Attr
	Decls    []NS
	Children []*Node
	Parent   *Node
	Text     string
}

const xmlNamespace = "http://www.w3.org/XML/1998/namespace"

type parser struct {
	in  string
	pos int
}

func Parse(data []byte) (*Node, error) {
	s := string(data)
	s = strings.TrimPrefix(s, "\xef\xbb\xbf")
	if !utf8.ValidString(s) {
		return nil, fmt.Errorf("%w: not UTF-8", ErrSyntax)
	}
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	p := &parser{in: s}
	if err := p.prolog(); err != nil {
		return nil, err
	}
	root, err := p.element(nil)
	if err != nil {
		return nil, err
	}
	if err := p.epilog(); err != nil {
		return nil, err
	}
	return root, nil
}

func (p *parser) fail(format string, args ...any) error {
	return fmt.Errorf("%w at byte %d: %s", ErrSyntax, p.pos, fmt.Sprintf(format, args...))
}

func (p *parser) rest() string { return p.in[p.pos:] }

func (p *parser) skipSpace() {
	for p.pos < len(p.in) && isSpace(p.in[p.pos]) {
		p.pos++
	}
}

func isSpace(b byte) bool { return b == ' ' || b == '\t' || b == '\n' }

func (p *parser) prolog() error {
	p.skipSpace()
	if strings.HasPrefix(p.rest(), "<?xml") && len(p.rest()) > 5 && (isSpace(p.rest()[5]) || p.rest()[5] == '?') {
		end := strings.Index(p.rest(), "?>")
		if end < 0 {
			return p.fail("unterminated XML declaration")
		}
		p.pos += end + 2
	}
	return p.misc(true)
}

func (p *parser) epilog() error {
	if err := p.misc(false); err != nil {
		return err
	}
	if p.pos != len(p.in) {
		return p.fail("content after the root element")
	}
	return nil
}

func (p *parser) misc(beforeRoot bool) error {
	for {
		p.skipSpace()
		switch {
		case strings.HasPrefix(p.rest(), "<!--"):
			if err := p.comment(); err != nil {
				return err
			}
		case strings.HasPrefix(p.rest(), "<?"):
			if _, err := p.procInst(); err != nil {
				return err
			}
		case strings.HasPrefix(p.rest(), "<!DOCTYPE"), strings.HasPrefix(p.rest(), "<!ENTITY"):
			return fmt.Errorf("%w: a DOCTYPE or an entity declaration", ErrUnsupported)
		default:
			if beforeRoot && !strings.HasPrefix(p.rest(), "<") {
				return p.fail("no root element")
			}
			return nil
		}
	}
}

func (p *parser) comment() error {
	end := strings.Index(p.rest()[4:], "-->")
	if end < 0 {
		return p.fail("unterminated comment")
	}
	if strings.Contains(p.rest()[4:4+end], "--") {
		return p.fail("-- inside a comment")
	}
	p.pos += 4 + end + 3
	return nil
}

func (p *parser) procInst() (*Node, error) {
	end := strings.Index(p.rest()[2:], "?>")
	if end < 0 {
		return nil, p.fail("unterminated processing instruction")
	}
	end += 2
	body := p.rest()[2:end]
	target, data, _ := strings.Cut(body, " ")
	target = strings.TrimSpace(target)
	if target == "" || strings.EqualFold(target, "xml") {
		return nil, p.fail("bad processing instruction target")
	}
	p.pos += end + 2
	return &Node{Kind: ProcInst, Local: target, Text: strings.TrimLeft(data, " \t\n")}, nil
}

func isNameStart(r rune) bool {
	return r == '_' || r == ':' || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || r >= 0x80
}

func isNameChar(r rune) bool {
	return isNameStart(r) || r == '-' || r == '.' || (r >= '0' && r <= '9')
}

func (p *parser) name() (string, error) {
	start := p.pos
	for p.pos < len(p.in) {
		r, size := utf8.DecodeRuneInString(p.in[p.pos:])
		if p.pos == start && !isNameStart(r) || !isNameChar(r) {
			break
		}
		p.pos += size
	}
	if p.pos == start {
		return "", p.fail("a name was expected")
	}
	return p.in[start:p.pos], nil
}

func splitName(name string) (prefix, local string, err error) {
	prefix, local, found := strings.Cut(name, ":")
	if !found {
		return "", name, nil
	}
	if prefix == "" || local == "" || strings.Contains(local, ":") {
		return "", "", fmt.Errorf("%w: name %q", ErrSyntax, name)
	}
	return prefix, local, nil
}

type rawAttr struct{ prefix, local, value string }

func (p *parser) element(parent *Node) (*Node, error) {
	if !strings.HasPrefix(p.rest(), "<") {
		return nil, p.fail("an element was expected")
	}
	p.pos++
	qname, err := p.name()
	if err != nil {
		return nil, err
	}
	prefix, local, err := splitName(qname)
	if err != nil {
		return nil, err
	}
	n := &Node{Kind: Element, Prefix: prefix, Local: local, Parent: parent}
	var raws []rawAttr
	seen := map[string]bool{}
	for {
		hadSpace := p.pos < len(p.in) && isSpace(p.in[p.pos])
		p.skipSpace()
		if strings.HasPrefix(p.rest(), "/>") || strings.HasPrefix(p.rest(), ">") {
			break
		}
		if !hadSpace {
			return nil, p.fail("a space was expected before an attribute")
		}
		an, err := p.name()
		if err != nil {
			return nil, err
		}
		if seen[an] {
			return nil, p.fail("attribute %s twice", an)
		}
		seen[an] = true
		p.skipSpace()
		if !strings.HasPrefix(p.rest(), "=") {
			return nil, p.fail("= expected after attribute %s", an)
		}
		p.pos++
		p.skipSpace()
		value, err := p.attrValue()
		if err != nil {
			return nil, err
		}
		ap, al, err := splitName(an)
		if err != nil {
			return nil, err
		}
		raws = append(raws, rawAttr{ap, al, value})
	}
	if err := n.bind(raws); err != nil {
		return nil, err
	}
	if strings.HasPrefix(p.rest(), "/>") {
		p.pos += 2
		return n, nil
	}
	p.pos++
	if err := p.content(n); err != nil {
		return nil, err
	}
	return n, nil
}

func (n *Node) bind(raws []rawAttr) error {
	for _, a := range raws {
		switch {
		case a.prefix == "" && a.local == "xmlns":
			n.Decls = append(n.Decls, NS{Prefix: "", URI: a.value})
		case a.prefix == "xmlns":
			if a.value == "" {
				return fmt.Errorf("%w: prefix %s cannot be undeclared", ErrSyntax, a.local)
			}
			if a.local == "xmlns" || a.local == "xml" {
				return fmt.Errorf("%w: prefix %s cannot be declared", ErrSyntax, a.local)
			}
			n.Decls = append(n.Decls, NS{Prefix: a.local, URI: a.value})
		}
	}
	uri, err := n.lookup(n.Prefix, true)
	if err != nil {
		return err
	}
	n.URI = uri
	for _, a := range raws {
		if (a.prefix == "" && a.local == "xmlns") || a.prefix == "xmlns" {
			continue
		}
		attr := Attr{Prefix: a.prefix, Local: a.local, Value: a.value}
		if a.prefix != "" {
			if attr.URI, err = n.lookup(a.prefix, false); err != nil {
				return err
			}
		}
		n.Attrs = append(n.Attrs, attr)
	}
	seen := map[string]bool{}
	for _, a := range n.Attrs {
		key := a.URI + "\x00" + a.Local
		if seen[key] {
			return fmt.Errorf("%w: attribute {%s}%s twice", ErrSyntax, a.URI, a.Local)
		}
		seen[key] = true
	}
	return nil
}

func (n *Node) lookup(prefix string, isElement bool) (string, error) {
	if prefix == "xml" {
		return xmlNamespace, nil
	}
	for e := n; e != nil; e = e.Parent {
		for _, d := range e.Decls {
			if d.Prefix == prefix {
				return d.URI, nil
			}
		}
	}
	if prefix == "" && isElement {
		return "", nil
	}
	return "", fmt.Errorf("%w: prefix %q is not declared", ErrSyntax, prefix)
}

func (p *parser) attrValue() (string, error) {
	if p.pos >= len(p.in) || (p.in[p.pos] != '"' && p.in[p.pos] != '\'') {
		return "", p.fail("a quoted attribute value was expected")
	}
	quote := p.in[p.pos]
	p.pos++
	var b strings.Builder
	for {
		if p.pos >= len(p.in) {
			return "", p.fail("unterminated attribute value")
		}
		c := p.in[p.pos]
		switch {
		case c == quote:
			p.pos++
			return b.String(), nil
		case c == '<':
			return "", p.fail("< in an attribute value")
		case c == '&':
			r, err := p.reference()
			if err != nil {
				return "", err
			}
			b.WriteString(r)
		case c == '\t' || c == '\n':
			b.WriteByte(' ')
			p.pos++
		default:
			b.WriteByte(c)
			p.pos++
		}
	}
}

func (p *parser) reference() (string, error) {
	end := strings.IndexByte(p.rest(), ';')
	if end < 0 {
		return "", p.fail("unterminated reference")
	}
	ref := p.rest()[1:end]
	p.pos += end + 1
	switch ref {
	case "lt":
		return "<", nil
	case "gt":
		return ">", nil
	case "amp":
		return "&", nil
	case "quot":
		return `"`, nil
	case "apos":
		return "'", nil
	}
	if !strings.HasPrefix(ref, "#") {
		return "", fmt.Errorf("%w: entity &%s;", ErrUnsupported, ref)
	}
	var code int64
	digits, base := ref[1:], 10
	if strings.HasPrefix(digits, "x") {
		digits, base = digits[1:], 16
	}
	if digits == "" {
		return "", p.fail("empty character reference")
	}
	for _, c := range digits {
		var d int
		switch {
		case c >= '0' && c <= '9':
			d = int(c - '0')
		case base == 16 && c >= 'a' && c <= 'f':
			d = int(c-'a') + 10
		case base == 16 && c >= 'A' && c <= 'F':
			d = int(c-'A') + 10
		default:
			return "", p.fail("bad character reference &%s;", ref)
		}
		code = code*int64(base) + int64(d)
		if code > 0x10FFFF {
			return "", p.fail("character reference out of range")
		}
	}
	r := rune(code)
	if !validChar(r) {
		return "", p.fail("character reference to a character XML does not allow")
	}
	return string(r), nil
}

func validChar(r rune) bool {
	return r == 0x9 || r == 0xA || r == 0xD || (r >= 0x20 && r <= 0xD7FF) || (r >= 0xE000 && r <= 0xFFFD) || (r >= 0x10000 && r <= 0x10FFFF)
}

func (p *parser) content(n *Node) error {
	var text strings.Builder
	flush := func() {
		if text.Len() > 0 {
			n.Children = append(n.Children, &Node{Kind: Text, Text: text.String(), Parent: n})
			text.Reset()
		}
	}
	for {
		if p.pos >= len(p.in) {
			return p.fail("element %s is not closed", n.Local)
		}
		switch {
		case strings.HasPrefix(p.rest(), "</"):
			flush()
			p.pos += 2
			qname, err := p.name()
			if err != nil {
				return err
			}
			want := n.Local
			if n.Prefix != "" {
				want = n.Prefix + ":" + n.Local
			}
			if qname != want {
				return p.fail("</%s> closes <%s>", qname, want)
			}
			p.skipSpace()
			if !strings.HasPrefix(p.rest(), ">") {
				return p.fail("> expected")
			}
			p.pos++
			return nil
		case strings.HasPrefix(p.rest(), "<!--"):
			if err := p.comment(); err != nil {
				return err
			}
		case strings.HasPrefix(p.rest(), "<![CDATA["):
			end := strings.Index(p.rest(), "]]>")
			if end < 0 {
				return p.fail("unterminated CDATA")
			}
			text.WriteString(p.rest()[9:end])
			p.pos += end + 3
		case strings.HasPrefix(p.rest(), "<?"):
			flush()
			pi, err := p.procInst()
			if err != nil {
				return err
			}
			pi.Parent = n
			n.Children = append(n.Children, pi)
		case strings.HasPrefix(p.rest(), "<!"):
			return fmt.Errorf("%w: markup declaration inside an element", ErrUnsupported)
		case p.in[p.pos] == '<':
			flush()
			child, err := p.element(n)
			if err != nil {
				return err
			}
			n.Children = append(n.Children, child)
		case p.in[p.pos] == '&':
			r, err := p.reference()
			if err != nil {
				return err
			}
			text.WriteString(r)
		default:
			if strings.HasPrefix(p.rest(), "]]>") {
				return p.fail("]]> in text")
			}
			r, size := utf8.DecodeRuneInString(p.rest())
			if !validChar(r) {
				return p.fail("character %U is not allowed in XML", r)
			}
			text.WriteString(p.rest()[:size])
			p.pos += size
		}
	}
}
