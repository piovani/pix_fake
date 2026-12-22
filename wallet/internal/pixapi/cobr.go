package pixapi

import (
	"errors"
	"net/http"
	"time"

	"pixfake/wallet/internal/automatic"
	"pixfake/wallet/internal/cob"
)

// tipoConta of the API Pix and the account types of the wallet.
var (
	accountTypes = map[string]string{"CORRENTE": "CACC", "POUPANCA": "SVGS", "PAGAMENTO": "TRAN"}
	tiposConta   = map[string]string{"CACC": "CORRENTE", "SVGS": "POUPANCA", "TRAN": "PAGAMENTO"}
)

type devedorRec struct {
	Email      string `json:"email,omitempty"`
	Logradouro string `json:"logradouro,omitempty"`
	Cidade     string `json:"cidade,omitempty"`
	UF         string `json:"uf,omitempty"`
	CEP        string `json:"cep,omitempty"`
}

type cobrBody struct {
	IDRec         string `json:"idRec"`
	InfoAdicional string `json:"infoAdicional"`
	Calendario    *struct {
		DataDeVencimento string `json:"dataDeVencimento"`
	} `json:"calendario"`
	Valor *struct {
		Original string `json:"original"`
	} `json:"valor"`
	AjusteDiaUtil *bool       `json:"ajusteDiaUtil"`
	Devedor       *devedorRec `json:"devedor"`
	Recebedor     *struct {
		Agencia   string `json:"agencia"`
		Conta     string `json:"conta"`
		TipoConta string `json:"tipoConta"`
	} `json:"recebedor"`
}

type tentativa struct {
	DataLiquidacao string        `json:"dataLiquidacao"`
	Tipo           string        `json:"tipo"`
	EndToEndID     string        `json:"endToEndId"`
	Status         string        `json:"status"`
	Atualizacao    []atualizacao `json:"atualizacao"`
	Rejeicao       *rejeicaoRec  `json:"rejeicao,omitempty"`
}

type pixAutomatico struct {
	EndToEndID  string `json:"endToEndId"`
	TxID        string `json:"txid"`
	Valor       string `json:"valor"`
	Horario     string `json:"horario"`
	InfoPagador string `json:"infoPagador,omitempty"`
}

type cobrView struct {
	IDRec         string `json:"idRec"`
	TxID          string `json:"txid"`
	InfoAdicional string `json:"infoAdicional,omitempty"`
	Calendario    struct {
		Criacao          string `json:"criacao"`
		DataDeVencimento string `json:"dataDeVencimento"`
	} `json:"calendario"`
	Status string `json:"status"`
	Valor  struct {
		Original string `json:"original"`
	} `json:"valor"`
	PoliticaRetentativa string      `json:"politicaRetentativa"`
	AjusteDiaUtil       bool        `json:"ajusteDiaUtil"`
	Devedor             *devedorRec `json:"devedor,omitempty"`
	Recebedor           struct {
		CNPJ      string `json:"cnpj"`
		Nome      string `json:"nome"`
		Agencia   string `json:"agencia,omitempty"`
		Conta     string `json:"conta"`
		TipoConta string `json:"tipoConta"`
	} `json:"recebedor"`
	Atualizacao  []atualizacao   `json:"atualizacao"`
	Encerramento *encerramento   `json:"encerramento,omitempty"`
	Tentativas   []tentativa     `json:"tentativas"`
	Pix          []pixAutomatico `json:"pix,omitempty"`
}

func cobrViewOf(c automatic.RecurringCharge) cobrView {
	v := cobrView{
		IDRec: c.RecurrenceID, TxID: c.TxID, InfoAdicional: c.Info, Status: c.Status, PoliticaRetentativa: c.RetryPolicy,
		AjusteDiaUtil: c.BusinessDayAdjust, Atualizacao: history(c.History), Encerramento: closingOf(c.Closing),
		Tentativas: []tentativa{},
	}
	v.Calendario.Criacao = c.CreatedAt.In(brasilia).Format(time.DateOnly)
	v.Calendario.DataDeVencimento = c.DueDate
	v.Valor.Original = cob.Amount(c.AmountCents)
	if d := c.Debtor; d != (automatic.ChargeDebtor{}) {
		v.Devedor = &devedorRec{Email: d.Email, Logradouro: d.Street, Cidade: d.City, UF: d.State, CEP: d.ZIP}
	}
	v.Recebedor.CNPJ, v.Recebedor.Agencia, v.Recebedor.Conta = c.Receiver.TaxID, c.Receiver.Branch, c.Receiver.Account
	v.Recebedor.TipoConta = tiposConta[string(c.Receiver.AccountType)]
	v.Recebedor.Nome = c.Receiver.Name
	for _, a := range c.Attempts {
		t := tentativa{DataLiquidacao: a.Date, Tipo: a.Kind, EndToEndID: a.EndToEndID, Status: a.Status, Atualizacao: history(a.History)}
		if a.Reason != "" {
			t.Rejeicao = &rejeicaoRec{Codigo: a.Reason}
			if c.Closing != nil {
				t.Rejeicao.Descricao = c.Closing.Detail
			}
		}
		v.Tentativas = append(v.Tentativas, t)
	}
	for _, p := range c.Paid {
		v.Pix = append(v.Pix, pixAutomatico{
			EndToEndID: p.EndToEndID, TxID: p.TxID, Valor: cob.Amount(p.AmountCents),
			Horario: p.FinishedAt.UTC().Format(time.RFC3339Nano), InfoPagador: p.Message,
		})
	}
	return v
}

var brasilia = func() *time.Location {
	loc, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		panic(err)
	}
	return loc
}()

const cobrInvalid = "CobROperacaoInvalida"

func (s *Server) putCobR(w http.ResponseWriter, r *http.Request, accountID string) {
	s.createCobR(w, r, accountID, r.PathValue("txid"))
}

func (s *Server) postCobR(w http.ResponseWriter, r *http.Request, accountID string) {
	s.createCobR(w, r, accountID, "")
}

func (s *Server) createCobR(w http.ResponseWriter, r *http.Request, accountID, txID string) {
	var b cobrBody
	if !decode(w, r, &b, cobrInvalid) {
		return
	}
	if b.IDRec == "" || b.Calendario == nil || b.Valor == nil || b.Recebedor == nil {
		problem(w, http.StatusBadRequest, cobrInvalid, "Cobrança inválida.", "idRec, calendario, valor and recebedor are required")
		return
	}
	value, err := cents(b.Valor.Original)
	if err != nil {
		problem(w, http.StatusBadRequest, cobrInvalid, "Cobrança inválida.", err.Error())
		return
	}
	accType, ok := accountTypes[b.Recebedor.TipoConta]
	if !ok {
		problem(w, http.StatusBadRequest, cobrInvalid, "Cobrança inválida.", "recebedor.tipoConta is CORRENTE, POUPANCA or PAGAMENTO")
		return
	}
	in := automatic.ChargeInput{
		RecurrenceID: b.IDRec, DueDate: b.Calendario.DataDeVencimento, AmountCents: value, Info: b.InfoAdicional,
		BusinessDayAdjust: b.AjusteDiaUtil == nil || *b.AjusteDiaUtil, ReceiverBranch: b.Recebedor.Agencia,
		ReceiverAccount: b.Recebedor.Conta, ReceiverAccountType: accType,
	}
	if d := b.Devedor; d != nil {
		in.Debtor = automatic.ChargeDebtor{Email: d.Email, Street: d.Logradouro, City: d.Cidade, State: d.UF, ZIP: d.CEP}
	}
	c, err := s.recurrences.CreateCharge(r.Context(), accountID, txID, in)
	if err != nil {
		s.cobrError(w, r, err)
		return
	}
	write(w, http.StatusCreated, cobrViewOf(c))
}

func (s *Server) getCobR(w http.ResponseWriter, r *http.Request, accountID string) {
	c, err := s.recurrences.Charge(r.Context(), accountID, r.PathValue("txid"))
	if err != nil {
		s.cobrError(w, r, err)
		return
	}
	write(w, http.StatusOK, cobrViewOf(c))
}

// patchCobR asks for the cancellation of a charge: it answers the charge as it is, CANCELADA only once the payer's PSP
// accepted.
func (s *Server) patchCobR(w http.ResponseWriter, r *http.Request, accountID string) {
	var b struct {
		Status string `json:"status"`
	}
	if !decode(w, r, &b, cobrInvalid) {
		return
	}
	if b.Status != automatic.ChargeCancelled {
		problem(w, http.StatusBadRequest, cobrInvalid, "Cobrança inválida.", "only status CANCELADA can be revised here")
		return
	}
	c, err := s.recurrences.CancelCharge(r.Context(), accountID, r.PathValue("txid"))
	if err != nil {
		s.cobrError(w, r, err)
		return
	}
	write(w, http.StatusOK, cobrViewOf(c))
}

func (s *Server) listCobR(w http.ResponseWriter, r *http.Request, accountID string) {
	const kind = "CobRConsultaInvalida"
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
	list, total, err := s.recurrences.Charges(r.Context(), automatic.ChargeQuery{
		AccountID: accountID, RecurrenceID: q.Get("idRec"), From: p.Inicio, To: p.Fim, DebtorTaxID: cpf + cnpj,
		Status: q.Get("status"), Agreement: q.Get("convenio"), Limit: p.Paginacao.ItensPorPagina, Offset: p.offset(),
	})
	if err != nil {
		s.cobrError(w, r, err)
		return
	}
	p.paginate(total)
	out := struct {
		Parametros struct {
			listParams
			IDRec     string `json:"idRec,omitempty"`
			CPF       string `json:"cpf,omitempty"`
			CNPJ      string `json:"cnpj,omitempty"`
			Status    string `json:"status,omitempty"`
			Recebedor *struct {
				Convenio string `json:"convenio"`
			} `json:"recebedor,omitempty"`
		} `json:"parametros"`
		CobsR []cobrView `json:"cobsr"`
	}{CobsR: []cobrView{}}
	pp := &out.Parametros
	pp.listParams, pp.IDRec, pp.CPF, pp.CNPJ, pp.Status = p, q.Get("idRec"), cpf, cnpj, q.Get("status")
	if c := q.Get("convenio"); c != "" {
		pp.Recebedor = &struct {
			Convenio string `json:"convenio"`
		}{c}
	}
	for _, c := range list {
		out.CobsR = append(out.CobsR, cobrViewOf(c))
	}
	write(w, http.StatusOK, out)
}

func (s *Server) cobrError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, automatic.ErrChargeNotFound):
		problem(w, http.StatusNotFound, "CobRNaoEncontrado", "Cobrança não encontrada.", "no recurring charge with that txid")
	case errors.Is(err, automatic.ErrRecurrenceNotFound):
		problem(w, http.StatusBadRequest, cobrInvalid, "Cobrança inválida.", "cobr.idRec is not a recurrence of this receiver")
	case errors.Is(err, automatic.ErrInvalid), errors.Is(err, automatic.ErrStatus), errors.Is(err, automatic.ErrDeadline):
		problem(w, http.StatusBadRequest, cobrInvalid, "Cobrança inválida.", err.Error())
	case errors.Is(err, automatic.ErrUnavailable):
		problem(w, http.StatusServiceUnavailable, "ServicoIndisponivel", "Serviço Indisponível", err.Error())
	default:
		internal(w, r, err)
	}
}
