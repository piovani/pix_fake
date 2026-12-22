package httpapi_test

import (
	"net/http"
	"testing"
)

// Whatever a participant sends to an XML handler is answered, never with a server error (a panic becomes a 500).
func FuzzRequests(f *testing.F) {
	const uuid = "a946d533-7f22-42a5-9a9b-e87cd55c0f4d"
	endpoints := [][2]string{
		{http.MethodPost, "/entries"},
		{http.MethodPut, "/entries/+5561988880000"},
		{http.MethodPost, "/entries/+5561988880000/delete"},
		{http.MethodPost, "/keys/check"},
		{http.MethodPost, "/sync-verifications"},
		{http.MethodPost, "/cids/files"},
		{http.MethodPost, "/claims"},
		{http.MethodPost, "/claims/" + uuid + "/acknowledge"},
		{http.MethodPost, "/claims/" + uuid + "/confirm"},
		{http.MethodPost, "/claims/" + uuid + "/cancel"},
		{http.MethodPost, "/claims/" + uuid + "/complete"},
		{http.MethodPost, "/infraction-reports"},
		{http.MethodPut, "/infraction-reports/" + uuid},
		{http.MethodPost, "/infraction-reports/" + uuid + "/acknowledge"},
		{http.MethodPost, "/infraction-reports/" + uuid + "/cancel"},
		{http.MethodPost, "/infraction-reports/" + uuid + "/close"},
		{http.MethodPost, "/fraud-markers"},
		{http.MethodPost, "/fraud-markers/" + uuid + "/cancel"},
		{http.MethodPost, "/refunds"},
		{http.MethodPost, "/refunds/" + uuid + "/cancel"},
		{http.MethodPost, "/refunds/" + uuid + "/close"},
		{http.MethodPost, "/funds-recoveries"},
		{http.MethodPut, "/funds-recoveries/" + uuid},
	}
	for i := range endpoints {
		for _, body := range []string{createReq, updateReq, deleteReq, checkReq} {
			f.Add(uint8(i), body)
		}
	}
	h := newHandler()
	f.Fuzz(func(t *testing.T, endpoint uint8, body string) {
		e := endpoints[int(endpoint)%len(endpoints)]
		if r := do(t, h, e[0], base+e[1], body, nil); r.status >= http.StatusInternalServerError {
			t.Fatalf("%s %s = %d\n%s\nbody: %q", e[0], e[1], r.status, r.body, body)
		}
	})
}

// Found by the fuzzer: the RequestId of a deleted entry answered 503.
func TestCreateAfterDeleteWithTheSameRequestID(t *testing.T) {
	h := newHandler()
	do(t, h, http.MethodPost, base+"/entries", createReq, nil).wantStatus(t, http.StatusCreated)
	do(t, h, http.MethodPost, base+"/entries/+5561988880000/delete", deleteReq, nil).wantStatus(t, http.StatusOK)
	do(t, h, http.MethodPost, base+"/entries", createReq, nil).wantStatus(t, http.StatusCreated)
}
