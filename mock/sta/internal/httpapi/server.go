package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"pixfake/mock/sta/internal/fault"
	"pixfake/mock/sta/internal/sta"
)

const (
	FilesPath    = "/api/v1/sta/files/"
	PublishPath  = "/api/v1/download/pub/cert/"
	SPBWebPath   = "/spbweb/api/v1"
	maxBodyBytes = 1 << 20
)

type Server struct {
	svc    *sta.Service
	log    *slog.Logger
	health func(context.Context) error
	faults *fault.Set
	extra  http.Handler
}

func New(svc *sta.Service, log *slog.Logger, health func(context.Context) error) *Server {
	return &Server{svc: svc, log: log, health: health}
}

func (s *Server) WithFaults(f *fault.Set) *Server {
	s.faults = f
	return s
}

func (s *Server) WithControl(h http.Handler) *Server {
	s.extra = h
	return s
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.healthz)
	mux.HandleFunc("POST "+FilesPath+"{code}", s.upload)

	mux.HandleFunc("GET "+PublishPath+"participants/{ispb}", s.publish(func(r *http.Request) (sta.File, error) {
		return s.svc.ParticipantPEM(r.Context(), r.PathValue("ispb"))
	}))
	mux.HandleFunc("GET "+PublishPath+"bacen", s.publish(func(r *http.Request) (sta.File, error) {
		return s.svc.BacenPEM(r.Context())
	}))
	mux.HandleFunc("GET "+PublishPath+"comunicados", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"notices": s.svc.Notices()})
	})
	mux.HandleFunc("GET "+PublishPath+"ativados.zip", s.publish(func(r *http.Request) (sta.File, error) {
		return s.svc.ActiveZip(r.Context(), r.URL.Query().Get("code"))
	}))
	qrcPath := "certqrc.zip"
	if s.svc.Env() == "t" {
		qrcPath = "certqrc-h.zip"
	}
	mux.HandleFunc("GET "+PublishPath+qrcPath, s.publish(func(r *http.Request) (sta.File, error) {
		return s.svc.QRCodeZip(r.Context())
	}))

	mux.HandleFunc("GET "+SPBWebPath+"/participants/{ispb}/ips", s.operator(s.listIPs))
	mux.HandleFunc("POST "+SPBWebPath+"/participants/{ispb}/ips", s.operator(s.addIP))
	mux.HandleFunc("DELETE "+SPBWebPath+"/participants/{ispb}/ips/{ip...}", s.operator(s.removeIP))
	mux.HandleFunc("POST "+SPBWebPath+"/certificates/{serial}/deactivation-proposals", s.operator(s.propose))
	mux.HandleFunc("GET "+SPBWebPath+"/deactivation-proposals", s.operator(s.listProposals))
	mux.HandleFunc("POST "+SPBWebPath+"/deactivation-proposals/{id}/approve", s.operator(s.decide(true)))
	mux.HandleFunc("POST "+SPBWebPath+"/deactivation-proposals/{id}/reject", s.operator(s.decide(false)))
	mux.HandleFunc("GET "+SPBWebPath+"/audit", s.operator(s.audit))

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "resource does not exist"})
	})
	if s.extra != nil {
		mux.Handle("/mock/", s.extra)
	}
	var h http.Handler = mux
	if s.faults != nil {
		h = s.faults.Middleware(h, []string{"/mock/", "/healthz"}, func(w http.ResponseWriter, _ *http.Request, status int) {
			writeJSON(w, status, map[string]string{"error": "simulated failure (control API)"})
		})
	}
	return s.recoverer(h)
}

func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				s.log.Error("panic", "path", r.URL.Path, "value", v)
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	if s.health != nil {
		if err := s.health(r.Context()); err != nil {
			s.log.Error("health check failed", "error", err)
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
	}
	_, _ = io.WriteString(w, "ok")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	var rej *sta.Rejection
	var e *sta.Error
	switch {
	case errors.As(err, &rej):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": sta.MessageRejected, "rule": rej.Rule, "reason": rej.Reason})
	case errors.As(err, &e):
		status := map[sta.Kind]int{sta.KindInvalid: 400, sta.KindForbidden: 403, sta.KindNotFound: 404, sta.KindConflict: 409}[e.Kind]
		writeJSON(w, status, map[string]string{"error": e.Msg})
	default:
		s.log.Error("unexpected error", "method", r.Method, "path", r.URL.Path, "error", err)
		w.Header().Set("Retry-After", "1")
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "unexpected error, try again later"})
	}
}

func readBody(r *http.Request) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r.Body, maxBodyBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxBodyBytes {
		return nil, errors.New("body too large")
	}
	return data, nil
}

func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	data, err := readBody(r)
	if err != nil {
		s.fail(w, r, &sta.Error{Kind: sta.KindInvalid, Msg: err.Error()})
		return
	}
	res, err := s.svc.Upload(r.Context(), r.PathValue("code"), data)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": res.Message, "certificate": res.Certificate})
}

func (s *Server) publish(get func(*http.Request) (sta.File, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		f, err := get(r)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		w.Header().Set("Content-Type", f.ContentType)
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("ETag", `"`+etag(f.Body)+`"`)
		http.ServeContent(w, r, f.Name, f.ModTime, bytes.NewReader(f.Body))
	}
}

type operatorHandler func(w http.ResponseWriter, r *http.Request, op sta.Operator)

func (s *Server) operator(h operatorHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		op, known := s.svc.Authenticate(token)
		if !ok || !known {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "missing or unknown operator token"})
			return
		}
		h(w, r, op)
	}
}

func decode(r *http.Request, v any) error {
	data, err := readBody(r)
	if err != nil {
		return &sta.Error{Kind: sta.KindInvalid, Msg: err.Error()}
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, v); err != nil {
		return &sta.Error{Kind: sta.KindInvalid, Msg: "could not parse the JSON body"}
	}
	return nil
}

func (s *Server) listIPs(w http.ResponseWriter, r *http.Request, _ sta.Operator) {
	ips, err := s.svc.IPs(r.Context(), r.PathValue("ispb"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ispb": r.PathValue("ispb"), "ips": ips})
}

func (s *Server) addIP(w http.ResponseWriter, r *http.Request, op sta.Operator) {
	var body struct {
		IP string `json:"ip"`
	}
	if err := decode(r, &body); err != nil {
		s.fail(w, r, err)
		return
	}
	ip, err := s.svc.AddIP(r.Context(), op, r.PathValue("ispb"), body.IP)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"ispb": r.PathValue("ispb"), "ip": ip})
}

func (s *Server) removeIP(w http.ResponseWriter, r *http.Request, op sta.Operator) {
	if err := s.svc.RemoveIP(r.Context(), op, r.PathValue("ispb"), r.PathValue("ip")); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) propose(w http.ResponseWriter, r *http.Request, op sta.Operator) {
	var body struct {
		Justification string `json:"justification"`
	}
	if err := decode(r, &body); err != nil {
		s.fail(w, r, err)
		return
	}
	p, err := s.svc.Propose(r.Context(), op, r.PathValue("serial"), body.Justification)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

func (s *Server) listProposals(w http.ResponseWriter, r *http.Request, _ sta.Operator) {
	list, err := s.svc.Proposals(r.Context(), r.URL.Query().Get("status"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"proposals": nonNil(list)})
}

func (s *Server) decide(approve bool) operatorHandler {
	return func(w http.ResponseWriter, r *http.Request, op sta.Operator) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			s.fail(w, r, &sta.Error{Kind: sta.KindInvalid, Msg: "the proposal id must be a number"})
			return
		}
		p, err := s.svc.Decide(r.Context(), op, id, approve)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, p)
	}
}

func (s *Server) audit(w http.ResponseWriter, r *http.Request, _ sta.Operator) {
	list, err := s.svc.Audit(r.Context(), r.URL.Query().Get("kind"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": nonNil(list)})
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
