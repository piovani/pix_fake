package customer

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/platform/db/dbtest"
)

const (
	jointID = "c0000000-0000-4000-8000-000000000001"
	soloID  = "c0000000-0000-4000-8000-000000000002"
	cpfAna  = "52998224725"
	cpfBru  = "11144477735"
	cnpjLtd = "11222333000181"
)

type fixture struct {
	svc *Service
	ana Customer
	bru Customer
	ltd Customer
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	pool := dbtest.NewPool(t)
	accounts := ledger.New(pool, noHolders{})
	ctx := context.Background()
	for i, id := range []string{jointID, soloID} {
		if _, err := accounts.Open(ctx, ledger.Account{ID: id, Branch: "0001", Number: fmt.Sprintf("0000000%d", i), HolderName: "Casa", TaxID: cpfAna}); err != nil {
			t.Fatal(err)
		}
	}
	f := &fixture{svc: New(NewPostgres(pool))}
	create := func(kind Kind, name, taxID string) Customer {
		c, err := f.svc.Create(ctx, Customer{Kind: kind, Name: name, TaxID: taxID})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	f.ana, f.bru, f.ltd = create(Person, "Ana Souza", cpfAna), create(Person, "Bruno Lima", cpfBru), create(Company, "Padaria Ltda", cnpjLtd)
	return f
}

func TestCreateValidates(t *testing.T) {
	f := newFixture(t)
	for name, c := range map[string]Customer{
		"no name":           {Kind: Person, TaxID: cpfAna},
		"blank name":        {Kind: Person, Name: "  ", TaxID: cpfAna},
		"person with cnpj":  {Kind: Person, Name: "A", TaxID: cnpjLtd},
		"company with cpf":  {Kind: Company, Name: "A", TaxID: cpfAna},
		"letters in tax id": {Kind: Person, Name: "A", TaxID: "5299822472x"},
		"no kind":           {Name: "A", TaxID: cpfAna},
		"unknown kind":      {Kind: "ROBOT", Name: "A", TaxID: cpfAna},
	} {
		if _, err := f.svc.Create(context.Background(), c); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestCreateAndGet(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	got, err := f.svc.Get(ctx, f.ana.ID)

	if err != nil || got.Name != "Ana Souza" || got.TaxID != cpfAna || got.Kind != Person || got.CreatedAt.IsZero() {
		t.Fatalf("customer = %+v, %v", got, err)
	}
	for _, id := range []string{"c0000000-0000-4000-8000-0000000000ff", "not-a-uuid", "x\x00y", ""} {
		if _, err := f.svc.Get(ctx, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("Get(%q) = %v", id, err)
		}
	}
}

func TestTwoCustomersMayShareATaxIDAndOneMayHaveTwoAccounts(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	twin, err := f.svc.Create(ctx, Customer{Kind: Person, Name: "Ana Souza (outra)", TaxID: cpfAna})
	if err != nil || twin.ID == f.ana.ID {
		t.Fatalf("twin = %+v, %v", twin, err)
	}

	for _, account := range []string{jointID, soloID} {
		if err := f.svc.LinkAccount(ctx, account, f.ana.ID); err != nil {
			t.Fatal(err)
		}
	}

	list, err := f.svc.AccountsOf(ctx, f.ana.ID)
	if err != nil || len(list) != 2 {
		t.Fatalf("accounts of Ana = %+v, %v", list, err)
	}
}

func TestAJointAccountLetsEachOwnerActAlone(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for _, c := range []Customer{f.ana, f.bru} {
		if err := f.svc.LinkAccount(ctx, jointID, c.ID); err != nil {
			t.Fatal(err)
		}
	}

	for _, owner := range []Customer{f.ana, f.bru} {
		for _, action := range []Action{Read, Pay, Manage} {
			if err := f.svc.Authorize(ctx, owner.ID, jointID, action, 1_000_000_00); err != nil {
				t.Errorf("%s %s: %v", owner.Name, action, err)
			}
		}
	}
	list, err := f.svc.AccessOf(ctx, jointID)
	if err != nil || len(list) != 2 || list[0].Role != Owner || list[1].Role != Owner {
		t.Fatalf("access = %+v, %v", list, err)
	}
}

func TestAuthorizeByRole(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(f.svc.LinkAccount(ctx, soloID, f.ltd.ID))
	must(f.svc.Grant(ctx, Access{AccountID: soloID, CustomerID: f.ana.ID, Role: Delegate, MaxAmountCents: 5000}))
	must(f.svc.Grant(ctx, Access{AccountID: soloID, CustomerID: f.bru.ID, Role: ReadOnly}))
	stranger, err := f.svc.Create(ctx, Customer{Kind: Person, Name: "Carlos", TaxID: "39053344705"})
	must(err)

	const missing = "c0000000-0000-4000-8000-0000000000ee"
	for name, tt := range map[string]struct {
		actor, account string
		action         Action
		amount         int64
		want           error
	}{
		"owner reads":               {f.ltd.ID, soloID, Read, 0, nil},
		"owner pays any amount":     {f.ltd.ID, soloID, Pay, 99_999_999, nil},
		"owner manages":             {f.ltd.ID, soloID, Manage, 0, nil},
		"delegate reads":            {f.ana.ID, soloID, Read, 0, nil},
		"delegate pays nothing":     {f.ana.ID, soloID, Pay, 0, nil},
		"delegate pays under":       {f.ana.ID, soloID, Pay, 4999, nil},
		"delegate pays at ceiling":  {f.ana.ID, soloID, Pay, 5000, nil},
		"delegate over the ceiling": {f.ana.ID, soloID, Pay, 5001, ErrDenied},
		"delegate manages":          {f.ana.ID, soloID, Manage, 0, ErrDenied},
		"read only reads":           {f.bru.ID, soloID, Read, 0, nil},
		"read only pays":            {f.bru.ID, soloID, Pay, 1, ErrDenied},
		"read only manages":         {f.bru.ID, soloID, Manage, 0, ErrDenied},
		"stranger reads":            {stranger.ID, soloID, Read, 0, ErrDenied},
		"no actor":                  {"", soloID, Read, 0, ErrDenied},
		"no account":                {f.ltd.ID, "", Read, 0, ErrDenied},
		"actor that is no uuid":     {"x'; DROP TABLE account_access; --", soloID, Read, 0, ErrDenied},
		"actor with a NUL":          {"a\x00b", soloID, Read, 0, ErrDenied},
		"unknown account":           {f.ltd.ID, missing, Read, 0, ErrDenied},
		"owner of another account":  {f.ltd.ID, jointID, Read, 0, ErrDenied},
		"owner, action not defined": {f.ltd.ID, soloID, "fly", 0, ErrDenied},
		"delegate, action not def.": {f.ana.ID, soloID, "fly", 0, ErrDenied},
		"read only, action not def": {f.bru.ID, soloID, "fly", 0, ErrDenied},
	} {
		err := f.svc.Authorize(ctx, tt.actor, tt.account, tt.action, tt.amount)

		if !errors.Is(err, tt.want) {
			t.Errorf("%s: %v, want %v", name, err, tt.want)
		}
	}
}

func TestADelegateWithoutACeilingPaysAnything(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if err := f.svc.Grant(ctx, Access{AccountID: soloID, CustomerID: f.ana.ID, Role: Delegate}); err != nil {
		t.Fatal(err)
	}

	if err := f.svc.Authorize(ctx, f.ana.ID, soloID, Pay, 999_999_999_99); err != nil {
		t.Fatal(err)
	}
}

func TestGrantValidates(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for name, a := range map[string]Access{
		"no account":              {CustomerID: f.ana.ID, Role: Owner},
		"no customer":             {AccountID: soloID, Role: Owner},
		"unknown role":            {AccountID: soloID, CustomerID: f.ana.ID, Role: "ROOT"},
		"negative ceiling":        {AccountID: soloID, CustomerID: f.ana.ID, Role: Delegate, MaxAmountCents: -1},
		"ceiling for an owner":    {AccountID: soloID, CustomerID: f.ana.ID, Role: Owner, MaxAmountCents: 10},
		"ceiling for a read only": {AccountID: soloID, CustomerID: f.ana.ID, Role: ReadOnly, MaxAmountCents: 10},
	} {
		if err := f.svc.Grant(ctx, a); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, a := range map[string]Access{
		"unknown account":  {AccountID: "c0000000-0000-4000-8000-0000000000ee", CustomerID: f.ana.ID, Role: Owner},
		"unknown customer": {AccountID: soloID, CustomerID: "c0000000-0000-4000-8000-0000000000ee", Role: Owner},
		"not a uuid":       {AccountID: "x", CustomerID: f.ana.ID, Role: Owner},
	} {
		if err := f.svc.Grant(ctx, a); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestRevokeAndTheLastOwner(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(f.svc.LinkAccount(ctx, jointID, f.ana.ID))
	must(f.svc.Grant(ctx, Access{AccountID: jointID, CustomerID: f.ltd.ID, Role: Delegate, MaxAmountCents: 100}))

	if err := f.svc.Revoke(ctx, jointID, f.ana.ID); !errors.Is(err, ErrLastOwner) {
		t.Fatalf("revoking the last owner: %v", err)
	}
	if err := f.svc.Grant(ctx, Access{AccountID: jointID, CustomerID: f.ana.ID, Role: ReadOnly}); !errors.Is(err, ErrLastOwner) {
		t.Fatalf("demoting the last owner: %v", err)
	}
	if err := f.svc.Authorize(ctx, f.ana.ID, jointID, Manage, 0); err != nil {
		t.Fatalf("the refused change still took effect: %v", err)
	}

	must(f.svc.LinkAccount(ctx, jointID, f.bru.ID))
	must(f.svc.Revoke(ctx, jointID, f.ana.ID))
	if err := f.svc.Authorize(ctx, f.ana.ID, jointID, Read, 0); !errors.Is(err, ErrDenied) {
		t.Fatalf("a revoked owner is still allowed: %v", err)
	}
	must(f.svc.Revoke(ctx, jointID, f.ltd.ID))
	if err := f.svc.Revoke(ctx, jointID, f.ltd.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoking twice: %v", err)
	}
	if err := f.svc.Revoke(ctx, "not-a-uuid", f.ltd.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoking on a bad account: %v", err)
	}
	if err := f.svc.Revoke(ctx, jointID, f.bru.ID); !errors.Is(err, ErrLastOwner) {
		t.Fatalf("the survivor is the last owner: %v", err)
	}
}

func TestChangingARoleKeepsOneRowAndMovesTheCeiling(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for _, a := range []Access{
		{AccountID: soloID, CustomerID: f.ana.ID, Role: Delegate, MaxAmountCents: 100},
		{AccountID: soloID, CustomerID: f.ana.ID, Role: Delegate, MaxAmountCents: 900},
	} {
		if err := f.svc.Grant(ctx, a); err != nil {
			t.Fatal(err)
		}
	}

	list, err := f.svc.AccessOf(ctx, soloID)

	if err != nil || len(list) != 1 || list[0].MaxAmountCents != 900 {
		t.Fatalf("access = %+v, %v", list, err)
	}
	if err := f.svc.Authorize(ctx, f.ana.ID, soloID, Pay, 500); err != nil {
		t.Fatalf("the new ceiling is not in force: %v", err)
	}
}

func TestTwoOwnersLeavingAtOnceLeaveOne(t *testing.T) {
	const accounts = 25
	pool := dbtest.NewPool(t)
	ledgerAccounts := ledger.New(pool, noHolders{})
	svc := New(NewPostgres(pool))
	ctx := context.Background()
	ana, err := svc.Create(ctx, Customer{Kind: Person, Name: "Ana", TaxID: cpfAna})
	if err != nil {
		t.Fatal(err)
	}
	bru, err := svc.Create(ctx, Customer{Kind: Person, Name: "Bruno", TaxID: cpfBru})
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, accounts)
	for i := range ids {
		a, err := ledgerAccounts.Open(ctx, ledger.Account{Branch: "0001", Number: fmt.Sprintf("%08d", i), HolderName: "Casa", TaxID: cpfAna})
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = a.ID
		for _, c := range []Customer{ana, bru} {
			if err := svc.LinkAccount(ctx, a.ID, c.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for _, account := range ids {
		for _, c := range []Customer{ana, bru} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				if err := svc.Revoke(ctx, account, c.ID); err != nil && !errors.Is(err, ErrLastOwner) {
					t.Errorf("revoke: %v", err)
				}
			}()
		}
	}
	close(start)
	wg.Wait()

	for _, account := range ids {
		left, err := svc.AccessOf(ctx, account)
		if err != nil || len(left) != 1 || left[0].Role != Owner {
			t.Fatalf("account %s keeps %+v, %v; want exactly one owner", account, left, err)
		}
	}
}
