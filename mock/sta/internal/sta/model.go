package sta

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const BacenISPB = "00038166"

type Status string

const (
	StatusAccepted Status = "habilitado"
	StatusActive   Status = "ativado"
	StatusInactive Status = "desativado"
)

const (
	MessageAccepted  = "Arquivo aceito"
	MessageActivated = "Certificado digital aceito e ativado"
	MessageRejected  = "Arquivo rejeitado"
)

const (
	RoleProponent    = "proponent"
	RoleConfirmation = "confirmacao"
)

const (
	AuditCertificate = "certificate"
	AuditConnection  = "connection"
)

const (
	ProposalPending  = "pendente"
	ProposalApproved = "aprovada"
	ProposalRejected = "rejeitada"
)

const MaxJustification = 1000

type Certificate struct {
	Serial             string     `json:"serial"`
	CA                 string     `json:"ca"`
	ISPB               string     `json:"ispb"`
	FileCode           string     `json:"file_code"`
	Subject            string     `json:"subject"`
	NotBefore          time.Time  `json:"not_before"`
	NotAfter           time.Time  `json:"not_after"`
	Status             Status     `json:"status"`
	PublicKey          []byte     `json:"-"`
	KeyHash            string     `json:"key_sha256"`
	PEM                string     `json:"-"`
	AcceptedAt         time.Time  `json:"accepted_at"`
	ActivateAt         time.Time  `json:"activate_at"`
	ActivatedAt        *time.Time `json:"activated_at,omitempty"`
	DeactivatedAt      *time.Time `json:"deactivated_at,omitempty"`
	DeactivationReason string     `json:"deactivation_reason,omitempty"`
	ChangedAt          time.Time  `json:"changed_at"`
}

type Proposal struct {
	ID            int64      `json:"id"`
	Serial        string     `json:"serial"`
	ISPB          string     `json:"ispb"`
	Proponent     string     `json:"proponent"`
	Justification string     `json:"justification,omitempty"`
	Status        string     `json:"status"`
	CreatedAt     time.Time  `json:"created_at"`
	DecidedBy     string     `json:"decided_by,omitempty"`
	DecidedAt     *time.Time `json:"decided_at,omitempty"`
}

type AuditEntry struct {
	ID      int64     `json:"id"`
	At      time.Time `json:"at"`
	Kind    string    `json:"kind"`
	Action  string    `json:"action"`
	Actor   string    `json:"actor"`
	ISPB    string    `json:"ispb"`
	Subject string    `json:"subject"`
	Detail  string    `json:"detail,omitempty"`
}

type Operator struct {
	Name  string `json:"name"`
	Role  string `json:"role"`
	Token string `json:"token"`
}

var (
	ErrNotFound        = errors.New("not found")
	ErrDuplicateKey    = errors.New("duplicate public key")
	ErrDuplicateSerial = errors.New("duplicate serial")
)

type Store interface {
	InsertCertificate(ctx context.Context, c Certificate) error
	GetCertificate(ctx context.Context, serial string) (Certificate, error)
	ListCertificates(ctx context.Context) ([]Certificate, error)
	UpdateCertificate(ctx context.Context, c Certificate) error
	AddIP(ctx context.Context, ispb, ip string) (bool, error)
	RemoveIP(ctx context.Context, ispb, ip string) (bool, error)
	ListIPs(ctx context.Context, ispb string) ([]string, error)
	InsertProposal(ctx context.Context, p Proposal) (Proposal, error)
	GetProposal(ctx context.Context, id int64) (Proposal, error)
	UpdateProposal(ctx context.Context, p Proposal) error
	ListProposals(ctx context.Context) ([]Proposal, error)
	AppendAudit(ctx context.Context, e AuditEntry) error
	ListAudit(ctx context.Context) ([]AuditEntry, error)
	SetCRL(ctx context.Context, pem []byte) error
	GetCRL(ctx context.Context) ([]byte, error)
	Reset(ctx context.Context) error
}

type Kind int

const (
	KindInvalid Kind = iota + 1
	KindForbidden
	KindNotFound
	KindConflict
)

type Error struct {
	Kind Kind
	Msg  string
}

func (e *Error) Error() string { return e.Msg }

func failf(kind Kind, format string, args ...any) *Error {
	return &Error{Kind: kind, Msg: fmt.Sprintf(format, args...)}
}

type Rejection struct {
	Rule   string
	Reason string
}

func (r *Rejection) Error() string { return r.Rule + ": " + r.Reason }

func reject(rule, format string, args ...any) *Rejection {
	return &Rejection{Rule: rule, Reason: fmt.Sprintf(format, args...)}
}
