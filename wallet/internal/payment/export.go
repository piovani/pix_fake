package payment

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"strings"
	"time"
)

// cell keeps a spreadsheet from running as a formula what someone wrote in a name or a message.
func cell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// ExportStatement writes, as CSV, every entry that matches the filters, newest first. Amounts are reais.
func (s *Service) ExportStatement(ctx context.Context, w io.Writer, in StatementInput) error {
	out := csv.NewWriter(w)
	if err := out.Write([]string{"date", "direction", "kind", "amount", "counterparty", "message", "end_to_end_id"}); err != nil {
		return err
	}
	in.PageSize, in.PageToken = maxPageSize, ""
	for {
		page, err := s.Statement(ctx, in)
		if err != nil {
			return err
		}
		if err := writeEntries(out, page.Entries); err != nil {
			return err
		}
		if page.NextToken == "" {
			out.Flush()
			return out.Error()
		}
		in.PageToken = page.NextToken
	}
}

func writeEntries(out *csv.Writer, entries []Entry) error {
	for _, e := range entries {
		direction := "DEBIT"
		if e.Credit {
			direction = "CREDIT"
		}
		err := out.Write([]string{e.CreatedAt.UTC().Format(time.RFC3339), direction, string(e.Kind),
			fmt.Sprintf("%d.%02d", e.AmountCents/100, e.AmountCents%100),
			cell(e.CounterpartyName), cell(e.Message), e.EndToEndID})
		if err != nil {
			return err
		}
	}
	return nil
}
