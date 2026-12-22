package contract_test

import (
	"context"
	"regexp"
	"testing"
	"time"

	"pixfake/mock/dict/internal/dict"
	"pixfake/mock/dict/internal/httpapi"
)

var claimID = regexp.MustCompile(`<Id>([^<]+)</Id>`)

func TestSpecClaims(t *testing.T) {
	sp := loadSpec(t)
	s := newServer(t)
	const holder, requester = "99000002", "99000001"
	const phone, email, person, other = "+5561988887777", "maria@example.com", "11122233396", "52998224725"
	add := func(key string, kt dict.KeyType, participant, taxID, requestID string) {
		t.Helper()
		if _, err := s.svc.CreateEntry(context.Background(), participant, dict.CreateEntryInput{
			Entry: dict.Entry{Key: key, KeyType: kt,
				Account: dict.Account{Participant: participant, Branch: "0001", AccountNumber: "12345", Type: dict.AccountChecking,
					OpeningDate: time.Date(2020, 1, 10, 3, 0, 0, 0, time.UTC)},
				Owner: dict.Owner{Type: dict.NaturalPerson, TaxID: taxID, Name: "Maria Silva"}},
			Reason: dict.ReasonUserRequested, RequestID: requestID,
		}); err != nil {
			t.Fatal(err)
		}
	}
	add(phone, dict.KeyPhone, holder, other, "11111111-1111-4111-8111-111111111111")
	add(email, dict.KeyEmail, holder, person, "22222222-2222-4222-8222-222222222222")

	as := func(p string) map[string]string {
		return map[string]string{httpapi.ParticipantHeader: p, "PI-RequestingParticipant": p}
	}
	body := func(typ, key, keyType, participant string) string {
		return `<CreateClaimRequest><Claim><Type>` + typ + `</Type><Key>` + key + `</Key><KeyType>` + keyType + `</KeyType>` +
			`<ClaimerAccount><Participant>` + participant + `</Participant><Branch>0001</Branch><AccountNumber>0007654321</AccountNumber>` +
			`<AccountType>CACC</AccountType><OpeningDate>2010-01-10T03:00:00Z</OpeningDate></ClaimerAccount>` +
			`<Claimer><Type>NATURAL_PERSON</Type><TaxIdNumber>` + person + `</TaxIdNumber><Name>Maria Silva</Name></Claimer></Claim></CreateClaimRequest>`
	}
	op := func(name, id, participant, reason string) string {
		extra := ""
		if name == "Complete" {
			extra = `<RequestId>` + dict.NewEVP() + `</RequestId>`
		} else if reason != "" {
			extra = `<Reason>` + reason + `</Reason>`
		}
		return `<` + name + `ClaimRequest><ClaimId>` + id + `</ClaimId><Participant>` + participant + `</Participant>` + extra + `</` + name + `ClaimRequest>`
	}
	send := func(name, method, spec, path, reqBody, caller string, want int) []byte {
		t.Helper()
		r := s.do(method, path, reqBody, as(caller))
		if r.status != want {
			t.Fatalf("%s: status = %d, want %d\n%s", name, r.status, want, r.body)
		}
		conforms(t, sp, method, spec, r)
		return r.body
	}
	open := func(typ, key, keyType string) string {
		t.Helper()
		m := claimID.FindSubmatch(send("open "+typ, "POST", "/claims", "/claims", body(typ, key, keyType, requester), requester, 201))
		if m == nil {
			t.Fatal("no claim id")
		}
		return string(m[1])
	}
	act := func(name, verb, id, caller, reason string, want int) {
		t.Helper()
		send(name, "POST", "/claims/{ClaimId}/"+verb, "/claims/"+id+"/"+verb,
			op(map[string]string{"acknowledge": "Acknowledge", "confirm": "Confirm", "cancel": "Cancel", "complete": "Complete"}[verb], id, caller, reason),
			caller, want)
	}

	send("ownership of an e-mail", "POST", "/claims", "/claims", body("OWNERSHIP", email, "EMAIL", requester), requester, 400)
	send("portability of another person's key", "POST", "/claims", "/claims", body("PORTABILITY", phone, "PHONE", requester), requester, 400)
	send("claim of a free key", "POST", "/claims", "/claims", body("PORTABILITY", "free@example.com", "EMAIL", requester), requester, 400)

	port := open("PORTABILITY", email, "EMAIL")
	send("second claim", "POST", "/claims", "/claims", body("PORTABILITY", email, "EMAIL", requester), requester, 409)
	send("delete a claimed key", "POST", "/entries/{Key}/delete", "/entries/"+email+"/delete",
		`<DeleteEntryRequest><Key>`+email+`</Key><Participant>`+holder+`</Participant><Reason>USER_REQUESTED</Reason></DeleteEntryRequest>`, holder, 400)
	send("get", "GET", "/claims/{ClaimId}", "/claims/"+port, "", holder, 200)
	send("get by a third", "GET", "/claims/{ClaimId}", "/claims/"+port, "", "12345678", 404)
	act("acknowledge as claimer", "acknowledge", port, requester, "", 403)
	act("confirm before acknowledging", "confirm", port, holder, "USER_REQUESTED", 409)
	act("acknowledge", "acknowledge", port, holder, "", 200)
	act("acknowledge again", "acknowledge", port, holder, "", 200)
	act("complete before confirming", "complete", port, requester, "", 409)
	act("confirm", "confirm", port, holder, "USER_REQUESTED", 200)
	act("donor cancels a confirmed portability", "cancel", port, holder, "USER_REQUESTED", 409)
	complete := op("Complete", port, requester, "")
	send("complete", "POST", "/claims/{ClaimId}/complete", "/claims/"+port+"/complete", complete, requester, 200)
	send("complete again", "POST", "/claims/{ClaimId}/complete", "/claims/"+port+"/complete", complete, requester, 200)
	if e, err := s.svc.GetEntry(context.Background(), email); err != nil || e.Account.Participant != requester {
		t.Fatalf("entry after the portability = %+v, %v", e.Account, err)
	}

	own := open("OWNERSHIP", phone, "PHONE")
	act("default cancel too early", "cancel", own, requester, "DEFAULT_OPERATION", 409)
	act("donor cancels for the user", "cancel", own, holder, "USER_REQUESTED", 403)
	act("acknowledge ownership", "acknowledge", own, holder, "", 200)
	act("default confirm too early", "confirm", own, holder, "DEFAULT_OPERATION", 409)
	time.Sleep(claimPeriod)
	act("default confirm", "confirm", own, holder, "DEFAULT_OPERATION", 200)
	act("complete ownership", "complete", own, requester, "", 200)

	list := send("list", "GET", "/claims", "/claims?Participant="+holder+"&IsDonor=true&Status=COMPLETED&Limit=1", "", holder, 200)
	if !regexp.MustCompile(`<HasMoreElements>true</HasMoreElements>`).Match(list) {
		t.Fatalf("list = %s", list)
	}
	send("list of another", "GET", "/claims", "/claims?Participant="+holder, "", requester, 403)
}
