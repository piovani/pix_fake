package httpapi

import (
	"encoding/xml"
	"net/http"

	"pixfake/mock/dict/internal/dict"
)

const problemTypeBase = "https://dict.pi.rsfn.net.br/api/v2/error/"

// kindServiceUnavailable does not exist as a dict.Kind: unexpected errors become 503.
const kindServiceUnavailable dict.Kind = "ServiceUnavailable"

// kindTooManyRequests is the 429 of the fault simulation; the mock never rate limits on its own.
const kindTooManyRequests dict.Kind = "TooManyRequests"

var problems = map[dict.Kind]struct {
	status int
	title  string
}{
	dict.KindBadRequest:            {http.StatusBadRequest, "Bad Request"},
	dict.KindEntryInvalid:          {http.StatusBadRequest, "Entry is invalid"},
	dict.KindBookTransfer:          {http.StatusBadRequest, "Entry cannot be queried for a book transfer"},
	dict.KindAccountTypeInvalid:    {http.StatusBadRequest, "Account type is invalid"},
	dict.KindRequestIDAlreadyUsed:  {http.StatusBadRequest, "RequestId already used"},
	dict.KindSignatureInvalid:      {http.StatusBadRequest, "Request signature is invalid"},
	dict.KindForbidden:             {http.StatusForbidden, "Forbidden"},
	dict.KindNotFound:              {http.StatusNotFound, "Not found"},
	dict.KindConflict:              {http.StatusConflict, "Conflict"},
	dict.KindReportInvalid:         {http.StatusBadRequest, "InfractionReport is invalid"},
	dict.KindReportOperation:       {http.StatusBadRequest, "InfractionReport operation is invalid"},
	dict.KindRefundOperation:       {http.StatusBadRequest, "Refund operation is invalid"},
	dict.KindClaimInvalid:          {http.StatusBadRequest, "Claim is invalid"},
	dict.KindClaimKeyNotFound:      {http.StatusBadRequest, "Claim key not found"},
	dict.KindClaimTypeInconsistent: {http.StatusBadRequest, "Claim type is inconsistent"},
	dict.KindClaimExists:           {http.StatusConflict, "Claim already exists for key"},
	dict.KindClaimOperation:        {http.StatusConflict, "Claim operation is invalid"},
	dict.KindClaimResolutionPeriod: {http.StatusConflict, "Claim resolution period has not ended"},
	dict.KindClaimCompletionPeriod: {http.StatusConflict, "Claim completion period has not ended"},
	dict.KindClaimEntryExists:      {http.StatusConflict, "Claim resulting entry already exists"},
	dict.KindEntryLockedByClaim:    {http.StatusBadRequest, "Entry is locked by claim"},
	dict.KindDeprecated:            {http.StatusGone, "Deprecated resource"},
	dict.KindRecoveryInvalid:       {http.StatusBadRequest, "FundsRecovery is invalid"},
	dict.KindRecoveryOperation:     {http.StatusBadRequest, "FundsRecovery operation is invalid"},
	dict.KindRecoveryExists:        {http.StatusBadRequest, "FundsRecovery for transaction already exists"},
	dict.KindRecoveryNotEligible:   {http.StatusBadRequest, "FundsRecovery transaction is not eligible"},
	dict.KindRecoveryNotIndexed:    {http.StatusBadRequest, "FundsRecovery transaction is not indexed"},
	dict.KindRecoveryGraphInvalid:  {http.StatusBadRequest, "FundsRecovery tracking graph parameter is invalid"},
	kindServiceUnavailable:         {http.StatusServiceUnavailable, "Service Unavailable"},
	kindTooManyRequests:            {http.StatusTooManyRequests, "Too Many Requests"},
}

// problemXML follows RFC 7807 in XML, as in the spec's Problem schema.
type problemXML struct {
	XMLName       xml.Name       `xml:"urn:ietf:rfc:7807 problem"`
	Type          string         `xml:"type"`
	Title         string         `xml:"title"`
	Status        int            `xml:"status"`
	Detail        string         `xml:"detail,omitempty"`
	CorrelationID string         `xml:"correlationId,omitempty"`
	Violations    *violationsXML `xml:"violations,omitempty"`
}

type violationsXML struct {
	Violation []violationXML `xml:"violation"`
}

type violationXML struct {
	Reason   string `xml:"reason"`
	Value    string `xml:"value,omitempty"`
	Property string `xml:"property,omitempty"`
	Min      string `xml:"minParameterValue,omitempty"`
	Max      string `xml:"maxParameterValue,omitempty"`
}

func newProblem(e *dict.Error, correlationID string) (int, problemXML) {
	info := problems[e.Kind]
	p := problemXML{
		Type:          problemTypeBase + string(e.Kind),
		Title:         info.title,
		Status:        info.status,
		Detail:        e.Detail,
		CorrelationID: correlationID,
	}
	if len(e.Violations) > 0 {
		p.Violations = &violationsXML{}
		for _, v := range e.Violations {
			p.Violations.Violation = append(p.Violations.Violation,
				violationXML{Reason: v.Reason, Value: v.Value, Property: v.Property, Min: v.Min, Max: v.Max})
		}
	}
	return info.status, p
}
