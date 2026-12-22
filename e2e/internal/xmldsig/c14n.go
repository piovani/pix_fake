package xmldsig

import (
	"sort"
	"strings"
)

func (n *Node) Canonical(skip func(*Node) bool) ([]byte, error) {
	if n == nil || n.Kind != Element {
		return nil, ErrSyntax
	}
	var b strings.Builder
	render(&b, n, map[string]string{}, skip)
	return []byte(b.String()), nil
}

func (n *Node) inScope(prefix string) string {
	if prefix == "xml" {
		return xmlNamespace
	}
	for e := n; e != nil; e = e.Parent {
		for _, d := range e.Decls {
			if d.Prefix == prefix {
				return d.URI
			}
		}
	}
	return ""
}

func render(b *strings.Builder, e *Node, output map[string]string, skip func(*Node) bool) {
	used := []string{e.Prefix}
	for _, a := range e.Attrs {
		if a.Prefix != "" && a.Prefix != "xml" {
			used = append(used, a.Prefix)
		}
	}
	sort.Strings(used)
	next := output
	var decls []NS
	var last string
	for i, p := range used {
		if i > 0 && p == last {
			continue
		}
		last = p
		if p == "xml" {
			continue
		}
		uri := e.inScope(p)
		rendered, has := output[p]
		switch {
		case p == "" && uri == "" && (!has || rendered == ""):
			continue
		case has && rendered == uri:
			continue
		}
		if len(decls) == 0 {
			next = make(map[string]string, len(output)+len(used))
			for k, v := range output {
				next[k] = v
			}
		}
		next[p] = uri
		decls = append(decls, NS{Prefix: p, URI: uri})
	}
	attrs := append([]Attr(nil), e.Attrs...)
	sort.SliceStable(attrs, func(i, j int) bool {
		if attrs[i].URI != attrs[j].URI {
			return attrs[i].URI < attrs[j].URI
		}
		return attrs[i].Local < attrs[j].Local
	})

	name := qualified(e.Prefix, e.Local)
	b.WriteByte('<')
	b.WriteString(name)
	for _, d := range decls {
		b.WriteString(" xmlns")
		if d.Prefix != "" {
			b.WriteByte(':')
			b.WriteString(d.Prefix)
		}
		b.WriteString(`="`)
		escapeAttr(b, d.URI)
		b.WriteByte('"')
	}
	for _, a := range attrs {
		b.WriteByte(' ')
		b.WriteString(qualified(a.Prefix, a.Local))
		b.WriteString(`="`)
		escapeAttr(b, a.Value)
		b.WriteByte('"')
	}
	b.WriteByte('>')
	for _, c := range e.Children {
		switch c.Kind {
		case Text:
			escapeText(b, c.Text)
		case ProcInst:
			b.WriteString("<?")
			b.WriteString(c.Local)
			if c.Text != "" {
				b.WriteByte(' ')
				b.WriteString(c.Text)
			}
			b.WriteString("?>")
		case Element:
			if skip != nil && skip(c) {
				continue
			}
			render(b, c, next, skip)
		}
	}
	b.WriteString("</")
	b.WriteString(name)
	b.WriteByte('>')
}

func qualified(prefix, local string) string {
	if prefix == "" {
		return local
	}
	return prefix + ":" + local
}

func escapeText(b *strings.Builder, s string) {
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '\r':
			b.WriteString("&#xD;")
		default:
			b.WriteRune(r)
		}
	}
}

func escapeAttr(b *strings.Builder, s string) {
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '"':
			b.WriteString("&quot;")
		case '\t':
			b.WriteString("&#x9;")
		case '\n':
			b.WriteString("&#xA;")
		case '\r':
			b.WriteString("&#xD;")
		default:
			b.WriteRune(r)
		}
	}
}
