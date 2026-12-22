package pix

import (
	"context"
	"encoding/xml"
	"net/http"
	"net/url"
)

type fraudMarkerXML struct {
	TaxIDNumber string `xml:"TaxIdNumber"`
	FraudType   string `xml:"FraudType"`
	Key         string `xml:"Key,omitempty"`
}

type createMarkerXML struct {
	XMLName     xml.Name       `xml:"CreateFraudMarkerRequest"`
	Participant string         `xml:"Participant"`
	Marker      fraudMarkerXML `xml:"FraudMarker"`
	RequestID   string         `xml:"RequestId"`
}

type cancelMarkerXML struct {
	XMLName     xml.Name `xml:"CancelFraudMarkerRequest"`
	ID          string   `xml:"FraudMarkerId"`
	Participant string   `xml:"Participant"`
}

type markerResponseXML struct {
	ID string `xml:"FraudMarker>Id"`
}

// CreateFraudMarker marks a user, and one of its keys when given, as involved in a fraud. fraudType is
// APPLICATION_FRAUD, MULE_ACCOUNT, SCAMMER_ACCOUNT, OTHER or UNKNOWN. It returns the marker's id.
func (c *DictClient) CreateFraudMarker(ctx context.Context, taxID, key, fraudType, requestID string) (string, error) {
	body := createMarkerXML{Participant: c.ispb, Marker: fraudMarkerXML{TaxIDNumber: taxID, FraudType: fraudType, Key: key}, RequestID: requestID}
	var out markerResponseXML
	if err := c.do(ctx, http.MethodPost, "/fraud-markers", c.medHeader(), body, http.StatusCreated, &out); err != nil {
		return "", err
	}
	return out.ID, nil
}

// CancelFraudMarker takes the marker out of the counters.
func (c *DictClient) CancelFraudMarker(ctx context.Context, id string) error {
	var out markerResponseXML
	return c.do(ctx, http.MethodPost, "/fraud-markers/"+url.PathEscape(id)+"/cancel", c.medHeader(),
		cancelMarkerXML{ID: id, Participant: c.ispb}, http.StatusOK, &out)
}

type listMarkersXML struct {
	IDs []string `xml:"FraudMarkers>FraudMarker>Id"`
}

// ListFraudMarkers returns the ids of the registered markers this participant made on a user (the first page).
func (c *DictClient) ListFraudMarkers(ctx context.Context, taxID string) ([]string, error) {
	q := url.Values{"Participant": {c.ispb}, "TaxIdNumber": {taxID}, "Status": {"REGISTERED"}}
	var out listMarkersXML
	err := c.do(ctx, http.MethodGet, "/fraud-markers?"+q.Encode(), c.medHeader(), nil, http.StatusOK, &out)
	return out.IDs, err
}
