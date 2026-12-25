package ports

import (
	"context"
	"errors"
	"time"

	"github.com/437i/client-matcher/backend/internal/domain/link"
	"github.com/google/uuid"
)

var (
	ErrLeaseLost             = errors.New("matching lease or revision lost")
	ErrCaseNotFound          = errors.New("matching case not found")
	ErrRevisionConflict      = errors.New("matching case revision conflict")
	ErrCaseNotRetryable      = errors.New("matching case is not retryable")
	ErrAutomaticBlocked      = errors.New("automatic linking blocked")
	ErrRevokedPair           = errors.New("pair previously revoked")
	ErrDiscoveryStateMissing = errors.New("discovery state not initialized")
)

type Lease struct {
	Owner      string
	Generation int64
	Revision   int64
}
type DiscoveryProgress struct {
	CursorCreatedAt   *time.Time
	CursorID          *int64
	ReconcileCursorID *int64
	ReconcileUpperID  *int64
	LastReconciledAt  *time.Time
}
type DiscoveryState struct {
	SourceKey           string
	InitialBoundaryAt   *time.Time
	InitialMaxID        *int64
	InitialMaxCreatedAt *time.Time
	DiscoveryProgress
	InitializedAt     *time.Time
	LastSuccessAt     *time.Time
	AutoWritePaused   bool
	LastErrorCategory *string
}
type Baseline struct {
	BoundaryAt   time.Time
	MaxID        *int64
	MaxCreatedAt *time.Time
	IDs          []int64
	CursorID     *int64 // ID paired with MaxCreatedAt; may differ from MaxID
}
type DiscoveredSite struct {
	SiteID    int64
	CreatedAt *time.Time
}
type DiscoveryRepo interface {
	AcquireDiscovery(context.Context, string, string, time.Duration) (Lease, error)
	// ReadDiscovery возвращает ErrDiscoveryStateMissing, если строка состояния ещё не создана;
	// прочие ошибки хранилища возвращаются как есть.
	ReadDiscovery(context.Context, string) (DiscoveryState, error)
	InitializeDiscovery(context.Context, string, Lease, Baseline) error
	AcceptPage(context.Context, string, Lease, []DiscoveredSite, DiscoveryProgress) error
	SetAutoWritePaused(context.Context, string, bool) error
	ReleaseDiscovery(context.Context, string, Lease) error
	RecordDiscoveryError(context.Context, string, Lease, string) error
}

type MatchingCase struct {
	SiteID                   int64
	SourceCreatedAt          *time.Time
	DiscoveredAt             time.Time
	State                    string
	ReasonCode               *string
	ManualOnly               bool
	SearchStatus             *string
	SearchCompletedAt        *time.Time
	CandidateIDs             []string
	CandidateCount           int
	VerificationStatus       *string
	VerificationCheckedCount int
	EligibleCount            int
	AttemptCount             int
	NextAttemptAt            *time.Time
	Revision                 int64
	LinkedLinkID             *uuid.UUID
	LinkedCRMID              *string
	FirstOpenedAt            *time.Time
	UpdatedAt                time.Time
}
type CaseResult struct {
	State                    string
	ReasonCode               *string
	SearchStatus             *string
	SearchCompletedAt        *time.Time
	CandidateIDs             []string // nil preserves previous candidates
	CandidateCount           int
	VerificationStatus       *string
	VerificationCheckedCount int
	EligibleCount            int
	NextAttemptAt            *time.Time
	// ShadowAutoLink задаёт безопасное теневое событие would_auto_link при фоновом
	// завершении дела; пишется только FinishCase в той же транзакции.
	ShadowAutoLink *ShadowAutoLink
}

// ShadowAutoLink содержит только безопасные агрегаты строгой проверки.
type ShadowAutoLink struct {
	CRMID           string
	RuleVersion     int
	Coverage        string
	Reason          string
	PagesRead       int
	RecordsExamined int
	UniqueRecords   int
	EligibleCount   int
	CompetingCount  int
	Mode            string
}

// CaseSafetyRepo — узкие проверки безопасности перед теневым/автоматическим решением.
type CaseSafetyRepo interface {
	AutoWritePaused(ctx context.Context, sourceKey string) (bool, error)
	LookupBySourceIDs(ctx context.Context, crmID string, siteID int64) (crmOccupied, siteOccupied bool, err error)
	WasPairRevoked(ctx context.Context, siteID int64, crmID string) (bool, error)
}
type CaseFilter struct {
	States          []string
	BeforeUpdatedAt *time.Time
	BeforeSiteID    int64
	Limit           int
}
type CaseRepo interface {
	ClaimCase(context.Context, string, time.Duration) (MatchingCase, Lease, error)
	FinishCase(context.Context, int64, Lease, CaseResult) error
	GetCase(context.Context, int64) (MatchingCase, error)
	ListCases(context.Context, CaseFilter) ([]MatchingCase, error)
	// MarkCaseOpened фиксирует первое открытие дела и возвращает актуальную запись.
	MarkCaseOpened(context.Context, int64) (MatchingCase, error)
	// ActiveLinkBySite возвращает link.ErrNotFound, если активной связи нет.
	ActiveLinkBySite(context.Context, int64) (link.ClientLink, error)
	// ApplyManualRetry атомарно проверяет ревизию, lease, состояние и активную связь,
	// обновляет дело и записывает события retry_requested и итоговое событие.
	ApplyManualRetry(context.Context, int64, int64, CaseResult) (MatchingCase, error)
}

// CaseLeaseReleaser — внутренний узкий порт освобождения захваченного дела без
// смены состояния и расхода попытки (например, на общем cooldown квоты CRM).
type CaseLeaseReleaser interface {
	ReleaseCase(ctx context.Context, siteID int64, lease Lease, nextAttemptAt *time.Time) error
}
type LinkWrite struct {
	Decision link.Decision
	ActorRef string
	// Automatic writes require a live case lease and source key.
	AutomaticLease *Lease
	SourceKey      string
}
type MatchingLinkRepo interface {
	ClientLinkRepo
	SaveLink(context.Context, LinkWrite) (link.ClientLink, error)
	WasPairRevoked(context.Context, int64, string) (bool, error)
}

// CaseAutoLinkRepo — узкий порт автоматической записи поверх SaveLink.
type CaseAutoLinkRepo interface {
	SaveLink(context.Context, LinkWrite) (link.ClientLink, error)
}
