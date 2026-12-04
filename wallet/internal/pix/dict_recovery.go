package pix

import (
	"context"
	"encoding/xml"
	"net/http"
	"net/url"
	"time"
)

// Funds recovery (recuperação de valores) of the MED: the payer's participant asks the DICT to follow the money of a
// fraud from the payment reported (the root) through the accounts it went on to. The DICT draws the tracking graph and
// opens a report on each transaction of it at once (the AUTOMATED flow); once they are all analysed the creator asks
// for the refunds. The DICT tells the participants involved through event notifications.

type FundsRecovery struct {
	ID                string
	RootTransactionID string
	SituationType     string
	Details           string
	// CREATED, TRACKED, AWAITING_ANALYSIS, ANALYSED, REFUNDING, COMPLETED, CANCELLED
	Status   string
	Reporter string // ISPB of the participant that created it
	Modified time.Time
}

type NewFundsRecovery struct {
	RootTransactionID string // EndToEndId of a payment the wallet made
	SituationType     string
	Details           string
	ContactEmail      string // of the participant, for the counterparties
	ContactPhone      string
}

// The events of the DICT, all about a funds recovery.
const (
	EventRecoveryAnalysed  = "FUNDS_RECOVERY_ANALYSED"  // to the creator: every report was analysed
	EventRecoveryCompleted = "FUNDS_RECOVERY_COMPLETED" // to the creator: every refund was closed
	EventRecoveryUpdated   = "FUNDS_RECOVERY_INFORMATION_UPDATED"
	EventRecoveryCancelled = "FUNDS_RECOVERY_CANCELLED"
)

type Event struct {
	ID         int64 // increasing
	Type       string
	EntityType string // FUNDS_RECOVERY
	EntityID   string
	Time       time.Time
}

type EventsPage struct {
	Events     []Event
	HasMore    bool
	NextCursor string
}

// CreateFundsRecovery opens a funds recovery on a payment the wallet made, with the default graph parameters. There is
// one per root transaction, ever: another is a 400 FundsRecoveryForTransactionAlreadyExists.
func (c *DictClient) CreateFundsRecovery(ctx context.Context, f NewFundsRecovery) (FundsRecovery, error) {
	body := createRecoveryXML{Participant: c.ispb}
	body.Recovery = recoveryXML{
		FlowType: "AUTOMATED", RootTransactionID: f.RootTransactionID, SituationType: f.SituationType, ReportDetails: f.Details,
		Contact: &contactXML{Email: f.ContactEmail, Phone: f.ContactPhone},
	}
	var out recoveryResponseXML
	if err := c.do(ctx, http.MethodPost, "/funds-recoveries", c.medHeader(), body, http.StatusCreated, &out); err != nil {
		return FundsRecovery{}, err
	}
	return out.Recovery.recovery()
}

func (c *DictClient) GetFundsRecovery(ctx context.Context, id string) (FundsRecovery, error) {
	var out recoveryResponseXML
	if err := c.do(ctx, http.MethodGet, "/funds-recoveries/"+url.PathEscape(id), c.medHeader(), nil, http.StatusOK, &out); err != nil {
		return FundsRecovery{}, err
	}
	return out.Recovery.recovery()
}

// RefundFundsRecovery asks for the refunds of an ANALYSED funds recovery: one on each transaction whose report was
// agreed. With none it is COMPLETED at once.
func (c *DictClient) RefundFundsRecovery(ctx context.Context, id string) (FundsRecovery, error) {
	return c.recoveryAction(ctx, id, "refund", "RefundFundsRecoveryRequest")
}

// CancelFundsRecovery gives a funds recovery up, with its reports and open refunds. Repeating it is harmless.
func (c *DictClient) CancelFundsRecovery(ctx context.Context, id string) (FundsRecovery, error) {
	return c.recoveryAction(ctx, id, "cancel", "CancelFundsRecoveryRequest")
}

func (c *DictClient) recoveryAction(ctx context.Context, id, action, root string) (FundsRecovery, error) {
	body := recoveryActionXML{XMLName: xmlName(root), Participant: c.ispb, ID: id}
	var out recoveryResponseXML
	if err := c.do(ctx, http.MethodPost, "/funds-recoveries/"+url.PathEscape(id)+"/"+action, c.medHeader(), body, http.StatusOK, &out); err != nil {
		return FundsRecovery{}, err
	}
	return out.Recovery.recovery()
}

// FundsRecoveryRefunds lists the refunds a funds recovery of the wallet asked for.
func (c *DictClient) FundsRecoveryRefunds(ctx context.Context, id string) ([]Refund, error) {
	var out listRecoveryRefundsXML
	if err := c.do(ctx, http.MethodGet, "/funds-recoveries/"+url.PathEscape(id)+"/refunds", c.medHeader(), nil, http.StatusOK, &out); err != nil {
		return nil, err
	}
	refunds := make([]Refund, 0, len(out.Refunds))
	for _, r := range out.Refunds {
		f, err := r.refund()
		if err != nil {
			return nil, err
		}
		refunds = append(refunds, f)
	}
	return refunds, nil
}

func (c *DictClient) GetInfractionReport(ctx context.Context, id string) (InfractionReport, error) {
	var out reportResponseXML
	if err := c.do(ctx, http.MethodGet, "/infraction-reports/"+url.PathEscape(id), c.medHeader(), nil, http.StatusOK, &out); err != nil {
		return InfractionReport{}, err
	}
	return out.Report.report()
}

// ListEventNotifications lists the wallet's events of the last 7 days, oldest first, from cursor (empty: the first
// page). The DICT gives a cursor only when there is a next page.
func (c *DictClient) ListEventNotifications(ctx context.Context, cursor string) (EventsPage, error) {
	q := url.Values{"Participant": {c.ispb}}
	if cursor != "" {
		q.Set("Cursor", cursor)
	}
	var out listEventsXML
	if err := c.do(ctx, http.MethodGet, "/event-notifications?"+q.Encode(), c.medHeader(), nil, http.StatusOK, &out); err != nil {
		return EventsPage{}, err
	}
	page := EventsPage{HasMore: out.HasMore, NextCursor: out.NextCursor}
	for _, e := range out.Events {
		at, err := parseMEDTime(e.Timestamp)
		if err != nil {
			return EventsPage{}, err
		}
		page.Events = append(page.Events, Event{ID: e.ID, Type: e.Event, EntityType: e.EntityType, EntityID: e.EntityID, Time: at})
	}
	return page, nil
}

type contactXML struct {
	Email string `xml:"Email"`
	Phone string `xml:"Phone"`
}

type recoveryXML struct {
	FlowType            string      `xml:"FlowType,omitempty"`
	RootTransactionID   string      `xml:"RootTransactionId"`
	SituationType       string      `xml:"SituationType"`
	ReportDetails       string      `xml:"ReportDetails,omitempty"`
	Contact             *contactXML `xml:"ContactInformation,omitempty"`
	ID                  string      `xml:"Id,omitempty"`
	Status              string      `xml:"Status,omitempty"`
	ReporterParticipant string      `xml:"ReporterParticipant,omitempty"`
	LastModified        string      `xml:"LastModified,omitempty"`
}

func (r recoveryXML) recovery() (FundsRecovery, error) {
	modified, err := parseMEDTime(r.LastModified)
	if err != nil {
		return FundsRecovery{}, err
	}
	return FundsRecovery{
		ID: r.ID, RootTransactionID: r.RootTransactionID, SituationType: r.SituationType, Details: r.ReportDetails, Status: r.Status,
		Reporter: r.ReporterParticipant, Modified: modified,
	}, nil
}

type createRecoveryXML struct {
	XMLName     xml.Name    `xml:"CreateFundsRecoveryRequest"`
	Participant string      `xml:"Participant"`
	Recovery    recoveryXML `xml:"FundsRecovery"`
}

type recoveryActionXML struct {
	XMLName     xml.Name
	Participant string `xml:"Participant"`
	ID          string `xml:"FundsRecoveryId"`
}

type recoveryResponseXML struct {
	Recovery recoveryXML `xml:"FundsRecovery"`
}

type listRecoveryRefundsXML struct {
	Refunds []refundXML `xml:"Refunds>Refund"`
}

type eventXML struct {
	ID         int64  `xml:"Id"`
	Event      string `xml:"Event"`
	EntityType string `xml:"EntityType"`
	EntityID   string `xml:"EntityId"`
	Timestamp  string `xml:"Timestamp"`
}

type listEventsXML struct {
	HasMore    bool       `xml:"HasMoreElements"`
	NextCursor string     `xml:"NextCursor"`
	Events     []eventXML `xml:"EventNotifications>EventNotification"`
}
