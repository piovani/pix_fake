package pix

import (
	"encoding/xml"
	"testing"
)

// A marker of this month is only in d90.
func TestStatisticsCountRecentAndOlderMarkers(t *testing.T) {
	var out entryResponseXML
	err := xml.Unmarshal([]byte(`<GetEntryResponse><OwnerStatistics><FraudMarkers>
		<ScammerAccounts d90="1" m12="0" m60="0"/><MuleAccounts d90="0" m12="2" m60="2"/></FraudMarkers>
		<InfractionReports><OpenReportsDistinctReporters>3</OpenReportsDistinctReporters></InfractionReports>
		</OwnerStatistics></GetEntryResponse>`), &out)
	if err != nil {
		t.Fatal(err)
	}
	got := out.OwnerStatistics.toStatistics()
	if *got != (Statistics{FraudMarkers: 3, OpenReporters: 3}) || out.KeyStatistics.toStatistics() != nil {
		t.Fatalf("statistics = %+v", got)
	}
}
