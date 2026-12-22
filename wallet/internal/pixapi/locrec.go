package pixapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"pixfake/wallet/internal/automatic"
	"pixfake/wallet/internal/locrec"
)

// Locations are the locations of the recurrences offered by composite QR code (package locrec).
type Locations interface {
	URL(l locrec.Location) string
	Create(ctx context.Context, accountID string) (locrec.Location, error)
	Get(ctx context.Context, accountID string, id int64) (locrec.Location, error)
	ByRec(ctx context.Context, recID string) (locrec.Location, bool, error)
	List(ctx context.Context, accountID string, from, to time.Time, limit, offset int) ([]locrec.Location, int, error)
	Link(ctx context.Context, accountID string, id int64, recID string) error
	Unlink(ctx context.Context, accountID string, id int64) (locrec.Location, error)
	Offer(ctx context.Context, accountID string, r automatic.Recurrence, txID string) (journey, code string, err error)
	Payload(ctx context.Context, token string) (string, error)
}

// WithLocRec serves /locrec and the journeys of a composite QR code on /rec. It needs WithRecurrences.
func (s *Server) WithLocRec(l Locations) *Server {
	s.locrec = l
	return s
}

const locRecInvalid = "PayloadLocationRecOperacaoInvalida"

type locRecView struct {
	ID       int64     `json:"id"`
	Location string    `json:"location"`
	Criacao  time.Time `json:"criacao"`
	IDRec    string    `json:"idRec,omitempty"`
}

func (s *Server) locRecView(l locrec.Location) locRecView {
	return locRecView{ID: l.ID, Location: s.locrec.URL(l), Criacao: l.CreatedAt.UTC(), IDRec: l.RecID}
}

type dadosQR struct {
	Jornada       string `json:"jornada"`
	PixCopiaECola string `json:"pixCopiaECola"`
}

func (s *Server) locRecFailed(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, locrec.ErrNotFound):
		problem(w, http.StatusNotFound, "PayloadLocationRecNaoEncontrado", "Location não encontrada.", "no location with that id")
	case errors.Is(err, locrec.ErrInvalid):
		problem(w, http.StatusBadRequest, locRecInvalid, "Operação inválida.", err.Error())
	default:
		internal(w, r, err)
	}
}

func (s *Server) postLocRec(w http.ResponseWriter, r *http.Request, accountID string) {
	l, err := s.locrec.Create(r.Context(), accountID)
	if err != nil {
		s.locRecFailed(w, r, err)
		return
	}
	write(w, http.StatusCreated, s.locRecView(l))
}

func locationID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		problem(w, http.StatusNotFound, "PayloadLocationRecNaoEncontrado", "Location não encontrada.", "id is a number")
	}
	return id, err == nil
}

func (s *Server) getLocRec(w http.ResponseWriter, r *http.Request, accountID string) {
	id, ok := locationID(w, r)
	if !ok {
		return
	}
	l, err := s.locrec.Get(r.Context(), accountID, id)
	if err != nil {
		s.locRecFailed(w, r, err)
		return
	}
	write(w, http.StatusOK, s.locRecView(l))
}

func (s *Server) unlinkLocRec(w http.ResponseWriter, r *http.Request, accountID string) {
	id, ok := locationID(w, r)
	if !ok {
		return
	}
	l, err := s.locrec.Unlink(r.Context(), accountID, id)
	if err != nil {
		s.locRecFailed(w, r, err)
		return
	}
	write(w, http.StatusOK, s.locRecView(l))
}

func (s *Server) listLocRec(w http.ResponseWriter, r *http.Request, accountID string) {
	p, ok := parseRange(w, r.URL.Query(), "PayloadLocationRecConsultaInvalida")
	if !ok {
		return
	}
	list, total, err := s.locrec.List(r.Context(), accountID, p.Inicio, p.Fim, p.Paginacao.ItensPorPagina, p.offset())
	if err != nil {
		internal(w, r, err)
		return
	}
	p.paginate(total)
	out := struct {
		Parametros listParams   `json:"parametros"`
		Loc        []locRecView `json:"loc"`
	}{Parametros: p, Loc: []locRecView{}}
	for _, l := range list {
		out.Loc = append(out.Loc, s.locRecView(l))
	}
	write(w, http.StatusOK, out)
}

func (s *Server) recLocation(w http.ResponseWriter, r *http.Request) {
	token, err := s.locrec.Payload(r.Context(), r.PathValue("token"))
	switch {
	case errors.Is(err, locrec.ErrNotFound):
		problem(w, http.StatusNotFound, "RecPayloadNaoEncontrado", "Recorrência não encontrada.", "no recurrence at this location")
	case err != nil:
		internal(w, r, err)
	default:
		w.Header().Set("Content-Type", "application/jose")
		_, _ = w.Write([]byte(token))
	}
}
