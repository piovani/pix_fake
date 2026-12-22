package payment

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"

	"pixfake/wallet/internal/ledger"
)

// EntryKind is what a movement is about.
type EntryKind string

const (
	KindPix      EntryKind = "PIX"
	KindTransfer EntryKind = "TRANSFER" // between accounts of the wallet
	KindReturn   EntryKind = "RETURN"
	KindCharge   EntryKind = "CHARGE" // of a dynamic QR code
	KindOther    EntryKind = "OTHER"  // no payment explains it, such as a deposit
)

type StatementInput struct {
	AccountID string
	PageSize  int
	PageToken string
	// filters; a zero one does not narrow
	From, To  time.Time // From included, To not
	Direction ledger.MovementKind
	Kind      EntryKind
}

// Entry is a movement of money. PaymentID and CounterpartyName are empty for a movement no payment explains, such as a deposit.
type Entry struct {
	ID               string
	Credit           bool
	AmountCents      int64
	PaymentID        string
	CounterpartyName string
	Kind             EntryKind
	Message          string
	EndToEndID       string
	CreatedAt        time.Time
}

func kindOf(p Payment) EntryKind {
	switch {
	case p.Type == TypeReturn:
		return KindReturn
	case p.Initiation == InitiationDynamic:
		return KindCharge
	case p.Type == TypeBookTransfer:
		return KindTransfer
	}
	return KindPix
}

type Statement struct {
	Entries   []Entry
	NextToken string
}

// Payments in flight are not in it: their money is reserved, not moved.
func (s *Service) Statement(ctx context.Context, in StatementInput) (Statement, error) {
	if in.AccountID == "" {
		return Statement{}, fmt.Errorf("%w: account required", ErrInvalid)
	}
	size := in.PageSize
	switch {
	case size < 0 || size > maxPageSize:
		return Statement{}, fmt.Errorf("%w: page size must be 0..%d", ErrInvalid, maxPageSize)
	case size == 0:
		size = defaultPageSize
	}
	switch in.Kind {
	case "", KindPix, KindTransfer, KindReturn, KindCharge, KindOther:
	default:
		return Statement{}, fmt.Errorf("%w: unknown kind", ErrInvalid)
	}
	if !in.From.IsZero() && !in.To.IsZero() && !in.From.Before(in.To) {
		return Statement{}, fmt.Errorf("%w: from must be before to", ErrInvalid)
	}
	filters := filtersOf(in)
	before, err := decodeStatementToken(in.PageToken, filters)
	if err != nil {
		return Statement{}, err
	}
	if _, err := s.accounts.Account(ctx, in.AccountID); err != nil {
		return Statement{}, err
	}

	// The kind is of the payment, which the ledger does not know: read on until the page is full or the movements end.
	batch := size + 1
	if in.Kind != "" {
		batch = 200
	}
	var out Statement
	var ids []int64
	for len(out.Entries) <= size {
		moves, err := s.accounts.Movements(ctx, in.AccountID, before, batch, ledger.MovementFilter{From: in.From, To: in.To, Kind: in.Direction})
		if err != nil {
			return Statement{}, err
		}
		entries, err := s.entries(ctx, in.AccountID, moves)
		if err != nil {
			return Statement{}, err
		}
		for i, e := range entries {
			if in.Kind == "" || e.Kind == in.Kind {
				out.Entries, ids = append(out.Entries, e), append(ids, moves[i].ID)
			}
		}
		if len(moves) < batch {
			break
		}
		before = moves[len(moves)-1].ID
	}
	if len(out.Entries) > size {
		out.Entries = out.Entries[:size]
		out.NextToken = encodeStatementToken(ids[size-1], filters)
	}
	return out, nil
}

func (s *Service) entries(ctx context.Context, accountID string, moves []ledger.Movement) ([]Entry, error) {
	refs := make([]string, len(moves))
	for i, m := range moves {
		refs[i] = m.Reference
	}
	payments, err := s.store.ByReferences(ctx, accountID, refs)
	if err != nil {
		return nil, err
	}
	byRef := make(map[string]Payment, 2*len(payments))
	for _, p := range payments {
		byRef[p.EndToEndID] = p
		if p.RequestID != "" {
			byRef[p.RequestID] = p
		}
	}
	out := make([]Entry, len(moves))
	for i, m := range moves {
		out[i] = Entry{ID: strconv.FormatInt(m.ID, 10), Credit: m.Kind == ledger.Credited, AmountCents: m.AmountCents,
			Kind: KindOther, CreatedAt: m.CreatedAt}
		if p, ok := byRef[m.Reference]; ok {
			out[i].PaymentID, out[i].CounterpartyName, out[i].Kind = p.ID, p.Counterparty.Name, kindOf(p)
			out[i].Message, out[i].EndToEndID = p.Message, p.EndToEndID
		}
	}
	return out, nil
}

// filtersOf identifies the filters of a listing, so that a page token is not used with others.
func filtersOf(in StatementInput) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%s|%d|%d|%s|%s", strings.ToLower(in.AccountID), unixOf(in.From), unixOf(in.To), in.Direction, in.Kind))
	return hex.EncodeToString(sum[:8])
}

func unixOf(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixNano()
}

func encodeStatementToken(id int64, filters string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(id, 10) + "." + filters))
}

func decodeStatementToken(token, filters string) (int64, error) {
	if token == "" {
		return 0, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err == nil {
		number, of, _ := strings.Cut(string(raw), ".")
		var id int64
		if id, err = strconv.ParseInt(number, 10, 64); err == nil && id > 0 && of == filters {
			return id, nil
		}
	}
	return 0, fmt.Errorf("%w: bad page token, or of another listing", ErrInvalid)
}
