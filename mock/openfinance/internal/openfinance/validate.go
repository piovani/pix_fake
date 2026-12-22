package openfinance

import (
	"regexp"
	"time"
	"unicode/utf8"
)

// Problem is an error of the 422 answers: a code of the specification and what was wrong.
type Problem struct{ Code, Title, Detail string }

func (p *Problem) Error() string { return p.Code + ": " + p.Detail }

var (
	digits11   = regexp.MustCompile(`^\d{11}$`)
	digits14   = regexp.MustCompile(`^\d{14}$`)
	taxID      = regexp.MustCompile(`^\d{11}$|^\d{14}$`)
	ispbRe     = regexp.MustCompile(`^[0-9]{8}$`)
	issuerRe   = regexp.MustCompile(`^[0-9]{1,4}$`)
	numberRe   = regexp.MustCompile(`^[0-9]{1,20}$`)
	amountRe   = regexp.MustCompile(`^\d{1,16}\.\d{2}$`)
	townRe     = regexp.MustCompile(`^\d{7}$`)
	nameRe     = regexp.MustCompile(`^([A-Za-zÀ-ÖØ-öø-ÿ,.@:&*+_<>()!?/\\$%\d' -]+)$`)
	endToEndRe = regexp.MustCompile(`^E[0-9]{8}[0-9]{4}(0[1-9]|1[0-2])(0[1-9]|[1-2][0-9]|3[0-1])(2[0-3]|[01][0-9])[0-5][0-9][a-zA-Z0-9]{11}$`)
)

func missing(field string) *Problem {
	return &Problem{"PARAMETRO_NAO_INFORMADO", "Parâmetro não informado.", "Parâmetro " + field + " obrigatório não informado."}
}

func malformed(field string) *Problem {
	return &Problem{"PARAMETRO_INVALIDO", "Parâmetro inválido.", "Parâmetro " + field + " não obedece as regras de formatação esperadas."}
}

func unsupported(what string) *Problem {
	return &Problem{"FORMA_PAGAMENTO_INVALIDA", "Forma de pagamento inválida.", "Forma de pagamento " + what + " não suportada."}
}

func business(field string) *Problem {
	return &Problem{"DETALHE_PAGAMENTO_INVALIDO", "Detalhe do pagamento inválido.", "Parâmetro " + field + " não obedece às regras de negócio."}
}

// field checks a required value against its pattern.
func field(name, value string, pattern *regexp.Regexp) *Problem {
	switch {
	case value == "":
		return missing(name)
	case !pattern.MatchString(value):
		return malformed(name)
	}
	return nil
}

func first(problems ...*Problem) *Problem {
	for _, p := range problems {
		if p != nil {
			return p
		}
	}
	return nil
}

func document(name string, u *LoggedUser, pattern *regexp.Regexp, rel string) *Problem {
	if u == nil {
		return missing(name)
	}
	if p := field(name+".document.identification", u.Document.Identification, pattern); p != nil {
		return p
	}
	if u.Document.Rel != rel {
		return malformed(name + ".document.rel")
	}
	return nil
}

func account(name string, a *Account) *Problem {
	if a == nil {
		return missing(name)
	}
	if p := first(field(name+".ispb", a.ISPB, ispbRe), field(name+".number", a.Number, numberRe)); p != nil {
		return p
	}
	switch a.AccountType {
	case "CACC", "SVGS":
		return field(name+".issuer", a.Issuer, issuerRe)
	case "TRAN":
		if a.Issuer != "" && !issuerRe.MatchString(a.Issuer) {
			return malformed(name + ".issuer")
		}
		return nil
	case "":
		return missing(name + ".accountType")
	}
	return malformed(name + ".accountType")
}

func money(name, amount, currency string) *Problem {
	if p := field(name+".amount", amount, amountRe); p != nil {
		return p
	}
	switch {
	case len(amount) > 19:
		return malformed(name + ".amount")
	case currency == "":
		return missing(name + ".currency")
	case currency != "BRL":
		return business(name + ".currency")
	}
	return nil
}

func instrument(name, value string) *Problem {
	switch value {
	case "DICT":
		return nil
	case "":
		return missing(name)
	case "MANU", "QRDN", "QRES", "INIC":
		return unsupported(value)
	}
	return malformed(name)
}

// Validate checks a consent request: single immediate payments by Pix key.
func (d ConsentData) Validate(now time.Time) *Problem {
	if p := document("loggedUser", d.LoggedUser, digits11, "CPF"); p != nil {
		return p
	}
	if d.BusinessEntity != nil {
		if p := document("businessEntity", d.BusinessEntity, digits14, "CNPJ"); p != nil {
			return p
		}
	}
	if d.Creditor == nil {
		return missing("creditor")
	}
	switch d.Creditor.PersonType {
	case "PESSOA_NATURAL", "PESSOA_JURIDICA":
	case "":
		return missing("creditor.personType")
	default:
		return malformed("creditor.personType")
	}
	if p := first(field("creditor.cpfCnpj", d.Creditor.CPFCNPJ, taxID), field("creditor.name", d.Creditor.Name, nameRe)); p != nil {
		return p
	}
	if utf8.RuneCountInString(d.Creditor.Name) > 120 {
		return malformed("creditor.name")
	}
	pay := d.Payment
	if pay == nil {
		return missing("payment")
	}
	switch {
	case pay.Type == "":
		return missing("payment.type")
	case pay.Type != "PIX":
		return unsupported(pay.Type)
	case pay.Schedule != nil:
		return unsupported("agendamento")
	case pay.Date == "":
		return missing("payment.date")
	case pay.Date != now.In(Brasilia).Format(time.DateOnly):
		return &Problem{"DATA_PAGAMENTO_INVALIDA", "Data de pagamento inválida.", "Data de pagamento inválida para a forma de pagamento selecionada."}
	case pay.IBGETownCode != "" && !townRe.MatchString(pay.IBGETownCode):
		return malformed("payment.ibgeTownCode")
	case pay.Details == nil:
		return missing("payment.details")
	}
	if p := first(money("payment", pay.Amount, pay.Currency), instrument("payment.details.localInstrument", pay.Details.LocalInstrument)); p != nil {
		return p
	}
	switch {
	case pay.Details.Proxy == "":
		return missing("payment.details.proxy")
	case len(pay.Details.Proxy) > 77:
		return malformed("payment.details.proxy")
	case pay.Details.QRCode != "":
		return business("payment.details.qrCode")
	}
	if p := account("payment.details.creditorAccount", pay.Details.CreditorAccount); p != nil {
		return p
	}
	if d.DebtorAccount != nil {
		return account("debtorAccount", d.DebtorAccount)
	}
	return nil
}

// endToEndTolerance is how far the minute in an EndToEndId may be from the time it is processed.
const endToEndTolerance = 12 * time.Hour

// Validate checks the format of a payment request; Diverges compares it with its consent.
func (d PaymentData) Validate(now time.Time) *Problem {
	// FORMA_PAGAMENTO_INVALIDA is a code of the consent only
	form := instrument("localInstrument", d.LocalInstrument)
	if form != nil && form.Code == "FORMA_PAGAMENTO_INVALIDA" {
		form = business("localInstrument")
	}
	if p := first(field("endToEndId", d.EndToEndID, endToEndRe), form, field("cnpjInitiator", d.CNPJInitiator, digits14)); p != nil {
		return p
	}
	at, err := time.Parse("200601021504", d.EndToEndID[9:21])
	if err != nil || at.Sub(now).Abs() > endToEndTolerance {
		return malformed("endToEndId")
	}
	if d.Payment == nil {
		return missing("payment")
	}
	if p := first(money("payment", d.Payment.Amount, d.Payment.Currency), account("creditorAccount", d.CreditorAccount)); p != nil {
		return p
	}
	switch {
	case d.Proxy == "":
		return missing("proxy")
	case d.TransactionIdentification != "":
		return business("transactionIdentification")
	case d.QRCode != "":
		return business("qrCode")
	case utf8.RuneCountInString(d.RemittanceInformation) > 140:
		return malformed("remittanceInformation")
	case d.IBGETownCode != "" && !townRe.MatchString(d.IBGETownCode):
		return malformed("ibgeTownCode")
	case d.AuthorisationFlow != "" && d.AuthorisationFlow != "HYBRID_FLOW":
		return business("authorisationFlow")
	}
	return nil
}

// Diverges says whether the payment is not the one the consent was given for.
func (d PaymentData) Diverges(c Consent) *Problem {
	pay := c.Data.Payment
	if d.Payment.Amount != pay.Amount || d.Payment.Currency != pay.Currency || d.LocalInstrument != pay.Details.LocalInstrument ||
		d.Proxy != pay.Details.Proxy || *d.CreditorAccount != *pay.Details.CreditorAccount {
		return &Problem{"PAGAMENTO_DIVERGENTE_CONSENTIMENTO", "Divergência entre pagamento e consentimento.",
			"Dados do pagamento divergentes dos dados do consentimento."}
	}
	return nil
}
