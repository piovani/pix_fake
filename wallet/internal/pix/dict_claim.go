package pix

import (
	"context"
	"encoding/xml"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Claim types and statuses of the DICT.
const (
	ClaimOwnership   = "OWNERSHIP"
	ClaimPortability = "PORTABILITY"

	ClaimOpen      = "OPEN"
	ClaimWaiting   = "WAITING_RESOLUTION"
	ClaimConfirmed = "CONFIRMED"
	ClaimCancelled = "CANCELLED"
	ClaimCompleted = "COMPLETED"
)

// Claim is a claim of a key, as the DICT shows it to its donor and its claimer.
type Claim struct {
	ID                  string
	Type                string
	Key                 string
	KeyType             KeyType
	Account             Account // the claimer's
	Claimer             Owner
	DonorParticipant    string
	Status              string
	ResolutionPeriodEnd time.Time
	CompletionPeriodEnd time.Time // ownership claims only
	LastModified        time.Time
	CancelledBy         string
}

type claimXML struct {
	Type                string     `xml:"Type"`
	Key                 string     `xml:"Key"`
	KeyType             string     `xml:"KeyType"`
	ClaimerAccount      accountXML `xml:"ClaimerAccount"`
	Claimer             ownerXML   `xml:"Claimer"`
	DonorParticipant    string     `xml:"DonorParticipant,omitempty"`
	ID                  string     `xml:"Id,omitempty"`
	Status              string     `xml:"Status,omitempty"`
	ResolutionPeriodEnd string     `xml:"ResolutionPeriodEnd,omitempty"`
	CompletionPeriodEnd string     `xml:"CompletionPeriodEnd,omitempty"`
	LastModified        string     `xml:"LastModified,omitempty"`
	CancelledBy         string     `xml:"CancelledBy,omitempty"`
}

func (c claimXML) claim() (Claim, error) {
	out := Claim{ID: c.ID, Type: c.Type, Key: c.Key, KeyType: KeyType(c.KeyType), DonorParticipant: c.DonorParticipant,
		Status: c.Status, CancelledBy: c.CancelledBy,
		Account: Account{Participant: c.ClaimerAccount.Participant, Branch: c.ClaimerAccount.Branch,
			AccountNumber: c.ClaimerAccount.AccountNumber, AccountType: AccountType(c.ClaimerAccount.AccountType),
			OpeningDate: time.Time(c.ClaimerAccount.OpeningDate)},
		Claimer: Owner{Type: PersonType(c.Claimer.Type), TaxIDNumber: c.Claimer.TaxIDNumber, Name: c.Claimer.Name}}
	for _, f := range []struct {
		raw string
		to  *time.Time
	}{{c.ResolutionPeriodEnd, &out.ResolutionPeriodEnd}, {c.CompletionPeriodEnd, &out.CompletionPeriodEnd}, {c.LastModified, &out.LastModified}} {
		if f.raw == "" {
			continue
		}
		t, err := time.Parse(time.RFC3339, f.raw)
		if err != nil {
			return Claim{}, err
		}
		*f.to = t
	}
	return out, nil
}

type claimResponseXML struct {
	Claim claimXML `xml:"Claim"`
}

type createClaimXML struct {
	XMLName xml.Name `xml:"CreateClaimRequest"`
	Claim   claimXML `xml:"Claim"`
}

type claimOperationXML struct {
	XMLName     xml.Name
	ClaimID     string `xml:"ClaimId"`
	Participant string `xml:"Participant"`
	Reason      string `xml:"Reason,omitempty"`
	RequestID   string `xml:"RequestId,omitempty"`
}

func (c *DictClient) claim(ctx context.Context, method, path string, body any, want int) (Claim, error) {
	var out claimResponseXML
	if err := c.do(ctx, method, path, nil, body, want, &out); err != nil {
		return Claim{}, err
	}
	return out.Claim.claim()
}

// CreateClaim claims a key to one of the participant's accounts.
func (c *DictClient) CreateClaim(ctx context.Context, claimType, key string, kt KeyType, a Account, o Owner) (Claim, error) {
	body := createClaimXML{Claim: claimXML{Type: claimType, Key: key, KeyType: string(kt), ClaimerAccount: a.toXML(), Claimer: o.toXML()}}
	return c.claim(ctx, http.MethodPost, "/claims", body, http.StatusCreated)
}

func (c *DictClient) GetClaim(ctx context.Context, id string) (Claim, error) {
	return c.claim(ctx, http.MethodGet, "/claims/"+url.PathEscape(id), nil, http.StatusOK)
}

// ClaimerClaims lists the claims this participant made that are not over.
func (c *DictClient) ClaimerClaims(ctx context.Context) ([]Claim, error) {
	return c.claims(ctx, "IsClaimer", ClaimOpen, ClaimWaiting, ClaimConfirmed)
}

// DonorClaims lists the claims on keys this participant holds, in the given statuses, oldest change first.
func (c *DictClient) DonorClaims(ctx context.Context, statuses ...string) ([]Claim, error) {
	return c.claims(ctx, "IsDonor", statuses...)
}

func (c *DictClient) claims(ctx context.Context, side string, statuses ...string) ([]Claim, error) {
	q := url.Values{"Participant": {c.ispb}, side: {"true"}, "Status": {strings.Join(statuses, ",")}, "Limit": {"1000"}}
	var out struct {
		Claims []claimXML `xml:"Claims>Claim"`
	}
	if err := c.do(ctx, http.MethodGet, "/claims?"+q.Encode(), nil, nil, http.StatusOK, &out); err != nil {
		return nil, err
	}
	claims := make([]Claim, 0, len(out.Claims))
	for _, x := range out.Claims {
		claim, err := x.claim()
		if err != nil {
			return nil, err
		}
		claims = append(claims, claim)
	}
	return claims, nil
}

func (c *DictClient) operate(ctx context.Context, id, verb, root, reason, requestID string) (Claim, error) {
	body := claimOperationXML{XMLName: xml.Name{Local: root}, ClaimID: id, Participant: c.ispb, Reason: reason, RequestID: requestID}
	return c.claim(ctx, http.MethodPost, "/claims/"+url.PathEscape(id)+"/"+verb, body, http.StatusOK)
}

func (c *DictClient) AcknowledgeClaim(ctx context.Context, id string) (Claim, error) {
	return c.operate(ctx, id, "acknowledge", "AcknowledgeClaimRequest", "", "")
}

func (c *DictClient) ConfirmClaim(ctx context.Context, id, reason string) (Claim, error) {
	return c.operate(ctx, id, "confirm", "ConfirmClaimRequest", reason, "")
}

func (c *DictClient) CancelClaim(ctx context.Context, id, reason string) (Claim, error) {
	return c.operate(ctx, id, "cancel", "CancelClaimRequest", reason, "")
}

func (c *DictClient) CompleteClaim(ctx context.Context, id, requestID string) (Claim, error) {
	return c.operate(ctx, id, "complete", "CompleteClaimRequest", "", requestID)
}
