// Package httpapi is the provider's API and the control API of the mock. The contract is the project's own: there is no
// Bacen specification for notifications.
package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"pixfake/mock/notification/internal/notification"
)

// fault makes the next Count sends fail with Status, or take DelayMS before they are answered.
type fault struct {
	Status  int `json:"status,omitempty"`
	Count   int `json:"count"`
	DelayMS int `json:"delayMs,omitempty"`
}

type Server struct {
	store notification.Store
	now   func() time.Time

	mu    sync.Mutex
	fault fault
}

func New(store notification.Store, control bool) http.Handler {
	s := &Server{store: store, now: time.Now}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") })
	mux.HandleFunc("POST /notifications", s.send)
	if control {
		mux.HandleFunc("GET /mock/notifications", s.list)
		mux.HandleFunc("GET /mock/faults", s.getFault)
		mux.HandleFunc("POST /mock/faults", s.setFault)
		mux.HandleFunc("POST /mock/reset", s.reset)
	}
	return mux
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

type problem struct {
	Error string `json:"error"`
}

func read(w http.ResponseWriter, r *http.Request, into any) bool {
	d := json.NewDecoder(io.LimitReader(r.Body, 1<<16))
	d.DisallowUnknownFields()
	if err := d.Decode(into); err != nil {
		reply(w, http.StatusBadRequest, problem{"the body is a JSON object of the fields of the contract"})
		return false
	}
	return true
}

func (s *Server) takeFault() fault {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.fault
	if s.fault.Count > 0 {
		s.fault.Count--
		return f
	}
	return fault{}
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	slog.ErrorContext(r.Context(), "store", "error", err)
	reply(w, http.StatusInternalServerError, problem{"internal error"})
}

// send answers 201 when the notification is new and 200 when it was already there.
func (s *Server) send(w http.ResponseWriter, r *http.Request) {
	f := s.takeFault()
	if f.DelayMS > 0 {
		select {
		case <-time.After(time.Duration(f.DelayMS) * time.Millisecond):
		case <-r.Context().Done():
			return
		}
	}
	if f.Status != 0 {
		reply(w, f.Status, problem{"failure asked through the control API"})
		return
	}
	var n notification.Notification
	if !read(w, r, &n) {
		return
	}
	n.ReceivedAt = s.now().UTC()
	if err := n.Validate(); errors.Is(err, notification.ErrInvalid) {
		reply(w, http.StatusBadRequest, problem{err.Error()})
		return
	}
	added, err := s.store.Add(r.Context(), n)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	status := http.StatusOK
	if added {
		status = http.StatusCreated
	}
	reply(w, status, map[string]string{"id": n.ID})
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.List(r.Context(), r.URL.Query().Get("accountId"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	reply(w, http.StatusOK, map[string]any{"notifications": list})
}

func (s *Server) setFault(w http.ResponseWriter, r *http.Request) {
	var f fault
	if !read(w, r, &f) {
		return
	}
	if f.Count < 0 || f.DelayMS < 0 || f.DelayMS > 60000 || (f.Status != 0 && (f.Status < 400 || f.Status > 599)) {
		reply(w, http.StatusBadRequest, problem{"count and delayMs are not negative, status is 4xx or 5xx"})
		return
	}
	s.mu.Lock()
	s.fault = f
	s.mu.Unlock()
	reply(w, http.StatusOK, f)
}

// getFault says how many failures are still to happen.
func (s *Server) getFault(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	reply(w, http.StatusOK, s.fault)
}

func (s *Server) reset(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.fault = fault{}
	s.mu.Unlock()
	if err := s.store.Reset(r.Context()); err != nil {
		s.fail(w, r, err)
		return
	}
	reply(w, http.StatusOK, map[string]any{})
}
