// Package seed defines the test keys that the DICT mock loads with `make seed`.
//
// The ISPBs are fictional. CPFs and CNPJs have valid check digits, so that the
// wallet's own validation (if any) also accepts the data. When changing this
// file, update the "Seed data" table in the README (a test checks the keys).
package seed

import (
	"time"

	"pixfake/mock/dict/internal/dict"
)

// Institutions taking part in the seed.
const (
	WalletISPB = "99000001" // the project's wallet
	AlfaISPB   = "99000002" // Banco Alfa (another bank)
	BetaISPB   = "99000003" // Banco Beta (another bank)
	GamaISPB   = "99000004" // Banco Gama (indirect participant of the SPI)
)

// Test accounts of the SPI payment scenarios. The SPI mock seed uses the same numbers.
const (
	ClosedAccount  = "00900001" // Banco Alfa: closed, the SPI mock rejects payments to it with AC07
	BlockedAccount = "00900002" // Banco Alfa: blocked, rejected with AC06
	SilentAccount  = "00900003" // Banco Beta: never answers, the SPI times out with AB03
)

var opened = time.Date(2020, 3, 10, 3, 0, 0, 0, time.UTC) // 00:00 in BRT

type holder struct {
	account dict.Account
	owner   dict.Owner
}

func natural(ispb, number string, typ dict.AccountType, cpf, name string) holder {
	return holder{
		account: dict.Account{Participant: ispb, Branch: "0001", AccountNumber: number, Type: typ, OpeningDate: opened},
		owner:   dict.Owner{Type: dict.NaturalPerson, TaxID: cpf, Name: name},
	}
}

func legal(ispb, number string, typ dict.AccountType, cnpj, name, trade string) holder {
	return holder{
		account: dict.Account{Participant: ispb, Branch: "0001", AccountNumber: number, Type: typ, OpeningDate: opened},
		owner:   dict.Owner{Type: dict.LegalPerson, TaxID: cnpj, Name: name, TradeName: trade},
	}
}

func (h holder) key(typ dict.KeyType, key string) dict.Entry {
	return dict.Entry{Key: key, KeyType: typ, Account: h.account, Owner: h.owner}
}

// Entries returns the seed entries.
func Entries() []dict.Entry {
	ana := natural(WalletISPB, "00123456", dict.AccountChecking, "52998224725", "Ana Souza")
	bruno := natural(WalletISPB, "00234567", dict.AccountSavings, "11144477735", "Bruno Lima")
	// No trade name: the wallet registers its keys without one, and the CIDs of both sides must match.
	padaria := legal(WalletISPB, "00345678", dict.AccountChecking, "11222333000181", "Padaria Pão Quente Ltda", "")
	paula := natural(GamaISPB, "00789012", dict.AccountChecking, "71428793860", "Paula Gomes")
	carlos := natural(AlfaISPB, "00456789", dict.AccountChecking, "39053344705", "Carlos Mendes")
	daniela := natural(BetaISPB, "00567890", dict.AccountTransact, "16899535009", "Daniela Rocha")
	mercadinho := legal(BetaISPB, "00678901", dict.AccountChecking, "45678912000155", "Mercadinho do Zé ME", "Mercadinho do Ze")

	// Accounts that make the SPI mock answer a payment in a fixed way (see mock/spi): closed, blocked,
	// and one whose bank never answers. They exist in the SPI seed with the same numbers and owners.
	eduardo := natural(AlfaISPB, ClosedAccount, dict.AccountChecking, "24681357928", "Eduardo Teixeira")
	fernanda := natural(AlfaISPB, BlockedAccount, dict.AccountSavings, "13579246828", "Fernanda Alves")
	gustavo := natural(BetaISPB, SilentAccount, dict.AccountTransact, "86420975310", "Gustavo Pires")

	// Accounts that make the SPI mock reject every payment with one reason (DS04, FRAD, AM02, AG03, ED05, AB09, AC14,
	// CH11, in this order). Same numbers and holders as in the SPI seed, where the reason is set.
	helena := natural(AlfaISPB, "00900004", dict.AccountChecking, "10293847541", "Helena Moraes")
	igor := natural(BetaISPB, "00900005", dict.AccountSavings, "56473829164", "Igor Batista")
	julia := natural(AlfaISPB, "00900006", dict.AccountTransact, "91827364564", "Julia Nogueira")
	kleber := natural(BetaISPB, "00900007", dict.AccountSavings, "37281946546", "Kleber Duarte")
	larissa := natural(AlfaISPB, "00900008", dict.AccountChecking, "64528193728", "Larissa Prado")
	marcos := natural(BetaISPB, "00900009", dict.AccountTransact, "82910476340", "Marcos Vieira")
	natalia := natural(AlfaISPB, "00900010", dict.AccountChecking, "45197286300", "Natalia Freitas")
	otavio := natural(BetaISPB, "00900011", dict.AccountSavings, "73640812913", "Otavio Ramos")

	return []dict.Entry{
		// Wallet
		ana.key(dict.KeyCPF, "52998224725"),
		ana.key(dict.KeyPhone, "+5511999990001"),
		ana.key(dict.KeyEmail, "ana.souza@example.com"),
		ana.key(dict.KeyEVP, "8f3c1a52-6b7d-4e0a-9c11-2d5a7b3e9f01"),
		bruno.key(dict.KeyCPF, "11144477735"),
		bruno.key(dict.KeyPhone, "+5511999990002"),
		padaria.key(dict.KeyCNPJ, "11222333000181"),
		padaria.key(dict.KeyEmail, "contato@paoquente.example.com"),
		// Banco Alfa
		carlos.key(dict.KeyCPF, "39053344705"),
		carlos.key(dict.KeyPhone, "+5521999990003"),
		carlos.key(dict.KeyEVP, "2b9d4e17-a3c8-4f65-8d02-7e1c6a0b5d93"),
		// Banco Gama
		paula.key(dict.KeyEmail, "paula.gomes@example.com"),
		// Banco Beta
		daniela.key(dict.KeyCPF, "16899535009"),
		daniela.key(dict.KeyEmail, "daniela.rocha@example.com"),
		mercadinho.key(dict.KeyCNPJ, "45678912000155"),
		mercadinho.key(dict.KeyPhone, "+5531999990004"),
		// Test accounts for the SPI payment scenarios
		eduardo.key(dict.KeyCPF, "24681357928"),
		eduardo.key(dict.KeyPhone, "+5521999990005"),
		fernanda.key(dict.KeyCPF, "13579246828"),
		fernanda.key(dict.KeyPhone, "+5521999990006"),
		gustavo.key(dict.KeyCPF, "86420975310"),
		gustavo.key(dict.KeyPhone, "+5531999990007"),
		// Test accounts that reject with one reason
		helena.key(dict.KeyCPF, "10293847541"),
		igor.key(dict.KeyCPF, "56473829164"),
		julia.key(dict.KeyCPF, "91827364564"),
		kleber.key(dict.KeyCPF, "37281946546"),
		larissa.key(dict.KeyCPF, "64528193728"),
		marcos.key(dict.KeyCPF, "82910476340"),
		natalia.key(dict.KeyCPF, "45197286300"),
		otavio.key(dict.KeyCPF, "73640812913"),
	}
}
