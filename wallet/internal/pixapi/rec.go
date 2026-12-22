package pixapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"pixfake/wallet/internal/locrec"
	"time"

	"pixfake/wallet/internal/automatic"
	"pixfake/wallet/internal/cob"
)

// The receiver's side of the Pix Automático: recurrences (/rec), the requests for the payer to confirm them (/solicrec)
// and their charges (/cobr, in cobr.go).

type Recurrences interface {
	CreateRecurrence(ctx context.Context, accountID string, in automatic.RecurrenceInput) (automatic.Recurrence, error)
	Recurrence(ctx context.Context, accountID, id string) (automatic.Recurrence, []automatic.RecurrenceRequest, error)
	Recurrences(ctx context.Context, q automatic.RecurrenceQuery) ([]automatic.Recurrence, int, error)
	CancelRecurrence(ctx context.Context, accountID, id string) (automatic.Recurrence, error)
	CreateRequest(ctx context.Context, accountID string, in automatic.RequestInput) (automatic.RecurrenceRequest, automatic.Recurrence, error)
	Request(ctx context.Context, accountID, id string) (automatic.RecurrenceRequest, automatic.Recurrence, error)
	CreateCharge(ctx context.Context, accountID, txID string, in automatic.ChargeInput) (automatic.RecurringCharge, error)
	Charge(ctx context.Context, accountID, txID string) (automatic.RecurringCharge, error)
	Charges(ctx context.Context, q automatic.ChargeQuery) ([]automatic.RecurringCharge, int, error)
	CancelCharge(ctx context.Context, accountID, txID string) (automatic.RecurringCharge, error)
}

// WithRecurrences serves /rec, /solicrec and /cobr.
func (s *Server) WithRecurrences(r Recurrences) *Server {
	s.recurrences = r
	return s
}

func (s *Server) recurrenceRoutes(mux *http.ServeMux) {
	if s.recurrences == nil {
		return
	}
	s.handle(mux, "POST /api/v2/rec", "rec.write", s.postRec)
	s.handle(mux, "GET /api/v2/rec/{idRec}", "rec.read", s.getRec)
	s.handle(mux, "PATCH /api/v2/rec/{idRec}", "rec.write", s.patchRec)
	s.handle(mux, "GET /api/v2/rec", "rec.read", s.listRec)
	s.handle(mux, "POST /api/v2/solicrec", "solicrec.write", s.postSolicRec)
	s.handle(mux, "GET /api/v2/solicrec/{idSolicRec}", "solicrec.read", s.getSolicRec)
	s.handle(mux, "PUT /api/v2/cobr/{txid}", "cobr.write", s.putCobR)
	s.handle(mux, "POST /api/v2/cobr", "cobr.write", s.postCobR)
	s.handle(mux, "GET /api/v2/cobr/{txid}", "cobr.read", s.getCobR)
	s.handle(mux, "PATCH /api/v2/cobr/{txid}", "cobr.write", s.patchCobR)
	s.handle(mux, "GET /api/v2/cobr", "cobr.read", s.listCobR)
}

type pessoaRec struct {
	CPF  string `json:"cpf,omitempty"`
	CNPJ string `json:"cnpj,omitempty"`
	Nome string `json:"nome"`
}

func pessoaOf(taxID, name string) pessoaRec {
	if len(taxID) == 11 {
		return pessoaRec{CPF: taxID, Nome: name}
	}
	return pessoaRec{CNPJ: taxID, Nome: name}
}

type recVinculo struct {
	Objeto   string    `json:"objeto,omitempty"`
	Contrato string    `json:"contrato"`
	Devedor  pessoaRec `json:"devedor"`
}

type recCalendario struct {
	DataInicial   string `json:"dataInicial"`
	DataFinal     string `json:"dataFinal,omitempty"`
	Periodicidade string `json:"periodicidade"`
}

type recValor struct {
	ValorRec             string `json:"valorRec,omitempty"`
	ValorMinimoRecebedor string `json:"valorMinimoRecebedor,omitempty"`
}

type atualizacao struct {
	Status string `json:"status"`
	Data   string `json:"data"`
}

type rejeicaoRec struct {
	Codigo    string `json:"codigo"`
	Descricao string `json:"descricao"`
}

type cancelamentoRec struct {
	Solicitante string `json:"solicitante"`
	Codigo      string `json:"codigo"`
	Descricao   string `json:"descricao"`
}

type encerramento struct {
	Rejeicao     *rejeicaoRec     `json:"rejeicao,omitempty"`
	Cancelamento *cancelamentoRec `json:"cancelamento,omitempty"`
}

type recView struct {
	IDRec               string        `json:"idRec"`
	Vinculo             recVinculo    `json:"vinculo"`
	Calendario          recCalendario `json:"calendario"`
	Valor               *recValor     `json:"valor,omitempty"`
	PoliticaRetentativa string        `json:"politicaRetentativa"`
	Recebedor           struct {
		CNPJ     string `json:"cnpj"`
		Nome     string `json:"nome"`
		Convenio string `json:"convenio,omitempty"`
	} `json:"recebedor"`
	Pagador *struct {
		ISPBParticipante string `json:"ispbParticipante"`
		CPF              string `json:"cpf,omitempty"`
		CNPJ             string `json:"cnpj,omitempty"`
		CodMun           string `json:"codMun,omitempty"`
	} `json:"pagador,omitempty"`
	Status       string         `json:"status"`
	Atualizacao  []atualizacao  `json:"atualizacao"`
	Encerramento *encerramento  `json:"encerramento,omitempty"`
	Solicitacao  []solicRecView `json:"solicitacao,omitempty"`
	Loc          *locRecView    `json:"loc,omitempty"`
	DadosQR      *dadosQR       `json:"dadosQR,omitempty"`
	Ativacao     struct {
		TipoJornada  string `json:"tipoJornada"`
		DadosJornada *struct {
			TxID string `json:"txid"`
		} `json:"dadosJornada,omitempty"`
	} `json:"ativacao"`
}

func history(list []automatic.Update) []atualizacao {
	out := []atualizacao{}
	for _, u := range list {
		out = append(out, atualizacao{Status: u.Status, Data: u.At.UTC().Format(time.RFC3339Nano)})
	}
	return out
}

func closingOf(c *automatic.Closing) *encerramento {
	switch {
	case c == nil:
		return nil
	case c.Rejection:
		return &encerramento{Rejeicao: &rejeicaoRec{Codigo: c.Code, Descricao: c.Detail}}
	}
	return &encerramento{Cancelamento: &cancelamentoRec{Solicitante: c.By, Codigo: c.Code, Descricao: c.Detail}}
}

func valorOf(r automatic.Recurrence) *recValor {
	switch {
	case r.AmountCents > 0:
		return &recValor{ValorRec: cob.Amount(r.AmountCents)}
	case r.FloorCents > 0:
		return &recValor{ValorMinimoRecebedor: cob.Amount(r.FloorCents)}
	}
	return nil
}

func recViewOf(r automatic.Recurrence, requests []automatic.RecurrenceRequest) recView {
	v := recView{
		IDRec: r.ID, Vinculo: recVinculo{Objeto: r.Object, Contrato: r.Contract, Devedor: pessoaOf(r.DebtorTaxID, r.DebtorName)},
		Calendario:          recCalendario{DataInicial: r.FirstDate, DataFinal: r.FinalDate, Periodicidade: r.Frequency},
		Valor:               valorOf(r),
		PoliticaRetentativa: r.RetryPolicy, Status: r.Status, Atualizacao: history(r.History), Encerramento: closingOf(r.Closing),
	}
	v.Recebedor.CNPJ, v.Recebedor.Nome, v.Recebedor.Convenio = r.CreditorTaxID, r.CreditorName, r.Agreement
	if r.PayerISPB != "" {
		v.Pagador = &struct {
			ISPBParticipante string `json:"ispbParticipante"`
			CPF              string `json:"cpf,omitempty"`
			CNPJ             string `json:"cnpj,omitempty"`
			CodMun           string `json:"codMun,omitempty"`
		}{ISPBParticipante: r.PayerISPB, CodMun: r.PayerCity}
		p := pessoaOf(r.PayerTaxID, "")
		v.Pagador.CPF, v.Pagador.CNPJ = p.CPF, p.CNPJ
	}
	v.Ativacao.TipoJornada = r.Journey
	if r.JourneyTxID != "" {
		v.Ativacao.DadosJornada = &struct {
			TxID string `json:"txid"`
		}{r.JourneyTxID}
	}
	for _, req := range requests {
		v.Solicitacao = append(v.Solicitacao, solicRecViewOf(req, r, false))
	}
	return v
}

// The parts of RecSolicitada; loc and ativacao belong to the journeys of a QR code, not served here.
type recBody struct {
	Vinculo *struct {
		Objeto   string `json:"objeto"`
		Contrato string `json:"contrato"`
		Devedor  *struct {
			CPF  string `json:"cpf"`
			CNPJ string `json:"cnpj"`
			Nome string `json:"nome"`
		} `json:"devedor"`
	} `json:"vinculo"`
	Calendario *recCalendario `json:"calendario"`
	Valor      *struct {
		ValorRec             *string `json:"valorRec"`
		ValorMinimoRecebedor *string `json:"valorMinimoRecebedor"`
	} `json:"valor"`
	PoliticaRetentativa string `json:"politicaRetentativa"`
	Recebedor           *struct {
		Convenio string `json:"convenio"`
	} `json:"recebedor"`
	Loc      json.RawMessage `json:"loc"`
	Ativacao json.RawMessage `json:"ativacao"`
}

const recInvalid = "RecOperacaoInvalida"

func (s *Server) postRec(w http.ResponseWriter, r *http.Request, accountID string) {
	var b recBody
	if !decode(w, r, &b, recInvalid) {
		return
	}
	switch {
	case b.Vinculo == nil || b.Vinculo.Devedor == nil:
		problem(w, http.StatusBadRequest, recInvalid, "Recorrência inválida.", "vinculo with contrato and devedor is required")
		return
	case b.Calendario == nil:
		problem(w, http.StatusBadRequest, recInvalid, "Recorrência inválida.", "calendario with dataInicial and periodicidade is required")
		return
	case b.Vinculo.Devedor.CPF != "" && b.Vinculo.Devedor.CNPJ != "":
		problem(w, http.StatusBadRequest, recInvalid, "Recorrência inválida.", "vinculo.devedor has a cpf or a cnpj, not both")
		return
	case len(b.Ativacao) > 0:
		problem(w, http.StatusBadRequest, recInvalid, "Recorrência inválida.",
			"ativacao is not taken: the journey follows from how the recurrence is confirmed")
		return
	}
	// loc is checked before the recurrence is made: the location must be a free one of the account
	var loc int64
	if len(b.Loc) > 0 {
		if s.locrec == nil || json.Unmarshal(b.Loc, &loc) != nil || loc <= 0 {
			problem(w, http.StatusBadRequest, recInvalid, "Recorrência inválida.", "loc is the id of a location of /locrec")
			return
		}
		l, err := s.locrec.Get(r.Context(), accountID, loc)
		if errors.Is(err, locrec.ErrNotFound) || (err == nil && l.RecID != "") {
			problem(w, http.StatusBadRequest, recInvalid, "Recorrência inválida.", "loc is a free location of the account")
			return
		}
		if err != nil {
			internal(w, r, err)
			return
		}
	}
	in := automatic.RecurrenceInput{
		DebtorTaxID: b.Vinculo.Devedor.CPF + b.Vinculo.Devedor.CNPJ, DebtorName: b.Vinculo.Devedor.Nome,
		Contract: b.Vinculo.Contrato, Object: b.Vinculo.Objeto, Frequency: b.Calendario.Periodicidade,
		FirstDate: b.Calendario.DataInicial, FinalDate: b.Calendario.DataFinal, RetryPolicy: b.PoliticaRetentativa,
	}
	if b.Recebedor != nil {
		in.Agreement = b.Recebedor.Convenio
	}
	if b.Valor != nil {
		for src, dst := range map[*string]*int64{b.Valor.ValorRec: &in.AmountCents, b.Valor.ValorMinimoRecebedor: &in.FloorCents} {
			if src == nil {
				continue
			}
			c, err := cents(*src)
			if err != nil || c == 0 {
				problem(w, http.StatusBadRequest, recInvalid, "Recorrência inválida.", "valor.valorRec and valor.valorMinimoRecebedor are amounts above zero, like 10.50")
				return
			}
			*dst = c
		}
	}
	rec, err := s.recurrences.CreateRecurrence(r.Context(), accountID, in)
	if err != nil {
		s.recError(w, r, err)
		return
	}
	if loc > 0 {
		if err := s.locrec.Link(r.Context(), accountID, loc, rec.ID); err != nil {
			s.locRecFailed(w, r, err)
			return
		}
	}
	s.writeRec(w, r, http.StatusCreated, accountID, rec, nil, "")
}

func (s *Server) getRec(w http.ResponseWriter, r *http.Request, accountID string) {
	txID := r.URL.Query().Get("txid")
	rec, requests, err := s.recurrences.Recurrence(r.Context(), accountID, r.PathValue("idRec"))
	if err != nil {
		s.recError(w, r, err)
		return
	}
	s.writeRec(w, r, http.StatusOK, accountID, rec, requests, txID)
}

// writeRec answers with a recurrence, its location and, while it can still be confirmed, the composite QR code.
func (s *Server) writeRec(w http.ResponseWriter, r *http.Request, status int, accountID string, rec automatic.Recurrence,
	requests []automatic.RecurrenceRequest, txID string) {
	view := recViewOf(rec, requests)
	var l locrec.Location
	found := false
	if s.locrec != nil {
		var err error
		if l, found, err = s.locrec.ByRec(r.Context(), rec.ID); err != nil {
			internal(w, r, err)
			return
		}
	}
	if found {
		v := s.locRecView(l)
		view.Loc = &v
	}
	if txID != "" && (!found || rec.Status != automatic.RecCreated) {
		problem(w, http.StatusBadRequest, "RecConsultaInvalida", "Consulta inválida.",
			"txid composes the QR code of an unconfirmed recurrence that has a location")
		return
	}
	if found && rec.Status == automatic.RecCreated {
		journey, code, err := s.locrec.Offer(r.Context(), accountID, rec, txID)
		if err != nil {
			s.locRecFailed(w, r, err)
			return
		}
		view.DadosQR = &dadosQR{Jornada: journey, PixCopiaECola: code}
	}
	write(w, status, view)
}

func (s *Server) patchRec(w http.ResponseWriter, r *http.Request, accountID string) {
	var b struct {
		Status     *string         `json:"status"`
		Vinculo    json.RawMessage `json:"vinculo"`
		Loc        json.RawMessage `json:"loc"`
		Calendario json.RawMessage `json:"calendario"`
		Ativacao   json.RawMessage `json:"ativacao"`
	}
	if !decode(w, r, &b, recInvalid) {
		return
	}
	if len(b.Loc) > 0 && b.Status == nil && len(b.Vinculo)+len(b.Calendario)+len(b.Ativacao) == 0 && s.locrec != nil {
		s.linkRec(w, r, accountID, b.Loc)
		return
	}
	if b.Status == nil || *b.Status != automatic.RecCancelled || len(b.Vinculo)+len(b.Loc)+len(b.Calendario)+len(b.Ativacao) > 0 {
		problem(w, http.StatusBadRequest, recInvalid, "Recorrência inválida.", "only loc, or status CANCELADA, can be revised here")
		return
	}
	rec, err := s.recurrences.CancelRecurrence(r.Context(), accountID, r.PathValue("idRec"))
	if err != nil {
		s.recError(w, r, err)
		return
	}
	write(w, http.StatusOK, recViewOf(rec, nil))
}

func (s *Server) listRec(w http.ResponseWriter, r *http.Request, accountID string) {
	const kind = "RecConsultaInvalida"
	q := r.URL.Query()
	p, ok := parseRange(w, q, kind)
	if !ok {
		return
	}
	cpf, cnpj := q.Get("cpf"), q.Get("cnpj")
	if cpf != "" && cnpj != "" {
		problem(w, http.StatusBadRequest, kind, "Consulta inválida.", "cpf or cnpj, not both")
		return
	}
	withLocation, ok := parseBool(w, q, "locationPresente", kind)
	if !ok {
		return
	}
	var list []automatic.Recurrence
	total := 0
	if withLocation == nil || !*withLocation { // no recurrence has a location here
		var err error
		list, total, err = s.recurrences.Recurrences(r.Context(), automatic.RecurrenceQuery{
			AccountID: accountID, From: p.Inicio, To: p.Fim, DebtorTaxID: cpf + cnpj, Status: q.Get("status"),
			Agreement: q.Get("convenio"), Limit: p.Paginacao.ItensPorPagina, Offset: p.offset(),
		})
		if err != nil {
			s.recError(w, r, err)
			return
		}
	}
	p.paginate(total)
	out := struct {
		Parametros struct {
			listParams
			CPF              string `json:"cpf,omitempty"`
			CNPJ             string `json:"cnpj,omitempty"`
			LocationPresente *bool  `json:"locationPresente,omitempty"`
			Status           string `json:"status,omitempty"`
			Recebedor        *struct {
				Convenio string `json:"convenio"`
			} `json:"recebedor,omitempty"`
		} `json:"parametros"`
		Recs []recView `json:"recs"`
	}{Recs: []recView{}}
	pp := &out.Parametros
	pp.listParams, pp.CPF, pp.CNPJ, pp.LocationPresente, pp.Status = p, cpf, cnpj, withLocation, q.Get("status")
	if c := q.Get("convenio"); c != "" {
		pp.Recebedor = &struct {
			Convenio string `json:"convenio"`
		}{c}
	}
	for _, rec := range list {
		out.Recs = append(out.Recs, recViewOf(rec, nil))
	}
	write(w, http.StatusOK, out)
}

func (s *Server) recError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, automatic.ErrRecurrenceNotFound):
		problem(w, http.StatusNotFound, "RecNaoEncontrada", "Recorrência não encontrada.", "no recurrence with that idRec")
	case errors.Is(err, automatic.ErrInvalid), errors.Is(err, automatic.ErrStatus):
		problem(w, http.StatusBadRequest, recInvalid, "Recorrência inválida.", err.Error())
	case errors.Is(err, automatic.ErrUnavailable):
		problem(w, http.StatusServiceUnavailable, "ServicoIndisponivel", "Serviço Indisponível", err.Error())
	default:
		internal(w, r, err)
	}
}

// --- /solicrec ---

type destinatario struct {
	Agencia          string `json:"agencia,omitempty"`
	Conta            string `json:"conta"`
	CPF              string `json:"cpf,omitempty"`
	CNPJ             string `json:"cnpj,omitempty"`
	ISPBParticipante string `json:"ispbParticipante"`
}

type recPayload struct {
	IDRec               string        `json:"idRec"`
	Vinculo             recVinculo    `json:"vinculo"`
	Calendario          recCalendario `json:"calendario"`
	Valor               *recValor     `json:"valor,omitempty"`
	PoliticaRetentativa string        `json:"politicaRetentativa"`
	Recebedor           struct {
		CNPJ             string `json:"cnpj"`
		Nome             string `json:"nome"`
		ISPBParticipante string `json:"ispbParticipante"`
	} `json:"recebedor"`
	Atualizacao []atualizacao `json:"atualizacao"`
}

type solicRecView struct {
	IDSolicRec string `json:"idSolicRec"`
	IDRec      string `json:"idRec"`
	Calendario struct {
		DataExpiracaoSolicitacao string `json:"dataExpiracaoSolicitacao"`
	} `json:"calendario"`
	Destinatario destinatario  `json:"destinatario"`
	Status       string        `json:"status"`
	Atualizacao  []atualizacao `json:"atualizacao"`
	Encerramento *struct {
		Rejeicao struct {
			Motivo string `json:"motivo"`
		} `json:"rejeicao"`
	} `json:"encerramento,omitempty"`
	RecPayload *recPayload `json:"recPayload,omitempty"`
}

func solicRecViewOf(req automatic.RecurrenceRequest, rec automatic.Recurrence, payload bool) solicRecView {
	v := solicRecView{
		IDSolicRec: req.ID, IDRec: req.RecurrenceID, Status: req.Status, Atualizacao: history(req.History),
		Destinatario: destinatario{Agencia: req.PayerBranch, Conta: req.PayerAccount, ISPBParticipante: req.PayerISPB},
	}
	v.Calendario.DataExpiracaoSolicitacao = req.ExpiresAt.UTC().Format(time.RFC3339Nano)
	p := pessoaOf(req.PayerTaxID, "")
	v.Destinatario.CPF, v.Destinatario.CNPJ = p.CPF, p.CNPJ
	// the payer's own refusal ends the recurrence; any other is of the account the request named
	if req.Status == automatic.ReqRejected && req.Reason != "AP13" && req.Reason != "AP14" && req.Reason != "AP15" {
		v.Encerramento = &struct {
			Rejeicao struct {
				Motivo string `json:"motivo"`
			} `json:"rejeicao"`
		}{}
		v.Encerramento.Rejeicao.Motivo = "DADOS_BANCARIOS_INVALIDOS"
	}
	if payload {
		rp := &recPayload{
			IDRec: rec.ID, Vinculo: recVinculo{Objeto: rec.Object, Contrato: rec.Contract, Devedor: pessoaOf(rec.DebtorTaxID, rec.DebtorName)},
			Calendario:          recCalendario{DataInicial: rec.FirstDate, DataFinal: rec.FinalDate, Periodicidade: rec.Frequency},
			Valor:               valorOf(rec),
			PoliticaRetentativa: rec.RetryPolicy, Atualizacao: history(rec.History),
		}
		rp.Recebedor.CNPJ, rp.Recebedor.Nome, rp.Recebedor.ISPBParticipante = rec.CreditorTaxID, rec.CreditorName, ispbOf(req)
		v.RecPayload = rp
	}
	return v
}

// ispbOf is the receiver's participant, the wallet, as the request's id carries it (SC + ISPB + ...).
func ispbOf(req automatic.RecurrenceRequest) string {
	if len(req.ID) < 10 {
		return ""
	}
	return req.ID[2:10]
}

const solicRecInvalid = "SolicRecOperacaoInvalida"

func (s *Server) postSolicRec(w http.ResponseWriter, r *http.Request, accountID string) {
	var b struct {
		IDRec      string `json:"idRec"`
		Calendario *struct {
			DataExpiracaoSolicitacao string `json:"dataExpiracaoSolicitacao"`
		} `json:"calendario"`
		Destinatario *destinatario `json:"destinatario"`
	}
	if !decode(w, r, &b, solicRecInvalid) {
		return
	}
	if b.IDRec == "" || b.Calendario == nil || b.Destinatario == nil {
		problem(w, http.StatusBadRequest, solicRecInvalid, "Solicitação inválida.", "idRec, calendario and destinatario are required")
		return
	}
	expires, err := time.Parse(time.RFC3339, b.Calendario.DataExpiracaoSolicitacao)
	if err != nil {
		problem(w, http.StatusBadRequest, solicRecInvalid, "Solicitação inválida.", "calendario.dataExpiracaoSolicitacao is RFC 3339")
		return
	}
	d := b.Destinatario
	if d.CPF != "" && d.CNPJ != "" {
		problem(w, http.StatusBadRequest, solicRecInvalid, "Solicitação inválida.", "destinatario has a cpf or a cnpj, not both")
		return
	}
	req, rec, err := s.recurrences.CreateRequest(r.Context(), accountID, automatic.RequestInput{
		RecurrenceID: b.IDRec, ExpiresAt: expires, PayerISPB: d.ISPBParticipante, PayerBranch: d.Agencia, PayerAccount: d.Conta,
		PayerTaxID: d.CPF + d.CNPJ,
	})
	switch {
	case errors.Is(err, automatic.ErrRecurrenceNotFound):
		problem(w, http.StatusNotFound, "RecNaoEncontrada", "Recorrência não encontrada.", "no recurrence with that idRec")
	case errors.Is(err, automatic.ErrInvalid), errors.Is(err, automatic.ErrStatus):
		problem(w, http.StatusBadRequest, solicRecInvalid, "Solicitação inválida.", err.Error())
	case errors.Is(err, automatic.ErrUnavailable):
		problem(w, http.StatusServiceUnavailable, "ServicoIndisponivel", "Serviço Indisponível", err.Error())
	case err != nil:
		internal(w, r, err)
	default:
		write(w, http.StatusCreated, solicRecViewOf(req, rec, true))
	}
}

func (s *Server) getSolicRec(w http.ResponseWriter, r *http.Request, accountID string) {
	req, rec, err := s.recurrences.Request(r.Context(), accountID, r.PathValue("idSolicRec"))
	switch {
	case errors.Is(err, automatic.ErrRequestNotFound), errors.Is(err, automatic.ErrRecurrenceNotFound):
		problem(w, http.StatusNotFound, "SolicRecNaoEncontrada", "Solicitação não encontrada.", "no request with that idSolicRec")
	case err != nil:
		internal(w, r, err)
	default:
		write(w, http.StatusOK, solicRecViewOf(req, rec, true))
	}
}

// linkRec offers an unconfirmed recurrence at a location.
func (s *Server) linkRec(w http.ResponseWriter, r *http.Request, accountID string, raw json.RawMessage) {
	var loc int64
	if json.Unmarshal(raw, &loc) != nil || loc <= 0 {
		problem(w, http.StatusBadRequest, recInvalid, "Recorrência inválida.", "loc is the id of a location of /locrec")
		return
	}
	rec, requests, err := s.recurrences.Recurrence(r.Context(), accountID, r.PathValue("idRec"))
	if err != nil {
		s.recError(w, r, err)
		return
	}
	if err := s.locrec.Link(r.Context(), accountID, loc, rec.ID); err != nil {
		s.locRecFailed(w, r, err)
		return
	}
	s.writeRec(w, r, http.StatusOK, accountID, rec, requests, "")
}
