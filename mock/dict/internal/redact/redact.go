// Package redact masks personal data before it reaches a log line or a span.
package redact

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// TaxID shows the middle of a CPF or CNPJ only, as the Bacen shows a CPF: ***.123.456-**.
func TaxID(s string) string {
	switch len(s) {
	case 11:
		return "***." + s[3:6] + "." + s[6:9] + "-**"
	case 14:
		return "**." + s[2:5] + ".***/****-**"
	}
	return stars(s)
}

// Email keeps the first character and the domain.
func Email(s string) string {
	at := strings.LastIndex(s, "@")
	if at <= 0 {
		return stars(s)
	}
	first, _ := utf8.DecodeRuneInString(s)
	return string(first) + "***" + s[at:]
}

// Phone keeps the country code and the last two digits.
func Phone(s string) string {
	if len(s) < 6 {
		return stars(s)
	}
	return s[:3] + "***" + s[len(s)-2:]
}

// Key keeps the start of a random key, enough to tell two apart.
func Key(s string) string {
	if len(s) <= 8 {
		return stars(s)
	}
	return s[:8] + "***"
}

// Name keeps the first letter of each word.
func Name(s string) string {
	words := strings.Fields(s)
	for i, w := range words {
		first, _ := utf8.DecodeRuneInString(w)
		words[i] = string(first) + "***"
	}
	return strings.Join(words, " ")
}

func stars(s string) string {
	if s == "" {
		return ""
	}
	return "***"
}

var (
	email = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}`)
	phone = regexp.MustCompile(`(\+|%2B)[0-9]{8,15}\b`)
	taxID = regexp.MustCompile(`\b([0-9]{14}|[0-9]{11})\b`)
	// a random key looks like any id, so it is only known where the path says it is a key
	keyPath = regexp.MustCompile(`(entries|keys)/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
)

// Text masks what looks like an e-mail, a phone, a CPF, a CNPJ or a key in a path, wherever it is in s. Names cannot be
// recognized: do not log them.
func Text(s string) string {
	s = email.ReplaceAllStringFunc(s, Email)
	s = phone.ReplaceAllStringFunc(s, func(m string) string { return Phone(strings.Replace(m, "%2B", "+", 1)) })
	s = taxID.ReplaceAllStringFunc(s, TaxID)
	return keyPath.ReplaceAllStringFunc(s, func(m string) string {
		kind, key, _ := strings.Cut(m, "/")
		return kind + "/" + Key(key)
	})
}
