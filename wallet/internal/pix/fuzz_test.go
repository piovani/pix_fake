package pix

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// addSPISamples seeds a fuzz test with the official examples of the catalog kept by the SPI mock.
func addSPISamples(f *testing.F, kind string) {
	files, _ := filepath.Glob(filepath.Join("..", "..", "..", "mock", "spi", "docs", "catalog", "spi.5.13.2", "exemplos", kind, "*.xml"))
	for _, name := range files {
		body, err := os.ReadFile(name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(body)
	}
	f.Add([]byte("<Envelope/>"))
}

// The wallet only reads these messages, so there is nothing to write back: the property is that any body is either
// refused or read, the same way every time.
func fuzzReader[T any](f *testing.F, kind string, parse func([]byte) (T, error)) {
	addSPISamples(f, kind)
	f.Fuzz(func(t *testing.T, body []byte) {
		got, err := parse(body)
		again, againErr := parse(body)
		if (err == nil) != (againErr == nil) || (err == nil && !reflect.DeepEqual(got, again)) {
			t.Fatalf("not deterministic: %v %v / %v %v", got, err, again, againErr)
		}
	})
}

func FuzzParsePacs008(f *testing.F) { fuzzReader(f, "pacs008", ParsePacs008) }
func FuzzParsePacs002(f *testing.F) { fuzzReader(f, "pacs002", ParsePacs002) }
func FuzzParsePacs004(f *testing.F) { fuzzReader(f, "pacs004", ParsePacs004) }
func FuzzParseAdmi002(f *testing.F) { fuzzReader(f, "admi002", ParseAdmi002) }
func FuzzParseCamt025(f *testing.F) { fuzzReader(f, "camt025", ParseCamt025) }
func FuzzParseCamt029(f *testing.F) { fuzzReader(f, "camt029", ParseCamt029) }
func FuzzParseCamt055(f *testing.F) { fuzzReader(f, "camt055", ParseCamt055) }
func FuzzParsePain009(f *testing.F) { fuzzReader(f, "pain009", ParsePain009) }
func FuzzParsePain011(f *testing.F) { fuzzReader(f, "pain011", ParsePain011) }
func FuzzParsePain012(f *testing.F) { fuzzReader(f, "pain012", ParsePain012) }
func FuzzParsePain013(f *testing.F) { fuzzReader(f, "pain013", ParsePain013) }
func FuzzParsePain014(f *testing.F) { fuzzReader(f, "pain014", ParsePain014) }
func FuzzMessageKind(f *testing.F)  { fuzzReader(f, "pacs008", MessageKind) }

type answer struct {
	status int
	body   []byte
}

func (a answer) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: a.status, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(a.body))}, nil
}

// Every operation reads whatever the DICT answers, a success or a problem, without panicking.
func FuzzDictAnswers(f *testing.F) {
	calls := []func(context.Context, *DictClient){
		func(ctx context.Context, c *DictClient) { _, _ = c.GetEntry(ctx, GetEntryParams{Key: "a@b.com"}) },
		func(ctx context.Context, c *DictClient) { _, _ = c.CreateEntry(ctx, Entry{}, "r") },
		func(ctx context.Context, c *DictClient) { _, _ = c.CheckKeys(ctx, []string{"a@b.com"}) },
		func(ctx context.Context, c *DictClient) { _, _ = c.GetClaim(ctx, "c") },
		func(ctx context.Context, c *DictClient) { _, _ = c.ClaimerClaims(ctx) },
		func(ctx context.Context, c *DictClient) { _, _, _ = c.ListInfractionReports(ctx, ListReportsParams{}) },
		func(ctx context.Context, c *DictClient) { _, _ = c.GetInfractionReport(ctx, "i") },
		func(ctx context.Context, c *DictClient) { _, _ = c.ListRefunds(ctx, ListRefundsParams{}) },
		func(ctx context.Context, c *DictClient) { _, _ = c.GetRefund(ctx, "f") },
		func(ctx context.Context, c *DictClient) { _, _ = c.GetFundsRecovery(ctx, "v") },
		func(ctx context.Context, c *DictClient) { _, _ = c.FundsRecoveryRefunds(ctx, "v") },
		func(ctx context.Context, c *DictClient) { _, _ = c.ListEventNotifications(ctx, "") },
		func(ctx context.Context, c *DictClient) { _, _ = c.CreateSyncVerification(ctx, KeyEmail, "0") },
		func(ctx context.Context, c *DictClient) { _, _ = c.GetCIDFile(ctx, 1) },
		func(ctx context.Context, c *DictClient) { _, _, _ = c.GetEntryByCID(ctx, "0") },
	}
	for _, seed := range []string{
		`<problem xmlns="urn:ietf:rfc:7807"><type>https://dict.pi.rsfn.net.br/api/v2/error/NotFound</type></problem>`,
		`<GetEntryResponse><Entry><Key>a@b.com</Key><KeyType>EMAIL</KeyType></Entry></GetEntryResponse>`,
		`<GetClaimResponse><Claim><Id>c</Id><Status>OPEN</Status></Claim></GetClaimResponse>`,
		`<ListRefundsResponse><Refunds><Refund><Id>f</Id></Refund></Refunds></ListRefundsResponse>`,
	} {
		for i := range calls {
			f.Add(uint8(i), true, []byte(seed))
		}
	}
	f.Fuzz(func(t *testing.T, call uint8, ok bool, body []byte) {
		status := http.StatusBadRequest
		if ok {
			status = http.StatusOK
		}
		c := NewDictClient("http://dict", "99000001", WithHTTPClient(&http.Client{Transport: answer{status, body}}))
		calls[int(call)%len(calls)](t.Context(), c)
	})
}
