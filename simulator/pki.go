package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

func (s *sim) dictCall(ctx context.Context, path string, body []byte, ispb string) (int, []byte, error) {
	return s.world.DICT.Call(ctx, http.MethodPost, path, body, ispb)
}

// certificates lists what the STA holds, with the deactivation proposals.
func (s *sim) certificates(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	var out struct {
		Certificates json.RawMessage `json:"certificates"`
		Proposals    json.RawMessage `json:"proposals"`
	}
	// each answer is an object with one of the two fields
	for _, read := range []struct{ path, token string }{
		{"/mock/certificates", ""},
		{"/spbweb/api/v1/deactivation-proposals", s.cfg.STAProponent},
	} {
		code, body, err := s.call(ctx, http.MethodGet, s.cfg.STA+read.path, nil, bearer(read.token))
		if err == nil && code == http.StatusOK {
			err = json.Unmarshal(body, &out)
		}
		if err != nil || code != http.StatusOK {
			fail(w, http.StatusBadGateway, fmt.Errorf("the STA answered %d: %v", code, err))
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func bearer(token string) map[string]string {
	if token == "" {
		return nil
	}
	return map[string]string{"Authorization": "Bearer " + token, "Content-Type": "application/json"}
}

// propose asks for the deactivation of a certificate, as the proponent.
func (s *sim) propose(w http.ResponseWriter, r *http.Request) {
	s.sta(w, r, "/spbweb/api/v1/certificates/"+url.PathEscape(r.PathValue("serial"))+"/deactivation-proposals", s.cfg.STAProponent)
}

// decide approves or rejects a proposal, as the operator that confirms.
func (s *sim) decide(w http.ResponseWriter, r *http.Request) {
	verb := r.PathValue("verb")
	if verb != "approve" && verb != "reject" {
		fail(w, http.StatusNotFound, fmt.Errorf("unknown decision %q", verb))
		return
	}
	s.sta(w, r, "/spbweb/api/v1/deactivation-proposals/"+url.PathEscape(r.PathValue("id"))+"/"+verb, s.cfg.STAConfirmer)
}

func (s *sim) sta(w http.ResponseWriter, r *http.Request, path, token string) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	in, _ := io.ReadAll(io.LimitReader(r.Body, 1<<12))
	if len(in) == 0 {
		in = []byte("{}")
	}
	code, out, err := s.call(ctx, http.MethodPost, s.cfg.STA+path, in, bearer(token))
	if err != nil {
		fail(w, http.StatusBadGateway, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = w.Write(out)
}
