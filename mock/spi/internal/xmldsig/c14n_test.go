package xmldsig

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mustParse(t *testing.T, doc string) *Node {
	t.Helper()
	n, err := Parse([]byte(doc))
	if err != nil {
		t.Fatalf("parse %q: %v", doc, err)
	}
	return n
}

func find(n *Node, local string) *Node {
	if n.Kind == Element && n.Local == local {
		return n
	}
	for _, c := range n.Children {
		if c.Kind == Element {
			if f := find(c, local); f != nil {
				return f
			}
		}
	}
	return nil
}

func canon(t *testing.T, n *Node, skip func(*Node) bool) string {
	t.Helper()
	out, err := n.Canonical(skip)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestW3CExclusiveExampleOfSection2_2GivesTheSameFormInBothContexts(t *testing.T) {
	first := `<n0:local xmlns:n0="foo:bar" xmlns:n3="ftp://example.org"><n1:elem2 xmlns:n1="http://example.net" xml:lang="en"><n3:stuff xmlns:n3="ftp://example.org"/></n1:elem2></n0:local>`
	second := `<n2:pdu xmlns:n1="http://example.com" xmlns:n2="http://foo.example" xml:lang="fr" xml:space="retain"><n1:elem2 xmlns:n1="http://example.net" xml:lang="en"><n3:stuff xmlns:n3="ftp://example.org"/></n1:elem2></n2:pdu>`
	want := `<n1:elem2 xmlns:n1="http://example.net" xml:lang="en"><n3:stuff xmlns:n3="ftp://example.org"></n3:stuff></n1:elem2>`

	for name, doc := range map[string]string{"first document": first, "second document": second} {
		if got := canon(t, find(mustParse(t, doc), "elem2"), nil); got != want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, want)
		}
	}
}

func TestW3CExampleOfSection2_1KeepsItsOwnNamespaceOnly(t *testing.T) {
	doc := "<n0:pdu xmlns:n0=\"http://a.example\">\n  <n1:elem1 xmlns:n1=\"http://b.example\">\n      content\n  </n1:elem1>\n</n0:pdu>"
	want := "<n1:elem1 xmlns:n1=\"http://b.example\">\n      content\n  </n1:elem1>"

	if got := canon(t, find(mustParse(t, doc), "elem1"), nil); got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

func TestCanonicalForms(t *testing.T) {
	for name, tt := range map[string]struct{ in, want string }{
		"default namespace":                     {`<a xmlns="u"><b/></a>`, `<a xmlns="u"><b></b></a>`},
		"an unused prefix is not written":       {`<a xmlns:x="u" xmlns:y="v"><x:b/></a>`, `<a><x:b xmlns:x="u"></x:b></a>`},
		"a prefix used by an attribute":         {`<a xmlns:x="u" x:k="1" y="2"/>`, `<a xmlns:x="u" y="2" x:k="1"></a>`},
		"attributes by local name":              {`<a z="1" b="2" m="3"/>`, `<a b="2" m="3" z="1"></a>`},
		"attributes by namespace first":         {`<a xmlns:p="http://b" xmlns:q="http://a" p:x="1" q:y="2" z="3"/>`, `<a xmlns:p="http://b" xmlns:q="http://a" z="3" q:y="2" p:x="1"></a>`},
		"declarations by prefix":                {`<a xmlns:z="1" xmlns:b="2" xmlns="d"><z:c b:k="1"/></a>`, `<a xmlns="d"><z:c xmlns:b="2" xmlns:z="1" b:k="1"></z:c></a>`},
		"undeclaring the default":               {`<a xmlns="u"><b xmlns=""/></a>`, `<a xmlns="u"><b xmlns=""></b></a>`},
		"a redundant declaration":               {`<a xmlns="u"><b xmlns="u"/></a>`, `<a xmlns="u"><b></b></a>`},
		"a redeclared prefix":                   {`<x:a xmlns:x="u"><x:b xmlns:x="v"/></x:a>`, `<x:a xmlns:x="u"><x:b xmlns:x="v"></x:b></x:a>`},
		"an empty default is not written":       {`<a xmlns=""><b/></a>`, `<a><b></b></a>`},
		"text escaping":                         {`<a>&lt;&amp;&gt;"'</a>`, `<a>&lt;&amp;&gt;"'</a>`},
		"attribute escaping":                    {`<a k="&lt;&amp;&quot;&#x9;&#xA;&#xD;>"/>`, `<a k="&lt;&amp;&quot;&#x9;&#xA;&#xD;>"></a>`},
		"literal tab and newline in a value":    {"<a k=\"x\ty\nz\"/>", `<a k="x y z"></a>`},
		"CDATA becomes text":                    {`<a><![CDATA[<b>&]]></a>`, `<a>&lt;b&gt;&amp;</a>`},
		"comments are dropped":                  {`<a><!-- c -->x<!-- d --></a>`, `<a>x</a>`},
		"processing instructions are kept":      {`<a><?t d?>x</a>`, `<a><?t d?>x</a>`},
		"line ends":                             {"<a>x\r\ny\rz</a>", "<a>x\ny\nz</a>"},
		"a character reference to CR":           {`<a>&#xD;</a>`, `<a>&#xD;</a>`},
		"the prolog is dropped":                 {"<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<!-- c -->\n<a k='v'/>\n<!-- d -->", `<a k="v"></a>`},
		"a byte order mark":                     {"\xef\xbb\xbf<a/>", `<a></a>`},
		"space inside the tags":                 {"<a   k = \"1\"\n  ></a  >", `<a k="1"></a>`},
		"xml attributes are kept, not declared": {`<a xml:lang="pt"/>`, `<a xml:lang="pt"></a>`},
		"text is kept as it is":                 {"<a>\n  <b>  x  </b>\n</a>", "<a>\n  <b>  x  </b>\n</a>"},
		"non ASCII":                             {"<a k=\"é\">ção</a>", "<a k=\"é\">ção</a>"},
	} {
		if got := canon(t, mustParse(t, tt.in), nil); got != tt.want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, tt.want)
		}
	}
}

func TestASubtreeBringsTheNamespacesItUsesFromAboveIt(t *testing.T) {
	for name, tt := range map[string]struct{ in, apex, want string }{
		"a prefix":       {`<r xmlns:p="u"><p:c><d/></p:c></r>`, "c", `<p:c xmlns:p="u"><d></d></p:c>`},
		"the default":    {`<r xmlns="u"><c/></r>`, "c", `<c xmlns="u"></c>`},
		"an attribute":   {`<r xmlns:p="u"><c p:k="1"/></r>`, "c", `<c xmlns:p="u" p:k="1"></c>`},
		"nothing unused": {`<r xmlns:p="u" xmlns="d"><p:c xmlns:q="v"/></r>`, "c", `<p:c xmlns:p="u"></p:c>`},
		"a deeper use":   {`<r xmlns:p="u"><c><p:d/></c></r>`, "c", `<c><p:d xmlns:p="u"></p:d></c>`},
	} {
		if got := canon(t, find(mustParse(t, tt.in), tt.apex), nil); got != tt.want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, tt.want)
		}
	}
}

func TestTheEnvelopedSignatureTransformRemovesTheSignatureElement(t *testing.T) {
	doc := `<a><s:Signature xmlns:s="u"><s:v>x</s:v></s:Signature>t<b><s:Signature xmlns:s="u"/></b></a>`
	skip := func(n *Node) bool { return n.Local == "Signature" && n.URI == "u" }

	if got := canon(t, mustParse(t, doc), skip); got != `<a>t<b></b></a>` {
		t.Fatalf("got %s", got)
	}
	if got := canon(t, mustParse(t, doc), nil); !strings.Contains(got, "Signature") {
		t.Fatalf("a nil filter removed it: %s", got)
	}
}

func TestMalformedAndUnsupportedInput(t *testing.T) {
	for name, tt := range map[string]struct {
		in   string
		want error
	}{
		"empty":                        {"", ErrSyntax},
		"no root":                      {"  <!-- c -->", ErrSyntax},
		"not UTF-8":                    {"<a>\xff</a>", ErrSyntax},
		"unclosed":                     {"<a><b></a>", ErrSyntax},
		"never closed":                 {"<a>", ErrSyntax},
		"mismatched tag":               {"<a></b>", ErrSyntax},
		"text after the root":          {"<a/>x", ErrSyntax},
		"two roots":                    {"<a/><b/>", ErrSyntax},
		"unbound prefix":               {"<x:a/>", ErrSyntax},
		"unbound attribute prefix":     {`<a x:k="1"/>`, ErrSyntax},
		"duplicate attribute":          {`<a k="1" k="2"/>`, ErrSyntax},
		"duplicate by namespace":       {`<a xmlns:p="u" xmlns:q="u" p:k="1" q:k="2"/>`, ErrSyntax},
		"no space between attributes":  {`<a k="1"j="2"/>`, ErrSyntax},
		"unquoted value":               {`<a k=1/>`, ErrSyntax},
		"no value":                     {`<a k/>`, ErrSyntax},
		"< in a value":                 {`<a k="<"/>`, ErrSyntax},
		"unterminated value":           {`<a k="1/>`, ErrSyntax},
		"undeclaring a prefix":         {`<a xmlns:p=""/>`, ErrSyntax},
		"redeclaring xmlns":            {`<a xmlns:xmlns="u"/>`, ErrSyntax},
		"redeclaring xml":              {`<a xmlns:xml="u"/>`, ErrSyntax},
		"a bad name":                   {`<1a/>`, ErrSyntax},
		"an empty prefix":              {`<:a/>`, ErrSyntax},
		"two colons":                   {`<a:b:c xmlns:a="u"/>`, ErrSyntax},
		"unterminated comment":         {`<a><!-- x</a>`, ErrSyntax},
		"-- in a comment":              {`<a><!-- a -- b --></a>`, ErrSyntax},
		"unterminated CDATA":           {`<a><![CDATA[x</a>`, ErrSyntax},
		"]]> in text":                  {`<a>x ]]> y</a>`, ErrSyntax},
		"unterminated declaration":     {`<?xml version="1.0"<a/>`, ErrSyntax},
		"unterminated PI":              {`<a><?x</a>`, ErrSyntax},
		"a PI named xml":               {`<a><?xml x?></a>`, ErrSyntax},
		"a control character":          {"<a>\x01</a>", ErrSyntax},
		"a bad character reference":    {`<a>&#xZ;</a>`, ErrSyntax},
		"an empty character reference": {`<a>&#;</a>`, ErrSyntax},
		"a reference out of range":     {`<a>&#x110000;</a>`, ErrSyntax},
		"a reference to NUL":           {`<a>&#0;</a>`, ErrSyntax},
		"an unterminated reference":    {`<a>&amp</a>`, ErrSyntax},
		"a DOCTYPE":                    {`<!DOCTYPE a><a/>`, ErrUnsupported},
		"an entity":                    {`<a>&nbsp;</a>`, ErrUnsupported},
		"a declaration in an element":  {`<a><!ELEMENT b></a>`, ErrUnsupported},
	} {
		if _, err := Parse([]byte(tt.in)); !errors.Is(err, tt.want) {
			t.Errorf("%s: %v, want %v", name, err, tt.want)
		}
	}
}

func TestCanonicalOfNothingIsRefused(t *testing.T) {
	if _, err := (*Node)(nil).Canonical(nil); err == nil {
		t.Error("a nil node")
	}
	text := &Node{Kind: Text, Text: "x"}
	if _, err := text.Canonical(nil); err == nil {
		t.Error("a text node")
	}
}

func TestCanonicalizingTwiceChangesNothing(t *testing.T) {
	inputs := []string{
		`<a xmlns="u" xmlns:p="v" p:k="1" z="2"><p:b xml:lang="pt">t</p:b><c xmlns=""/></a>`,
		"<a k=\"x\ty\"><![CDATA[<>&]]><?pi data?></a>",
		`<a>&#xD;&amp;&lt;</a>`,
	}
	for _, in := range inputs {
		once := canon(t, mustParse(t, in), nil)
		twice := canon(t, mustParse(t, once), nil)

		if once != twice {
			t.Errorf("%s:\n once %s\ntwice %s", in, once, twice)
		}
	}
}

func TestEveryExampleMessageOfTheCatalogCanonicalizesAndIsStable(t *testing.T) {
	files, err := filepath.Glob("../../docs/catalog/spi.5.13.2/exemplos/*/*_msg.xml")
	if err != nil || len(files) < 20 {
		t.Fatalf("found %d example messages, %v", len(files), err)
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		root, err := Parse(raw)
		if err != nil {
			t.Errorf("%s: %v", filepath.Base(f), err)
			continue
		}
		once, err := root.Canonical(nil)
		if err != nil {
			t.Errorf("%s: %v", filepath.Base(f), err)
			continue
		}
		again, err := Parse(once)
		if err != nil {
			t.Errorf("%s: the canonical form does not parse: %v", filepath.Base(f), err)
			continue
		}
		twice, _ := again.Canonical(nil)
		if string(once) != string(twice) || strings.Contains(string(once), "<?xml") || strings.Contains(string(once), "<!--") {
			t.Errorf("%s: not stable or not clean", filepath.Base(f))
		}
	}
}

func TestTheExamplePacs008KeepsItsStructure(t *testing.T) {
	raw, err := os.ReadFile("../../docs/catalog/spi.5.13.2/exemplos/pacs008/pacs.008_CONTA_1_msg.xml")
	if err != nil {
		t.Fatal(err)
	}
	root := mustParse(t, string(raw))

	got := canon(t, root, nil)

	for _, want := range []string{`<Envelope xmlns="https://www.bcb.gov.br/pi/pacs.008/`, "<AppHdr>", "<Sgntr></Sgntr>", "<Document>", "</Envelope>"} {
		if !strings.Contains(got, want) {
			t.Errorf("canonical form lacks %q", want)
		}
	}
	app := find(root, "AppHdr")
	appForm := canon(t, app, nil)
	if !strings.HasPrefix(appForm, `<AppHdr xmlns="https://www.bcb.gov.br/pi/pacs.008/`) {
		t.Errorf("AppHdr alone = %.80s", appForm)
	}
}

func FuzzCanonical(f *testing.F) {
	f.Add([]byte(`<a xmlns="u" xmlns:p="v" p:k="1"><p:b>t</p:b></a>`))
	f.Add([]byte("<a k='x\ty'><![CDATA[<>]]><?p d?></a>"))
	f.Add([]byte(`<?xml version="1.0"?><!-- c --><a>&#xD;&amp;</a>`))
	f.Fuzz(func(t *testing.T, data []byte) {
		root, err := Parse(data)
		if err != nil {
			return
		}
		once, err := root.Canonical(nil)
		if err != nil {
			t.Fatal(err)
		}
		again, err := Parse(once)
		if err != nil {
			t.Fatalf("the canonical form of %q does not parse: %v\n%s", data, err, once)
		}
		twice, err := again.Canonical(nil)
		if err != nil || string(once) != string(twice) {
			t.Fatalf("not idempotent for %q:\n%s\n%s", data, once, twice)
		}
	})
}
