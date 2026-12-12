package pix

import (
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // the zone of the dates must load where the system has no tz database
)

// Charges with a due date (cobv of the API Pix 2.10.0; Manual de Padrões para Iniciação do Pix 2.10.0, Anexo III).
//
// Dates are civil dates: midnight UTC of the day in Brasília. Business days are Monday to Friday, less the national bank
// holidays; state and municipal holidays are not counted, so codMun only has its format checked.

// ErrChargeDateRefused is a location of a charge with a due date refusing the payment date or the municipality (400
// CobPayloadOperacaoInvalida): past its validity, as a rule.
var ErrChargeDateRefused = errors.New("pix: the location refused the payment date")

const (
	DefaultValidityAfterDue = 30
	// DefaultMunicipality is São Paulo in the IBGE table.
	DefaultMunicipality = "3550308"
	dateLayout          = "2006-01-02"
)

var (
	brasilia     = mustZone()
	percentValue = regexp.MustCompile(`^[0-9]{1,10}\.[0-9]{2}$`)
	municipality = regexp.MustCompile(`^[1-5][0-9]{6}$`)
)

func mustZone() *time.Location {
	loc, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		panic(err) // embedded by time/tzdata
	}
	return loc
}

// Today is the date in Brasília at t.
func Today(t time.Time) time.Time {
	y, m, d := t.In(brasilia).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// ParseDate reads a date as the API Pix writes it: 2026-12-31.
func ParseDate(s string) (time.Time, error) {
	d, err := time.Parse(dateLayout, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("date %q is not YYYY-MM-DD", s)
	}
	return d, nil
}

func FormatDate(d time.Time) string { return d.Format(dateLayout) }

// EndOfDay is when the date d ends in Brasília.
func EndOfDay(d time.Time) time.Time {
	return time.Date(d.Year(), d.Month(), d.Day()+1, 0, 0, 0, 0, brasilia)
}

// ValidMunicipality tells whether codMun has the form of the IBGE code: 7 digits, the first two a state.
func ValidMunicipality(codMun string) bool { return municipality.MatchString(codMun) }

// BusinessDay tells whether d is a business day: not a weekend day nor a national bank holiday.
func BusinessDay(d time.Time) bool {
	return d.Weekday() != time.Saturday && d.Weekday() != time.Sunday && !nationalHoliday(d)
}

// fixedHolidays are the national bank holidays on a fixed date, as MM-DD. Consciência Negra (20/11) is one only from 2024.
var fixedHolidays = []string{"01-01", "04-21", "05-01", "09-07", "10-12", "11-02", "11-15", "12-25"}

// nationalHoliday tells whether d is a feriado nacional bancário: the fixed ones and those counted from Easter.
func nationalHoliday(d time.Time) bool {
	md := d.Format("01-02")
	if (d.Year() >= 2024 && md == "11-20") || slices.Contains(fixedHolidays, md) {
		return true
	}
	easter := easterSunday(d.Year())
	for _, off := range []int{-48, -47, -2, 60} { // Carnival Monday and Tuesday, Good Friday, Corpus Christi
		if easter.AddDate(0, 0, off).Format("01-02") == md {
			return true
		}
	}
	return false
}

// easterSunday is Easter Sunday of year y in the Gregorian calendar (the anonymous algorithm of Meeus, Jones and Butcher).
func easterSunday(y int) time.Time {
	a, b, c := y%19, y/100, y%100
	d, e := b/4, b%4
	f := (b + 8) / 25
	g := (b - f + 1) / 3
	h := (19*a + b - d - g + 15) % 30
	i, k := c/4, c%4
	l := (32 + 2*e + 2*i - h - k) % 7
	m := (a + 11*h + 22*l) / 451
	month, day := (h+l-7*m+114)/31, (h+l-7*m+114)%31+1
	return time.Date(y, time.Month(month), day, 0, 0, 0, 0, time.UTC)
}

// NextBusinessDay is d, or the first business day after it.
func NextBusinessDay(d time.Time) time.Time {
	for !BusinessDay(d) {
		d = d.AddDate(0, 0, 1)
	}
	return d
}

// LastPayableDay is the last day a charge due on due can be paid: the due date moved to a business day, plus validity
// calendar days, moved to a business day again (the examples of calendario.validadeAposVencimento in the API Pix).
func LastPayableDay(due time.Time, validity int) time.Time {
	return NextBusinessDay(NextBusinessDay(due).AddDate(0, 0, validity))
}

func days(from, to time.Time) int64 { return int64(to.Sub(from).Hours()) / 24 }

// businessDays counts the business days in (from, to]; 0 when to is not after from.
func businessDays(from, to time.Time) int64 {
	var n int64
	for d := from.AddDate(0, 0, 1); !d.After(to); d = d.AddDate(0, 0, 1) {
		if BusinessDay(d) {
			n++
		}
	}
	return n
}

// Terms of a charge with a due date, as CobVValor writes them: valorPerc is an amount or a percentage, by modalidade.
type DueTerm struct {
	Modalidade int    `json:"modalidade"`
	ValorPerc  string `json:"valorPerc"`
}

type DiscountDate struct {
	Data      string `json:"data"`
	ValorPerc string `json:"valorPerc"`
}

type Discount struct {
	Modalidade       int            `json:"modalidade"`
	DescontoDataFixa []DiscountDate `json:"descontoDataFixa,omitempty"`
	ValorPerc        string         `json:"valorPerc,omitempty"`
}

type DueTerms struct {
	Multa      *DueTerm  `json:"multa,omitempty"`
	Juros      *DueTerm  `json:"juros,omitempty"`
	Abatimento *DueTerm  `json:"abatimento,omitempty"`
	Desconto   *Discount `json:"desconto,omitempty"`
}

// hundredths reads "12.34" as 1234.
func hundredths(v string) (int64, bool) {
	if !percentValue.MatchString(v) {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.Replace(v, ".", "", 1), 10, 64)
	return n, err == nil
}

// Check applies the rules of PUT and PATCH /cobv to the terms of a charge of originalCents due on due.
func (t DueTerms) Check(originalCents int64, due time.Time) error {
	check := func(name string, term *DueTerm, maxModality int) (int64, error) {
		if term == nil {
			return 0, nil
		}
		v, ok := hundredths(term.ValorPerc)
		if term.Modalidade < 1 || term.Modalidade > maxModality || !ok {
			return 0, fmt.Errorf("valor.%s: modalidade from 1 to %d and valorPerc like 2.00", name, maxModality)
		}
		return v, nil
	}
	if _, err := check("multa", t.Multa, 2); err != nil {
		return err
	}
	if _, err := check("juros", t.Juros, 8); err != nil {
		return err
	}
	rebate, err := check("abatimento", t.Abatimento, 2)
	if err != nil {
		return err
	}
	if t.Abatimento != nil && !below(t.Abatimento.Modalidade == 1, rebate, originalCents) {
		return errors.New("valor.abatimento must be below the original amount, or below 100%")
	}
	d := t.Desconto
	if d == nil {
		return nil
	}
	switch {
	case d.Modalidade < 1 || d.Modalidade > 6:
		return errors.New("valor.desconto.modalidade from 1 to 6")
	case d.Modalidade <= 2 && (d.ValorPerc != "" || len(d.DescontoDataFixa) == 0 || len(d.DescontoDataFixa) > 3):
		return errors.New("valor.desconto of modalidade 1 or 2 takes 1 to 3 descontoDataFixa and no valorPerc")
	case d.Modalidade >= 3 && (d.ValorPerc == "" || len(d.DescontoDataFixa) > 0):
		return errors.New("valor.desconto of modalidade 3 to 6 takes valorPerc and no descontoDataFixa")
	}
	if d.Modalidade >= 3 {
		v, ok := hundredths(d.ValorPerc)
		if !ok || !below(d.Modalidade == 3 || d.Modalidade == 4, v, originalCents) {
			return errors.New("valor.desconto.valorPerc must be like 2.00, below the original amount or 100%")
		}
		return nil
	}
	seen := map[string]bool{}
	for _, e := range d.DescontoDataFixa {
		date, err := ParseDate(e.Data)
		if err != nil {
			return fmt.Errorf("valor.desconto.descontoDataFixa: %v", err)
		}
		if date.After(due) || seen[e.Data] {
			return errors.New("valor.desconto.descontoDataFixa: distinct dates up to calendario.dataDeVencimento")
		}
		seen[e.Data] = true
		v, ok := hundredths(e.ValorPerc)
		if !ok || !below(d.Modalidade == 1, v, originalCents) {
			return errors.New("valor.desconto.descontoDataFixa.valorPerc must be like 2.00, below the original amount or 100%")
		}
	}
	return nil
}

// below tells whether v, an amount in cents or a percentage in hundredths, is below the original amount or 100%.
func below(amount bool, v, originalCents int64) bool {
	if amount {
		return v < originalCents
	}
	return v < 100_00
}

// DueAmount is how valor.final of a charge with a due date is reached on a day: final = original - abatimento -
// desconto + juros + multa (Anexo III, section 4). Cents.
type DueAmount struct {
	Original, Rebate, Discount, Interest, Fine, Final int64
}

// mulDiv is a*b/c truncated, without overflow on the way.
func mulDiv(a, b, c int64) int64 {
	r := new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
	return r.Quo(r, big.NewInt(c)).Int64()
}

// Amount computes the charge of originalCents due on due, paid on day (Anexo III, section 4): every component is
// truncated to the cent, and the interest factor to 6 decimal places. The interest is simple. A discount never takes the
// amount below one cent.
func (t DueTerms) Amount(originalCents int64, due, day time.Time) DueAmount {
	a := DueAmount{Original: originalCents}
	pct := func(base, p int64) int64 { return mulDiv(base, p, 100_00) }
	if r := t.Abatimento; r != nil {
		v, _ := hundredths(r.ValorPerc)
		if a.Rebate = v; r.Modalidade == 2 {
			a.Rebate = pct(originalCents, v)
		}
	}
	base := originalCents - a.Rebate
	movedDue := NextBusinessDay(due)

	if d := t.Desconto; d != nil {
		switch d.Modalidade {
		case 1, 2:
			list := append([]DiscountDate(nil), d.DescontoDataFixa...)
			sort.Slice(list, func(i, j int) bool { return list[i].Data < list[j].Data })
			for _, e := range list {
				limit, err := ParseDate(e.Data)
				if err != nil || day.After(NextBusinessDay(limit)) {
					continue
				}
				v, _ := hundredths(e.ValorPerc)
				if a.Discount = v; d.Modalidade == 2 {
					a.Discount = pct(base, v)
				}
				break
			}
		case 3, 4, 5, 6:
			// Calendar days count to the due date as written; business days to the one moved to a business day.
			n := max(0, days(day, due))
			if d.Modalidade == 4 || d.Modalidade == 6 {
				n = businessDays(day, movedDue)
			}
			v, _ := hundredths(d.ValorPerc)
			if a.Discount = v * n; d.Modalidade >= 5 {
				a.Discount = mulDiv(base, v*n, 100_00)
			}
		}
		a.Discount = min(a.Discount, base-1)
	}

	late := max(0, days(movedDue, day))
	lateBusiness := businessDays(movedDue, day)
	if j := t.Juros; j != nil {
		v, _ := hundredths(j.ValorPerc)
		switch j.Modalidade {
		case 1:
			a.Interest = v * late
		case 5:
			a.Interest = v * lateBusiness
		default:
			n := map[int]int64{2: 1, 3: 30, 4: 360, 6: 1, 7: 21, 8: 252}[j.Modalidade]
			d := late
			if j.Modalidade >= 6 {
				d = lateBusiness
			}
			// factor = rate/100 * D/n, in millionths: v is the rate in hundredths of a percent.
			factor := mulDiv(v*d, 100, n)
			a.Interest = mulDiv(base, factor, 1_000_000)
		}
	}
	if m := t.Multa; m != nil && late > 0 {
		v, _ := hundredths(m.ValorPerc)
		if a.Fine = v; m.Modalidade == 2 {
			a.Fine = pct(base, v)
		}
	}
	a.Final = base - a.Discount + a.Interest + a.Fine
	return a
}

// CobVPayload is what the location of a charge with a due date serves (CobVPayload of the API Pix 2.10.0).
type CobVPayload struct {
	Revisao    int `json:"revisao"`
	Calendario struct {
		Criacao                time.Time `json:"criacao"`
		Apresentacao           time.Time `json:"apresentacao"`
		DataDeVencimento       string    `json:"dataDeVencimento"`
		ValidadeAposVencimento int       `json:"validadeAposVencimento"`
	} `json:"calendario"`
	Devedor   *Devedor   `json:"devedor,omitempty"`
	Recebedor *Recebedor `json:"recebedor,omitempty"`
	Valor     struct {
		Original   string `json:"original,omitempty"`
		Multa      string `json:"multa,omitempty"`
		Juros      string `json:"juros,omitempty"`
		Abatimento string `json:"abatimento,omitempty"`
		Desconto   string `json:"desconto,omitempty"`
		Final      string `json:"final"`
	} `json:"valor"`
	Chave              string          `json:"chave"`
	TxID               string          `json:"txid"`
	SolicitacaoPagador string          `json:"solicitacaoPagador,omitempty"`
	InfoAdicionais     []InfoAdicional `json:"infoAdicionais,omitempty"`
	Status             string          `json:"status"`
}

// Recebedor is the receiver of a charge with a due date as the payload shows it.
type Recebedor struct {
	CPF    string `json:"cpf,omitempty"`
	CNPJ   string `json:"cnpj,omitempty"`
	Nome   string `json:"nome"`
	Cidade string `json:"cidade,omitempty"`
}

// Cents reads an amount of the API Pix ("10.50"); false when it is not like that.
func Cents(v string) (int64, bool) { return hundredths(v) }

// FormatCents writes cents as the API Pix does: "10.50".
func FormatCents(cents int64) string { return fmt.Sprintf("%d.%02d", cents/100, cents%100) }
