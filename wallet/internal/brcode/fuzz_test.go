package brcode

import "testing"

func FuzzParse(f *testing.F) {
	f.Add(manualStatic)
	f.Add(manualDynamic)
	for _, c := range []Code{
		{Key: "123e4567-e12b-12d1-a456-426655440000", Name: "Fulano de Tal", City: "BRASILIA", AmountCents: 1050, TxID: "ABC123", OneUse: true},
		{URL: "pix.example.com/8b3da2f39a4140d1a91abd93113bd4415204", Name: "Fulano", City: "RIO", MCC: "5411"},
	} {
		if p, err := Encode(c); err == nil {
			f.Add(p)
		}
	}

	f.Fuzz(func(t *testing.T, payload string) {
		checkRoundTrip(t, payload)
		// random bytes almost never carry a valid CRC, so also test the fields behind a correct one
		sealed := payload + "6304"
		checkRoundTrip(t, sealed+crcOf(sealed))
	})
}

func checkRoundTrip(t *testing.T, payload string) {
	t.Helper()
	c, err := Parse(payload)
	if err != nil {
		return
	}
	out, err := Encode(c)
	if err != nil {
		t.Fatalf("Parse accepted %q, but Encode rejects the result: %v", payload, err)
	}
	back, err := Parse(out)
	if err != nil {
		t.Fatalf("Encode of %q gave %q, which Parse rejects: %v", payload, out, err)
	}
	if back != c {
		t.Fatalf("round trip of %q changed the code:\n before %+v\n after  %+v", payload, c, back)
	}
}
