// Package httpapi exposes the DICT service over HTTP/XML, in the Bacen spec format.
package httpapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"
	"io"
	"log/slog"
	"net/http"
	"time"

	"pixfake/mock/dict/internal/clock"
	"pixfake/mock/dict/internal/dict"
	"pixfake/mock/dict/internal/fault"
)

const (
	// BasePath is the API prefix, same as the real URL (…/api/v2).
	BasePath = "/api/v2"
	// ParticipantHeader identifies the calling institution. It replaces mTLS.
	ParticipantHeader = "X-Participant-ISPB"

	maxBodyBytes = 1 << 20
)

var badSignature, _ = otel.Meter("pixfake/mock/dict/httpapi").Int64Counter("signature.refused",
	metric.WithDescription("requests refused for their signature"))

type Server struct {
	svc    *dict.Service
	claims *dict.ClaimService
	log    *slog.Logger
	health func(context.Context) error
	now    func() time.Time
	faults *fault.Set
	extra  http.Handler // the control API, mounted under /mock/
	auth   Authenticator
	sig    Signatures
}

type Authenticator interface {
	Authorize(r *http.Request) (ispb string, err error)
}

func (s *Server) WithAuth(a Authenticator) *Server {
	s.auth = a
	return s
}

// Signatures checks what a participant signed and signs what the DICT answers.
type Signatures interface {
	VerifyMessage(ispb string, doc []byte) error
	SignResponse(doc []byte) ([]byte, error)
}

func (s *Server) WithSignatures(sig Signatures) *Server {
	s.sig = sig
	return s
}

// New creates the server. health is called on GET /healthz (it may be nil).
func New(svc *dict.Service, log *slog.Logger, health func(context.Context) error) *Server {
	return &Server{svc: svc, log: log, health: health, now: clock.Now}
}

// WithFaults makes the API apply the fault rules (429, 503, delays) that a test adds through the control API.
func (s *Server) WithFaults(f *fault.Set) *Server {
	s.faults = f
	return s
}

// WithControl mounts the control API (everything under /mock/). It is not part of the Bacen contract.
func (s *Server) WithControl(h http.Handler) *Server {
	s.extra = h
	return s
}

// handlerFunc returns the status and success body, or an error.
type handlerFunc func(r *http.Request, caller string) (status int, body any, err error)

func (s *Server) Handler() http.Handler { return s.build(true, true) }

func (s *Server) APIHandler() http.Handler { return s.build(false, true) }

func (s *Server) AdminHandler() http.Handler { return s.build(true, false) }

func (s *Server) build(admin, api bool) http.Handler {
	mux := http.NewServeMux()
	if admin {
		mux.HandleFunc("GET /healthz", s.healthz)
	}
	if api {
		s.routes(mux)
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		s.writeError(w, r, &dict.Error{Kind: dict.KindNotFound, Detail: "Resource does not exist"})
	})
	if admin && s.extra != nil {
		mux.Handle("/mock/", s.extra)
	}
	var h http.Handler = mux
	if s.faults != nil {
		h = s.faults.Middleware(h, []string{"/mock/", "/healthz", cidFilesPath}, func(w http.ResponseWriter, r *http.Request, status int) {
			kind := kindServiceUnavailable
			if status == http.StatusTooManyRequests {
				kind = kindTooManyRequests
			}
			s.writeError(w, r, &dict.Error{Kind: kind, Detail: "Simulated failure (control API)"})
		})
	}
	return s.recoverer(s.withCorrelationID(h))
}

func (s *Server) routes(mux *http.ServeMux) {
	mux.Handle("POST "+BasePath+"/entries", s.api(s.createEntry))
	mux.Handle("GET "+BasePath+"/entries/{Key}", s.api(s.getEntry))
	mux.Handle("PUT "+BasePath+"/entries/{Key}", s.api(s.updateEntry))
	mux.Handle("POST "+BasePath+"/entries/{Key}/delete", s.api(s.deleteEntry))
	mux.Handle("POST "+BasePath+"/keys/check", s.api(s.checkKeys))
	mux.Handle("POST "+BasePath+"/sync-verifications", s.api(s.createSyncVerification))
	mux.Handle("POST "+BasePath+"/cids/files", s.api(s.createCidSetFile))
	mux.Handle("GET "+BasePath+"/cids/files/{Id}", s.api(s.getCidSetFile))
	mux.Handle("GET "+BasePath+"/cids/events", s.api(s.listCidSetEvents))
	mux.Handle("GET "+BasePath+"/cids/entries/{Cid}", s.api(s.getEntryByCid))
	mux.HandleFunc("GET "+cidFilesPath+"{Id}", s.cidFileContent)

	mux.Handle("POST "+BasePath+"/infraction-reports", s.api(s.createInfractionReport))
	mux.Handle("GET "+BasePath+"/infraction-reports", s.api(s.listInfractionReports))
	mux.Handle("GET "+BasePath+"/infraction-reports/{InfractionReportId}", s.api(s.getInfractionReport))
	mux.Handle("PUT "+BasePath+"/infraction-reports/{InfractionReportId}", s.api(s.updateInfractionReport))
	mux.Handle("POST "+BasePath+"/infraction-reports/{InfractionReportId}/acknowledge", s.api(s.acknowledgeInfractionReport))
	mux.Handle("POST "+BasePath+"/infraction-reports/{InfractionReportId}/cancel", s.api(s.cancelInfractionReport))
	mux.Handle("POST "+BasePath+"/infraction-reports/{InfractionReportId}/close", s.api(s.closeInfractionReport))
	mux.Handle("POST "+BasePath+"/fraud-markers", s.api(s.createFraudMarker))
	mux.Handle("GET "+BasePath+"/fraud-markers", s.api(s.listFraudMarkers))
	mux.Handle("GET "+BasePath+"/fraud-markers/{FraudMarkerId}", s.api(s.getFraudMarker))
	mux.Handle("POST "+BasePath+"/fraud-markers/{FraudMarkerId}/cancel", s.api(s.cancelFraudMarker))
	if s.claims != nil {
		const claim = BasePath + "/claims/{ClaimId}"
		mux.Handle("POST "+BasePath+"/claims", s.api(s.createClaim))
		mux.Handle("GET "+BasePath+"/claims", s.api(s.listClaims))
		mux.Handle("GET "+claim, s.api(s.getClaim))
		mux.Handle("POST "+claim+"/acknowledge", s.api(s.acknowledgeClaim))
		mux.Handle("POST "+claim+"/confirm", s.api(s.confirmClaim))
		mux.Handle("POST "+claim+"/cancel", s.api(s.cancelClaim))
		mux.Handle("POST "+claim+"/complete", s.api(s.completeClaim))
	}
	mux.Handle("POST "+BasePath+"/refunds", s.api(s.createRefund))
	mux.Handle("GET "+BasePath+"/refunds", s.api(s.listRefunds))
	mux.Handle("GET "+BasePath+"/refunds/{RefundId}", s.api(s.getRefund))
	mux.Handle("POST "+BasePath+"/refunds/{RefundId}/cancel", s.api(s.cancelRefund))
	mux.Handle("POST "+BasePath+"/refunds/{RefundId}/close", s.api(s.closeRefund))
	mux.Handle("GET "+BasePath+"/persons/{TaxIdNumber}/statistics", s.api(s.getPersonStatistics))
	mux.Handle("GET "+BasePath+"/entries/{Key}/statistics", s.api(s.getEntryStatistics))
	const recovery = BasePath + "/funds-recoveries/{FundsRecoveryId}"
	mux.Handle("POST "+BasePath+"/funds-recoveries", s.api(s.createFundsRecovery))
	mux.Handle("GET "+recovery, s.api(s.getFundsRecovery))
	mux.Handle("PUT "+recovery, s.api(s.updateFundsRecovery))
	mux.Handle("POST "+recovery+"/tracking-graph", s.api(s.deprecatedRecoveryOperation))
	mux.Handle("GET "+recovery+"/tracking-graph", s.api(s.getTrackingGraph))
	mux.Handle("POST "+recovery+"/block", s.api(s.deprecatedRecoveryOperation))
	mux.Handle("GET "+recovery+"/infraction-reports", s.api(s.listFundsRecoveryReports))
	mux.Handle("POST "+recovery+"/refund", s.api(s.refundFundsRecovery))
	mux.Handle("GET "+recovery+"/refunds", s.api(s.listFundsRecoveryRefunds))
	mux.Handle("POST "+recovery+"/cancel", s.api(s.cancelFundsRecovery))
	mux.Handle("GET "+BasePath+"/event-notifications", s.api(s.listEventNotifications))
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

// api requires the institution identification header and translates the result or error into XML.
func (s *Server) api(fn handlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		caller := r.Header.Get(ParticipantHeader)
		if s.auth != nil {
			ispb, err := s.auth.Authorize(r)
			if err != nil {
				s.writeError(w, r, &dict.Error{Kind: dict.KindForbidden, Detail: "Client certificate not accepted: " + err.Error()})
				return
			}
			if caller != "" && caller != ispb {
				s.writeError(w, r, &dict.Error{Kind: dict.KindForbidden, Detail: ParticipantHeader + " does not match the ISPB of the client certificate"})
				return
			}
			caller = ispb
		}
		if !dict.ValidISPB(caller) {
			s.writeError(w, r, &dict.Error{
				Kind:   dict.KindForbidden,
				Detail: "Missing or invalid " + ParticipantHeader + " header",
			})
			return
		}
		if s.sig != nil && changesData(r) {
			if err := s.verifySignature(r, caller); err != nil {
				badSignature.Add(r.Context(), 1)
				s.writeError(w, r, &dict.Error{Kind: dict.KindSignatureInvalid, Detail: "Request signature not accepted: " + err.Error()})
				return
			}
		}
		status, body, err := fn(r, caller)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		s.writeXML(w, status, "application/xml", body)
	})
}

// changesData tells a request that includes or alters data, which must be signed, from a query, which need not be. The
// key check is a query sent as a POST.
func changesData(r *http.Request) bool {
	return r.Method != http.MethodGet && r.Method != http.MethodHead && r.URL.Path != BasePath+"/keys/check"
}

func (s *Server) verifySignature(r *http.Request, caller string) error {
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxBodyBytes))
	if err != nil {
		return err
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	return s.sig.VerifyMessage(caller, raw)
}

func (s *Server) writeError(w http.ResponseWriter, r *http.Request, err error) {
	var de *dict.Error
	if !errors.As(err, &de) {
		s.log.Error("unexpected error", "method", r.Method, "path", r.URL.Path, "error", err)
		de = &dict.Error{Kind: kindServiceUnavailable, Detail: "Unexpected error, try again later"}
		w.Header().Set("Retry-After", "1")
	}
	status, p := newProblem(de, correlationID(r.Context()))
	s.writeXML(w, status, "application/problem+xml", p)
}

func (s *Server) writeXML(w http.ResponseWriter, status int, contentType string, body any) {
	out, err := xml.MarshalIndent(body, "", "    ")
	if err != nil {
		s.log.Error("encode response", "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	doc := append([]byte(xml.Header), out...)
	if s.sig != nil {
		if doc, err = s.sig.SignResponse(doc); err != nil {
			s.log.Error("sign response", "error", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(doc)
}

func decodeXML(r *http.Request, v any) error {
	if err := xml.NewDecoder(io.LimitReader(r.Body, maxBodyBytes)).Decode(v); err != nil {
		return &dict.Error{Kind: dict.KindBadRequest, Detail: "Could not parse request body"}
	}
	return nil
}

// --- Middlewares ---

type ctxKey struct{}

func correlationID(ctx context.Context) string {
	id, _ := ctx.Value(ctxKey{}).(string)
	return id
}

func (s *Server) withCorrelationID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b [16]byte
		_, _ = rand.Read(b[:])
		ctx := context.WithValue(r.Context(), ctxKey{}, hex.EncodeToString(b[:]))
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r.WithContext(ctx))
		s.log.InfoContext(ctx, "request", "method", r.Method, "path", r.URL.Path, "status", rec.status,
			"duration", time.Since(start), "correlation_id", correlationID(ctx))
	})
}

func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				s.log.ErrorContext(r.Context(), "panic", "panic", rec, "path", r.URL.Path)
				w.WriteHeader(http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}
