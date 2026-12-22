package dict

import (
	"context"
	"errors"
	"pixfake/mock/dict/internal/clock"
	"slices"
	"time"
)

// The claims of a key: its owner moving it to another participant (PORTABILITY), or a person proving to hold a phone
// that is registered to someone else (OWNERSHIP). The claimer's participant opens it, the donor's acknowledges and
// confirms or cancels it, and the claimer's completes it. Nothing moves by itself: after a deadline the party that may
// act by DEFAULT_OPERATION still has to.

type ClaimType string

const (
	ClaimOwnership   ClaimType = "OWNERSHIP"
	ClaimPortability ClaimType = "PORTABILITY"
)

type ClaimStatus string

const (
	ClaimOpen      ClaimStatus = "OPEN"
	ClaimWaiting   ClaimStatus = "WAITING_RESOLUTION"
	ClaimConfirmed ClaimStatus = "CONFIRMED"
	ClaimCancelled ClaimStatus = "CANCELLED"
	ClaimCompleted ClaimStatus = "COMPLETED"
)

// Over tells a claim that changes no more.
func (s ClaimStatus) Over() bool { return s == ClaimCancelled || s == ClaimCompleted }

// Reasons of an operation on a claim.
const (
	ClaimUserRequested  Reason = "USER_REQUESTED"
	ClaimAccountClosure Reason = "ACCOUNT_CLOSURE"
	ClaimFraud          Reason = "FRAUD"
	ClaimCourtOrder     Reason = "COURT_ORDER"
	ClaimDefault        Reason = "DEFAULT_OPERATION"
	ClaimReconciliation Reason = "RECONCILIATION"
	ClaimRFBValidation  Reason = "RFB_VALIDATION"
)

// Who cancelled a claim.
const (
	CancelledByDonor   = "DONOR"
	CancelledByClaimer = "CLAIMER"
)

type Claim struct {
	ID               string
	Type             ClaimType
	Key              string
	KeyType          KeyType
	ClaimerAccount   Account
	Claimer          Owner
	DonorParticipant string
	Status           ClaimStatus
	// the donor acts until ResolutionPeriodEnd; an ownership claim is completed from CompletionPeriodEnd on
	ResolutionPeriodEnd time.Time
	CompletionPeriodEnd time.Time
	Created             time.Time
	LastModified        time.Time
	ConfirmReason       Reason
	CancelReason        Reason
	CancelledBy         string
	// of the donor's entry, which a portability keeps
	KeyOwnershipDate time.Time
	// of the completion
	CompleteRequestID string
	EntryCreationDate time.Time
}

// ErrClaimExists is returned by SaveClaim when the key has another claim that is not over.
var ErrClaimExists = errors.New("dict: the key has an open claim")

// ClaimTx is a transaction over the claims and the entries a confirmation and a completion move.
type ClaimTx interface {
	Claim(ctx context.Context, id string) (Claim, error) // ErrNotFound
	OpenClaim(ctx context.Context, key string) (Claim, bool, error)
	SaveClaim(ctx context.Context, c Claim) error
	Entry(ctx context.Context, key string) (Entry, error) // ErrNotFound
	AddEntry(ctx context.Context, e Entry, requestID string) error
	RemoveEntry(ctx context.Context, key string) error
}

type ClaimRepository interface {
	InClaimTx(ctx context.Context, fn func(ClaimTx) error) error
	// Claims lists the claims that match the filter, oldest change first.
	Claims(ctx context.Context, f ClaimFilter) ([]Claim, error)
}

type ClaimFilter struct {
	Participant    string
	Donor, Claimer bool // which side Participant is on; either one
	Status         []ClaimStatus
	Type           ClaimType
	ModifiedAfter  time.Time
	ModifiedBefore time.Time
	Limit          int
}

// Deadlines of the claims (DICT defaults).
const (
	DefaultResolutionPeriod = 7 * 24 * time.Hour
	DefaultCompletionPeriod = 14 * 24 * time.Hour
)

// ClaimService holds the rules of the claims, apart from those of the entries.
type ClaimService struct {
	repo                   ClaimRepository
	resolution, completion time.Duration
	now                    func() time.Time
	newID                  func() string
}

func NewClaimService(repo ClaimRepository) *ClaimService {
	return &ClaimService{repo: repo, resolution: DefaultResolutionPeriod, completion: DefaultCompletionPeriod,
		now: clock.Now, newID: NewEVP}
}

// WithPeriods shortens or stretches the deadlines; zero keeps the default.
func (s *ClaimService) WithPeriods(resolution, completion time.Duration) *ClaimService {
	if resolution > 0 {
		s.resolution = resolution
	}
	if completion > 0 {
		s.completion = completion
	}
	return s
}

func (s *ClaimService) stamp() time.Time { return s.now().UTC().Truncate(time.Millisecond) }

// Locked tells whether the key is under a claim that is not over, which holds its entry as it is.
func (s *ClaimService) Locked(ctx context.Context, key string) (bool, error) {
	var locked bool
	err := s.repo.InClaimTx(ctx, func(tx ClaimTx) (err error) {
		_, locked, err = tx.OpenClaim(ctx, key)
		return err
	})
	return locked, err
}

type CreateClaimInput struct {
	Type    ClaimType
	Key     string
	KeyType KeyType
	Account Account
	Claimer Owner
}

func (s *ClaimService) Create(ctx context.Context, caller string, in CreateClaimInput) (Claim, error) {
	var v violations
	if in.Type != ClaimOwnership && in.Type != ClaimPortability {
		v.add("claim.type", string(in.Type), "Unknown claim type")
	}
	if !validKeyType(in.KeyType) || in.KeyType == KeyEVP || (in.Type == ClaimOwnership && in.KeyType != KeyPhone) {
		v.add("claim.keyType", string(in.KeyType), "This type of key cannot be claimed this way")
	} else {
		validateKey("claim.key", in.KeyType, in.Key, &v)
	}
	validateAccount("claim.claimerAccount", in.Account, &v)
	validateOwner("claim.claimer", in.Claimer, &v)
	if len(v) > 0 {
		return Claim{}, invalid(KindClaimInvalid, "Claim has invalid fields", v)
	}
	if in.Account.Type == AccountSalary {
		return Claim{}, newError(KindAccountTypeInvalid, "A key cannot be claimed to an account of type SLRY")
	}
	if in.Account.Participant != caller {
		return Claim{}, newError(KindForbidden, "Only the participant of the claimer opens a claim")
	}

	now := s.stamp()
	out := Claim{ID: s.newID(), Type: in.Type, Key: in.Key, KeyType: in.KeyType, ClaimerAccount: in.Account, Claimer: in.Claimer,
		Status: ClaimOpen, ResolutionPeriodEnd: now.Add(s.resolution), CompletionPeriodEnd: now.Add(s.completion),
		Created: now, LastModified: now}
	err := s.repo.InClaimTx(ctx, func(tx ClaimTx) error {
		if _, open, err := tx.OpenClaim(ctx, in.Key); err != nil {
			return err
		} else if open {
			return newError(KindClaimExists, "There is already a claim of this key")
		}
		e, err := tx.Entry(ctx, in.Key)
		if errors.Is(err, ErrNotFound) {
			return newError(KindClaimKeyNotFound, "The key is not registered: create the entry instead")
		}
		if err != nil {
			return err
		}
		samePerson := e.Owner.TaxID == in.Claimer.TaxID
		switch {
		case samePerson && sameAccount(e.Account, in.Account):
			return newError(KindClaimEntryExists, "The entry the claim would make exists")
		case in.Type == ClaimPortability && (!samePerson || e.Account.Participant == caller):
			return newError(KindClaimTypeInconsistent, "A portability moves the key of the same person from another participant")
		case in.Type == ClaimOwnership && samePerson:
			return newError(KindClaimTypeInconsistent, "An ownership claim is of a key registered to another person")
		}
		out.DonorParticipant = e.Account.Participant
		return tx.SaveClaim(ctx, out)
	})
	if errors.Is(err, ErrClaimExists) {
		err = newError(KindClaimExists, "There is already a claim of this key")
	}
	return out, err
}

func claimNotFound() error { return newError(KindNotFound, "Claim not found") }

// Get returns a claim to its donor or claimer, and to nobody else.
func (s *ClaimService) Get(ctx context.Context, caller, id string) (Claim, error) {
	return s.change(ctx, caller, id, func(ClaimTx, *Claim) (bool, error) { return false, nil })
}

// change runs fn on a claim of the caller, in one transaction, and saves it when fn says it changed.
func (s *ClaimService) change(ctx context.Context, caller, id string, fn func(tx ClaimTx, c *Claim) (bool, error)) (Claim, error) {
	var out Claim
	err := s.repo.InClaimTx(ctx, func(tx ClaimTx) error {
		c, err := tx.Claim(ctx, id)
		if errors.Is(err, ErrNotFound) || (err == nil && caller != c.DonorParticipant && caller != c.ClaimerAccount.Participant) {
			return claimNotFound()
		}
		if err != nil {
			return err
		}
		changed, err := fn(tx, &c)
		if err != nil {
			return err
		}
		if changed {
			c.LastModified = s.stamp()
			if err := tx.SaveClaim(ctx, c); err != nil {
				return err
			}
		}
		out = c
		return nil
	})
	return out, err
}

func operation(detail string) error { return newError(KindClaimOperation, detail) }

func (s *ClaimService) Acknowledge(ctx context.Context, caller, id string) (Claim, error) {
	return s.change(ctx, caller, id, func(_ ClaimTx, c *Claim) (bool, error) {
		switch {
		case caller != c.DonorParticipant:
			return false, newError(KindForbidden, "Only the donor acknowledges a claim")
		case c.Status == ClaimWaiting:
			return false, nil
		case c.Status != ClaimOpen:
			return false, operation("Only an OPEN claim is acknowledged")
		}
		c.Status = ClaimWaiting
		return true, nil
	})
}

// Confirm is the donor letting the key go: its entry is removed.
func (s *ClaimService) Confirm(ctx context.Context, caller, id string, reason Reason) (Claim, error) {
	return s.change(ctx, caller, id, func(tx ClaimTx, c *Claim) (bool, error) {
		switch {
		case caller != c.DonorParticipant:
			return false, newError(KindForbidden, "Only the donor confirms a claim")
		case c.Status == ClaimConfirmed && c.ConfirmReason == reason:
			return false, nil
		case c.Status != ClaimWaiting:
			return false, operation("Only a claim waiting for resolution is confirmed")
		case reason == ClaimAccountClosure && c.Type == ClaimPortability, reason == ClaimUserRequested:
		case reason == ClaimDefault && c.Type == ClaimOwnership:
			if s.now().Before(c.ResolutionPeriodEnd) {
				return false, newError(KindClaimResolutionPeriod, "The resolution period has not ended")
			}
		default:
			return false, operation("This reason does not confirm this claim")
		}
		e, err := tx.Entry(ctx, c.Key)
		if err != nil {
			return false, mapNotFound(err)
		}
		if err := tx.RemoveEntry(ctx, c.Key); err != nil {
			return false, err
		}
		c.Status, c.ConfirmReason, c.KeyOwnershipDate = ClaimConfirmed, reason, e.KeyOwnershipDate
		if reason == ClaimUserRequested {
			c.CompletionPeriodEnd = s.stamp() // the donor's customer agreed: the claimer may complete at once
		}
		return true, nil
	})
}

// mayCancel tells whether this side may cancel the claim, as it is, for the reason.
func (s *ClaimService) mayCancel(c Claim, donor bool, reason Reason) error {
	exception := []Reason{ClaimFraud, ClaimReconciliation, ClaimRFBValidation}
	switch {
	case c.Status.Over():
		return operation("The claim is over")
	case c.Type == ClaimPortability && c.Status == ClaimConfirmed && (donor || !slices.Contains(exception, reason)):
		return operation("A confirmed portability is cancelled only by the claimer, for FRAUD, RECONCILIATION or RFB_VALIDATION")
	case c.Type == ClaimPortability && c.Status == ClaimWaiting && reason == ClaimReconciliation:
		return operation("RECONCILIATION does not cancel a claim waiting for resolution")
	}
	var allowed bool
	if c.Type == ClaimPortability {
		switch reason {
		case ClaimUserRequested, ClaimFraud:
			allowed = true
		case ClaimAccountClosure, ClaimReconciliation, ClaimRFBValidation:
			allowed = !donor
		case ClaimCourtOrder, ClaimDefault:
			allowed = donor
		}
	} else {
		switch reason {
		case ClaimFraud:
			allowed = true
		case ClaimCourtOrder:
			allowed = donor
		case ClaimUserRequested, ClaimAccountClosure, ClaimReconciliation, ClaimRFBValidation, ClaimDefault:
			allowed = !donor
		}
	}
	if !allowed {
		return newError(KindForbidden, "This side cannot cancel this claim for this reason")
	}
	if reason == ClaimDefault && s.now().Before(c.ResolutionPeriodEnd) {
		return newError(KindClaimResolutionPeriod, "The resolution period has not ended")
	}
	return nil
}

// Cancel ends a claim. An entry a confirmation removed does not come back.
func (s *ClaimService) Cancel(ctx context.Context, caller, id string, reason Reason) (Claim, error) {
	return s.change(ctx, caller, id, func(_ ClaimTx, c *Claim) (bool, error) {
		donor := caller == c.DonorParticipant
		by := CancelledByClaimer
		if donor && caller != c.ClaimerAccount.Participant {
			by = CancelledByDonor
		}
		if c.Status == ClaimCancelled && c.CancelReason == reason && c.CancelledBy == by {
			return false, nil
		}
		// a participant that is both sides (an ownership claim between its own customers) may do what either may
		err := s.mayCancel(*c, donor, reason)
		if err != nil && donor && caller == c.ClaimerAccount.Participant {
			err = s.mayCancel(*c, false, reason)
		}
		if err != nil {
			return false, err
		}
		c.Status, c.CancelReason, c.CancelledBy = ClaimCancelled, reason, by
		return true, nil
	})
}

// Complete is the claimer taking the key: its entry is created.
func (s *ClaimService) Complete(ctx context.Context, caller, id, requestID string) (Claim, error) {
	var v violations
	validateRegexp("requestId", requestID, requestIDRe, &v)
	if len(v) > 0 {
		return Claim{}, invalid(KindBadRequest, "Request has invalid fields", v)
	}
	return s.change(ctx, caller, id, func(tx ClaimTx, c *Claim) (bool, error) {
		switch {
		case caller != c.ClaimerAccount.Participant:
			return false, newError(KindForbidden, "Only the claimer completes a claim")
		case c.Status == ClaimCompleted && c.CompleteRequestID == requestID:
			return false, nil
		case c.Status != ClaimConfirmed:
			return false, operation("Only a confirmed claim is completed")
		case c.Type == ClaimOwnership && s.now().Before(c.CompletionPeriodEnd):
			return false, newError(KindClaimCompletionPeriod, "The completion period has not ended")
		}
		now := s.stamp()
		e := Entry{Key: c.Key, KeyType: c.KeyType, Account: c.ClaimerAccount, Owner: c.Claimer, CreationDate: now,
			KeyOwnershipDate: now, RequestID: requestID}
		if c.Type == ClaimPortability {
			e.KeyOwnershipDate = c.KeyOwnershipDate
		}
		var err error
		if e.CID, err = CID(e, requestID); err != nil {
			return false, err
		}
		if err := tx.AddEntry(ctx, e, requestID); errors.Is(err, ErrKeyExists) {
			return false, newError(KindClaimEntryExists, "The key was registered again")
		} else if errors.Is(err, ErrRequestIDUsed) {
			return false, newError(KindRequestIDAlreadyUsed, "RequestId was already used")
		} else if err != nil {
			return false, err
		}
		c.Status, c.CompleteRequestID, c.EntryCreationDate, c.KeyOwnershipDate = ClaimCompleted, requestID, now, e.KeyOwnershipDate
		return true, nil
	})
}

type ListClaimsInput = ClaimFilter

// List returns the claims of the caller, and whether there are more than the limit.
func (s *ClaimService) List(ctx context.Context, caller string, f ListClaimsInput) ([]Claim, bool, error) {
	if f.Participant != caller {
		return nil, false, newError(KindForbidden, "Participant must be the participant making the request")
	}
	if f.Limit <= 0 || f.Limit > 1000 {
		f.Limit = 100
	}
	if !f.Donor && !f.Claimer {
		f.Donor, f.Claimer = true, true
	}
	limit := f.Limit
	f.Limit++
	list, err := s.repo.Claims(ctx, f)
	if err != nil {
		return nil, false, err
	}
	if len(list) > limit {
		return list[:limit], true, nil
	}
	return list, false, nil
}
