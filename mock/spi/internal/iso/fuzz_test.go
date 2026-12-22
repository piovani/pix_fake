package iso_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"pixfake/mock/spi/internal/iso"
)

// addSamples seeds a fuzz test with the official examples of the catalog, when they are there.
func addSamples(f *testing.F, kind string) {
	files, _ := filepath.Glob(filepath.Join(pkg, "exemplos", kind, "*.xml"))
	for _, name := range files {
		body, err := os.ReadFile(name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(body)
	}
	f.Add([]byte("<Envelope/>"))
}

type message[T any] interface {
	*T
	Marshal() ([]byte, error)
}

// fuzzMessage: whatever parses reads back the same after being written.
func fuzzMessage[T any, P message[T]](f *testing.F, kind string, parse func([]byte) (P, error)) {
	addSamples(f, kind)
	f.Fuzz(func(t *testing.T, body []byte) {
		m, err := parse(body)
		if err != nil {
			return
		}
		out, err := m.Marshal()
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		again, err := parse(out)
		if err != nil {
			t.Fatalf("what was written does not parse: %v\n%s", err, out)
		}
		if !reflect.DeepEqual(m, again) {
			t.Fatalf("changed after being written:\n%#v\n%#v", m, again)
		}
	})
}

func FuzzParseAdmi002(f *testing.F) { fuzzMessage(f, "admi002", iso.ParseAdmi002) }
func FuzzParseCamt025(f *testing.F) { fuzzMessage(f, "camt025", iso.ParseCamt025) }
func FuzzParseCamt029(f *testing.F) { fuzzMessage(f, "camt029", iso.ParseCamt029) }
func FuzzParseCamt055(f *testing.F) { fuzzMessage(f, "camt055", iso.ParseCamt055) }
func FuzzParsePacs002(f *testing.F) { fuzzMessage(f, "pacs002", iso.ParsePacs002) }
func FuzzParsePacs004(f *testing.F) { fuzzMessage(f, "pacs004", iso.ParsePacs004) }
func FuzzParsePacs008(f *testing.F) { fuzzMessage(f, "pacs008", iso.ParsePacs008) }
func FuzzParsePain009(f *testing.F) { fuzzMessage(f, "pain009", iso.ParsePain009) }
func FuzzParsePain011(f *testing.F) { fuzzMessage(f, "pain011", iso.ParsePain011) }
func FuzzParsePain012(f *testing.F) { fuzzMessage(f, "pain012", iso.ParsePain012) }
func FuzzParsePain013(f *testing.F) { fuzzMessage(f, "pain013", iso.ParsePain013) }
func FuzzParsePain014(f *testing.F) { fuzzMessage(f, "pain014", iso.ParsePain014) }
func FuzzParseTrck002(f *testing.F) { fuzzMessage(f, "trck002", iso.ParseTrck002) }

// The readers that look at a message before it is parsed must take anything.
func FuzzEnvelope(f *testing.F) {
	addSamples(f, "pacs008")
	addSamples(f, "camt055")
	f.Fuzz(func(t *testing.T, body []byte) {
		if h, err := iso.Header(body); err == nil {
			iso.SchedulingCancellation(h.MsgDefIdr, body)
		}
		if out, err := iso.Readdress(body, "00000000", "99999999"); err == nil {
			if _, err := iso.Header(out); err != nil {
				if _, before := iso.Header(body); before == nil {
					t.Fatalf("readdressing broke the header: %v", err)
				}
			}
		}
	})
}

func FuzzParseTime(f *testing.F) {
	f.Add("2026-12-22T07:30:00.000Z")
	f.Fuzz(func(_ *testing.T, s string) { _, _ = iso.ParseTime(s) })
}
