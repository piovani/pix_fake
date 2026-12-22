package payment

import (
	"bytes"
	"encoding/csv"
	"os"
	"testing"
	"time"
)

func TestStatementCSV(t *testing.T) {
	at := time.Date(2026, 12, 10, 12, 30, 0, 0, time.FixedZone("BRT", -3*3600))
	var buf bytes.Buffer
	out := csv.NewWriter(&buf)
	err := writeEntries(out, []Entry{
		{Credit: true, Kind: KindOther, AmountCents: 100000, CreatedAt: at},
		{Kind: KindPix, AmountCents: 5, CounterpartyName: "=HYPERLINK(1)", Message: "+1", EndToEndID: "E1", CreatedAt: at},
		{Kind: KindTransfer, AmountCents: 1234, CounterpartyName: "-2", Message: "@sum, \"x\"", EndToEndID: "E2", CreatedAt: at},
	})
	if err != nil {
		t.Fatal(err)
	}
	out.Flush()
	want, err := os.ReadFile("testdata/statement.csv")
	if err != nil {
		t.Fatal(err)
	}
	if buf.String() != string(want) {
		t.Errorf("csv =\n%s\nwant\n%s", buf.String(), want)
	}
}
