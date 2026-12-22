package control

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"pixfake/mock/sta/internal/fault"
	"pixfake/mock/sta/internal/sta"
)

type Resetter interface {
	Reset(ctx context.Context) error
}

type Control struct {
	Store  Resetter
	Svc    *sta.Service
	Reseed func(ctx context.Context) error
	Faults *fault.Set
}

func New(store Resetter, svc *sta.Service, reseed func(ctx context.Context) error, faults *fault.Set) *Control {
	if faults == nil {
		faults = &fault.Set{}
	}
	return &Control{Store: store, Svc: svc, Reseed: reseed, Faults: faults}
}

func (c *Control) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /mock/certificates", c.certificates)
	mux.HandleFunc("POST /mock/reset", c.reset)
	mux.HandleFunc("POST /mock/sweep", c.sweep)
	mux.HandleFunc("PUT /mock/crl", c.putCRL)
	mux.HandleFunc("POST /mock/notices", c.announce)
	mux.HandleFunc("GET /mock/faults", c.listFaults)
	mux.HandleFunc("POST /mock/faults", c.addFault)
	mux.HandleFunc("DELETE /mock/faults", c.clearFaults)
	mux.HandleFunc("DELETE /mock/faults/{id}", c.removeFault)
	mux.HandleFunc("/mock/", func(w http.ResponseWriter, r *http.Request) {
		fail(w, http.StatusNotFound, "no such control endpoint: "+r.URL.Path)
	})
	return mux
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func fail(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}

func (c *Control) certificates(w http.ResponseWriter, r *http.Request) {
	list, err := c.Svc.Certificates(r.Context(), r.URL.Query().Get("ispb"), sta.Status(r.URL.Query().Get("status")))
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	if list == nil {
		list = []sta.Certificate{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"certificates": list})
}

func (c *Control) reset(w http.ResponseWriter, r *http.Request) {
	if err := c.Store.Reset(r.Context()); err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	if c.Reseed != nil {
		if err := c.Reseed(r.Context()); err != nil {
			fail(w, http.StatusInternalServerError, fmt.Sprintf("the data was removed but the seed data could not be loaded: %v", err))
			return
		}
	}
	c.Faults.Clear()
	c.Svc.ClearNotices()
	w.WriteHeader(http.StatusNoContent)
}

func (c *Control) announce(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Serial      string    `json:"serial"`
		Message     string    `json:"message"`
		EffectiveAt time.Time `json:"effectiveAt"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	n, err := c.Svc.Announce(r.Context(), in.Serial, in.Message, in.EffectiveAt)
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, n)
}

func (c *Control) sweep(w http.ResponseWriter, r *http.Request) {
	res, err := c.Svc.Sweep(r.Context())
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (c *Control) putCRL(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := c.Svc.LoadCRL(r.Context(), data); err != nil {
		fail(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *Control) listFaults(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"faults": c.Faults.List()})
}

func (c *Control) addFault(w http.ResponseWriter, r *http.Request) {
	var rule fault.Rule
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rule); err != nil {
		fail(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	id, err := c.Faults.Add(rule)
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id})
}

func (c *Control) clearFaults(w http.ResponseWriter, r *http.Request) {
	c.Faults.Clear()
	w.WriteHeader(http.StatusNoContent)
}

func (c *Control) removeFault(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || !c.Faults.Remove(id) {
		fail(w, http.StatusNotFound, "no such fault")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
