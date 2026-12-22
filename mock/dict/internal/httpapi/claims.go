package httpapi

import (
	"encoding/xml"
	"net/http"

	"pixfake/mock/dict/internal/dict"
)

// WithClaims serves /claims.
func (s *Server) WithClaims(c *dict.ClaimService) *Server {
	s.claims = c
	return s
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
	ResolutionPeriodEnd *isoTime   `xml:"ResolutionPeriodEnd,omitempty"`
	CompletionPeriodEnd *isoTime   `xml:"CompletionPeriodEnd,omitempty"`
	LastModified        *isoTime   `xml:"LastModified,omitempty"`
	ConfirmReason       string     `xml:"ConfirmReason,omitempty"`
	CancelReason        string     `xml:"CancelReason,omitempty"`
	CancelledBy         string     `xml:"CancelledBy,omitempty"`
}

func claimToXML(c dict.Claim) claimXML {
	out := claimXML{
		Type: string(c.Type), Key: c.Key, KeyType: string(c.KeyType),
		ClaimerAccount: accountXML{Participant: c.ClaimerAccount.Participant, Branch: c.ClaimerAccount.Branch,
			AccountNumber: c.ClaimerAccount.AccountNumber, AccountType: string(c.ClaimerAccount.Type),
			OpeningDate: isoTime(c.ClaimerAccount.OpeningDate)},
		Claimer: ownerXML{Type: string(c.Claimer.Type), TaxIDNumber: c.Claimer.TaxID, Name: c.Claimer.Name,
			TradeName: c.Claimer.TradeName},
		DonorParticipant: c.DonorParticipant, ID: c.ID, Status: string(c.Status),
		ResolutionPeriodEnd: at(c.ResolutionPeriodEnd), LastModified: at(c.LastModified),
		ConfirmReason: string(c.ConfirmReason), CancelReason: string(c.CancelReason), CancelledBy: c.CancelledBy,
	}
	if c.Type == dict.ClaimOwnership {
		out.CompletionPeriodEnd = at(c.CompletionPeriodEnd)
	}
	return out
}

type createClaimRequest struct {
	XMLName xml.Name `xml:"CreateClaimRequest"`
	Claim   claimXML `xml:"Claim"`
}

// claimOperationRequest is the body of the four operations on a claim.
type claimOperationRequest struct {
	ClaimID     string `xml:"ClaimId"`
	Participant string `xml:"Participant"`
	Reason      string `xml:"Reason"`
	RequestID   string `xml:"RequestId"`
}

type claimResponse struct {
	XMLName xml.Name
	header
	Claim             claimXML `xml:"Claim"`
	EntryCreationDate *isoTime `xml:"EntryCreationDate,omitempty"`
	KeyOwnershipDate  *isoTime `xml:"KeyOwnershipDate,omitempty"`
}

func (s *Server) claimResponse(r *http.Request, root string, status int, c dict.Claim, err error) (int, any, error) {
	if err != nil {
		return 0, nil, err
	}
	return status, claimResponse{XMLName: xml.Name{Local: root}, header: s.newHeader(r), Claim: claimToXML(c)}, nil
}

func (s *Server) createClaim(r *http.Request, caller string) (int, any, error) {
	var req createClaimRequest
	if err := decodeXML(r, &req); err != nil {
		return 0, nil, err
	}
	c, err := s.claims.Create(r.Context(), caller, dict.CreateClaimInput{
		Type: dict.ClaimType(req.Claim.Type), Key: req.Claim.Key, KeyType: dict.KeyType(req.Claim.KeyType),
		Account: accountFromXML(req.Claim.ClaimerAccount), Claimer: ownerFromXML(req.Claim.Claimer),
	})
	return s.claimResponse(r, "CreateClaimResponse", http.StatusCreated, c, err)
}

func (s *Server) getClaim(r *http.Request, caller string) (int, any, error) {
	c, err := s.claims.Get(r.Context(), caller, r.PathValue("ClaimId"))
	return s.claimResponse(r, "GetClaimResponse", http.StatusOK, c, err)
}

// claimOperation reads the body of an operation, which names the claim of the path and the participant making it.
func claimOperation(r *http.Request, caller string) (claimOperationRequest, error) {
	var req claimOperationRequest
	if err := decodeXML(r, &req); err != nil {
		return req, err
	}
	if err := sameID(req.ClaimID, r.PathValue("ClaimId")); err != nil {
		return req, err
	}
	if req.Participant != caller {
		return req, &dict.Error{Kind: dict.KindForbidden, Detail: "Participant must be the participant making the request"}
	}
	return req, nil
}

func (s *Server) acknowledgeClaim(r *http.Request, caller string) (int, any, error) {
	req, err := claimOperation(r, caller)
	if err != nil {
		return 0, nil, err
	}
	c, err := s.claims.Acknowledge(r.Context(), caller, req.ClaimID)
	return s.claimResponse(r, "AcknowledgeClaimResponse", http.StatusOK, c, err)
}

func (s *Server) confirmClaim(r *http.Request, caller string) (int, any, error) {
	req, err := claimOperation(r, caller)
	if err != nil {
		return 0, nil, err
	}
	c, err := s.claims.Confirm(r.Context(), caller, req.ClaimID, dict.Reason(req.Reason))
	return s.claimResponse(r, "ConfirmClaimResponse", http.StatusOK, c, err)
}

func (s *Server) cancelClaim(r *http.Request, caller string) (int, any, error) {
	req, err := claimOperation(r, caller)
	if err != nil {
		return 0, nil, err
	}
	c, err := s.claims.Cancel(r.Context(), caller, req.ClaimID, dict.Reason(req.Reason))
	return s.claimResponse(r, "CancelClaimResponse", http.StatusOK, c, err)
}

func (s *Server) completeClaim(r *http.Request, caller string) (int, any, error) {
	req, err := claimOperation(r, caller)
	if err != nil {
		return 0, nil, err
	}
	c, err := s.claims.Complete(r.Context(), caller, req.ClaimID, req.RequestID)
	status, body, err := s.claimResponse(r, "CompleteClaimResponse", http.StatusOK, c, err)
	if err != nil {
		return status, body, err
	}
	resp := body.(claimResponse)
	resp.EntryCreationDate, resp.KeyOwnershipDate = at(c.EntryCreationDate), at(c.KeyOwnershipDate)
	return status, resp, nil
}

type listClaimsResponse struct {
	XMLName xml.Name `xml:"ListClaimsResponse"`
	header
	HasMoreElements bool `xml:"HasMoreElements"`
	Claims          struct {
		Claim []claimXML `xml:"Claim"`
	} `xml:"Claims"`
}

func (s *Server) listClaims(r *http.Request, caller string) (int, any, error) {
	q := &query{r: r}
	in := dict.ListClaimsInput{
		Participant: q.str("Participant"), Type: dict.ClaimType(q.str("Type")),
		ModifiedAfter: q.instant("ModifiedAfter"), ModifiedBefore: q.instant("ModifiedBefore"), Limit: q.integer("Limit"),
	}
	donor, claimer := q.boolean("IsDonor"), q.boolean("IsClaimer")
	q.boolean("IncludeIndirectParticipants")
	in.Donor, in.Claimer = donor != nil && *donor, claimer != nil && *claimer
	for _, st := range q.list("Status") {
		in.Status = append(in.Status, dict.ClaimStatus(st))
	}
	if err := q.err(); err != nil {
		return 0, nil, err
	}
	list, more, err := s.claims.List(r.Context(), caller, in)
	if err != nil {
		return 0, nil, err
	}
	resp := listClaimsResponse{header: s.newHeader(r), HasMoreElements: more}
	for _, c := range list {
		resp.Claims.Claim = append(resp.Claims.Claim, claimToXML(c))
	}
	return http.StatusOK, resp, nil
}
