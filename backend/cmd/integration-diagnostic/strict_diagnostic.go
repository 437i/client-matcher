//go:build integrationdiagnostic

package main

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/437i/client-matcher/backend/internal/adapters/outbound/crm/bitrix24"
	sitepg "github.com/437i/client-matcher/backend/internal/adapters/outbound/site/postgres"
	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/application/services"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/domain/matcher"
	"github.com/437i/client-matcher/backend/internal/platform/config"
	"github.com/437i/client-matcher/backend/internal/platform/db"
)

const (
	strictDiagnosticScope          = "strict-verification-diagnostic"
	strictDiagnosticFieldID        = "id"
	strictDiagnosticFieldTitle     = "title"
	strictDiagnosticFieldBirthday  = "ufCrm7_1656048422"
	strictDiagnosticReviewMaxBytes = 1024
)

type strictDiagnosticInput struct {
	SiteID  string                       `json:"site_id"`
	Profile strictDiagnosticProfileInput `json:"profile"`
}

type strictDiagnosticProfileInput struct {
	RuleVersion      int                            `json:"rule_version"`
	PredicateVersion int                            `json:"predicate_version"`
	CharacterClasses []string                       `json:"character_classes"`
	FilterSemantics  strictDiagnosticSemanticsInput `json:"filter_semantics"`
	EntityTypeID     int                            `json:"entity_type_id"`
	Fields           strictDiagnosticFieldsInput    `json:"fields"`
	Visibility       string                         `json:"visibility"`
	VerifiedAt       string                         `json:"verified_at"`
	ValidUntil       string                         `json:"valid_until"`
	ReviewCondition  string                         `json:"review_condition"`
}

type strictDiagnosticSemanticsInput struct {
	Substring         bool `json:"substring"`
	OrLogic           bool `json:"or_logic"`
	CaseInsensitive   bool `json:"case_insensitive"`
	UnicodeNormalized bool `json:"unicode_normalized"`
	YoEquivalent      bool `json:"yo_equivalent"`
	HyphenLiteral     bool `json:"hyphen_literal"`
}

type strictDiagnosticFieldsInput struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Birthday string `json:"birthday"`
}

type strictDiagnosticReport struct {
	Stages      []services.StrictVerificationDiagnosticStageResult `json:"stages"`
	PlanChanged bool                                               `json:"plan_changed"`
}

func decodeStrictDiagnosticInput(data []byte, now time.Time) (strictDiagnosticInput, ports.StrictVerificationProfile, error) {
	var input strictDiagnosticInput
	if len(data) > maxInput || !decodeStrictInput(data, &input) {
		return strictDiagnosticInput{}, ports.StrictVerificationProfile{}, errInput
	}
	profile, ok := input.profile(now)
	if !ok {
		return strictDiagnosticInput{}, ports.StrictVerificationProfile{}, errInput
	}
	return input, profile, nil
}

func (in strictDiagnosticInput) profile(now time.Time) (ports.StrictVerificationProfile, bool) {
	if canonicalID(in.SiteID) == 0 {
		return ports.StrictVerificationProfile{}, false
	}
	p := in.Profile
	if !matcher.StrictRuleVersionCompatible(p.RuleVersion) || p.PredicateVersion != ports.StrictPredicateVersion {
		return ports.StrictVerificationProfile{}, false
	}
	if len(p.CharacterClasses) == 0 {
		return ports.StrictVerificationProfile{}, false
	}
	classes := make([]ports.StrictCharacterClass, 0, len(p.CharacterClasses))
	for _, raw := range p.CharacterClasses {
		class := ports.StrictCharacterClass(raw)
		if !ports.StrictCharacterClassValid(class) {
			return ports.StrictVerificationProfile{}, false
		}
		classes = append(classes, class)
	}
	if !p.FilterSemantics.Substring || !p.FilterSemantics.OrLogic {
		return ports.StrictVerificationProfile{}, false
	}
	if p.EntityTypeID != entityType {
		return ports.StrictVerificationProfile{}, false
	}
	if p.Fields.ID != strictDiagnosticFieldID || p.Fields.Title != strictDiagnosticFieldTitle || p.Fields.Birthday != strictDiagnosticFieldBirthday {
		return ports.StrictVerificationProfile{}, false
	}
	visibility := ports.StrictVisibilityScope(p.Visibility)
	if !ports.StrictVisibilityScopeValid(visibility) {
		return ports.StrictVerificationProfile{}, false
	}
	verifiedAt, err := time.Parse(time.RFC3339, p.VerifiedAt)
	if err != nil {
		return ports.StrictVerificationProfile{}, false
	}
	validUntil, err := time.Parse(time.RFC3339, p.ValidUntil)
	if err != nil || !validUntil.After(verifiedAt) {
		return ports.StrictVerificationProfile{}, false
	}
	if now.Before(verifiedAt) || now.After(validUntil) {
		return ports.StrictVerificationProfile{}, false
	}
	if p.ReviewCondition == "" || strings.TrimSpace(p.ReviewCondition) == "" ||
		len(p.ReviewCondition) > strictDiagnosticReviewMaxBytes || strings.ContainsFunc(p.ReviewCondition, unicode.IsControl) {
		return ports.StrictVerificationProfile{}, false
	}
	return ports.StrictVerificationProfile{
		RuleVersion:      p.RuleVersion,
		PredicateVersion: p.PredicateVersion,
		CharacterClasses: classes,
		FilterSemantics: &ports.StrictTitleFilterSemantics{
			Substring:         p.FilterSemantics.Substring,
			OrLogic:           p.FilterSemantics.OrLogic,
			CaseInsensitive:   p.FilterSemantics.CaseInsensitive,
			UnicodeNormalized: p.FilterSemantics.UnicodeNormalized,
			YoEquivalent:      p.FilterSemantics.YoEquivalent,
			HyphenLiteral:     p.FilterSemantics.HyphenLiteral,
		},
		EntityTypeID: p.EntityTypeID,
		Fields: ports.StrictVerificationFields{
			ID:       p.Fields.ID,
			Title:    p.Fields.Title,
			Birthday: p.Fields.Birthday,
		},
		Visibility:      visibility,
		VerifiedAt:      verifiedAt,
		ValidUntil:      validUntil,
		ReviewCondition: p.ReviewCondition,
	}, true
}

func readStrictDiagnosticInput(path string, now time.Time) (strictDiagnosticInput, ports.StrictVerificationProfile, error) {
	if path == "" {
		return strictDiagnosticInput{}, ports.StrictVerificationProfile{}, errInput
	}
	data, err := readPrivateInput(path)
	if err != nil {
		return strictDiagnosticInput{}, ports.StrictVerificationProfile{}, errInput
	}
	return decodeStrictDiagnosticInput(data, now)
}

func executeStrictDiagnostic(ctx context.Context, path string, cfg config.Config, transport http.RoundTripper) (report, int) {
	input, profile, err := readStrictDiagnosticInput(path, time.Now())
	if err != nil {
		return report{Scope: strictDiagnosticScope, Overall: "BLOCKED", Error: "INVALID_INPUT"}, 2
	}
	owner := &db.ConnectionOwner{}
	owner.SetPhase(ctx)
	defer owner.Close()
	pool, err := db.NewDiagnosticPool(ctx, cfg.SiteDB, owner, false)
	if err != nil {
		return strictDiagnosticFailure(err)
	}
	defer func() {
		owner.Close()
		pool.Close()
	}()
	siteReader := sitepg.NewSiteRepo(pool)
	sdk, _, closeTransport := newBitrixClient(bitrixLoopbackURL, transport)
	defer closeTransport()
	verifier := bitrix24.NewWithClientOptions(sdk, strictDiagnosticVerificationOptions(cfg))
	return runStrictDiagnostic(ctx, input, profile, siteReader, verifier)
}

func strictDiagnosticVerificationOptions(cfg config.Config) bitrix24.Options {
	return bitrix24.Options{
		VerificationMaxPages:        cfg.Discovery.VerificationMaxPages,
		VerificationTimeout:         cfg.Discovery.VerificationTimeout,
		VerificationPredicateLimit:  cfg.Discovery.VerificationPredicateLimit,
		VerificationMaxHTTPAttempts: cfg.Discovery.VerificationMaxHTTPAttempts,
		VerificationPagePause:       cfg.Discovery.VerificationPagePause,
		VerificationPagePauseSet:    true,
		VerificationCooldownBase:    cfg.Discovery.VerificationCooldownBase,
		VerificationCooldownMax:     cfg.Discovery.VerificationCooldownMax,
	}
}

func runStrictDiagnostic(ctx context.Context, input strictDiagnosticInput, profile ports.StrictVerificationProfile, site ports.SiteReader, verifier ports.CRMStrictVerifier) (report, int) {
	svc, err := services.NewStrictVerificationDiagnosticService(site, verifier, services.StrictVerificationDiagnosticOptions{
		Clock:         ports.SystemClock{},
		StrictProfile: profile,
	})
	if err != nil {
		return strictDiagnosticFailure(err)
	}
	result, err := svc.Run(ctx, canonicalID(input.SiteID))
	if err != nil {
		return strictDiagnosticFailure(err)
	}
	overall, code := strictDiagnosticOutcome(result)
	return report{
		Scope:   strictDiagnosticScope,
		Overall: overall,
		StrictDiagnostic: &strictDiagnosticReport{
			Stages:      result.Stages,
			PlanChanged: result.PlanChanged,
		},
	}, code
}

func strictDiagnosticOutcome(result services.StrictVerificationDiagnosticResult) (string, int) {
	if len(result.Stages) == 2 && result.Stages[0].Coverage == string(ports.StrictCoverageComplete) &&
		result.Stages[1].Coverage == string(ports.StrictCoverageComplete) && !result.PlanChanged {
		return "COMPLETE", 0
	}
	return "INCOMPLETE", 1
}

func strictDiagnosticFailure(err error) (report, int) {
	overall, code := "FAIL", 1
	switch {
	case errors.Is(err, services.ErrInvalidStrictDiagnosticSiteID):
		overall, code = "BLOCKED", 2
		return report{Scope: strictDiagnosticScope, Overall: overall, Error: "INVALID_INPUT"}, code
	case errors.Is(err, client.ErrSiteNotFound):
		return report{Scope: strictDiagnosticScope, Overall: "BLOCKED", Error: "SITE_NOT_FOUND"}, 2
	case errors.Is(err, client.ErrInvalidSourceData):
		return report{Scope: strictDiagnosticScope, Overall: overall, Error: "SITE_INVALID_DATA"}, code
	case errors.Is(err, context.Canceled):
		return report{Scope: strictDiagnosticScope, Overall: overall, Error: "CANCELED"}, code
	case errors.Is(err, context.DeadlineExceeded):
		return report{Scope: strictDiagnosticScope, Overall: overall, Error: "TIMEOUT"}, code
	case errors.Is(err, ports.ErrSiteSourceUnavailable):
		return report{Scope: strictDiagnosticScope, Overall: overall, Error: "SITE_UNAVAILABLE"}, code
	case errors.Is(err, ports.ErrCRMSourceUnavailable), errors.Is(err, ports.ErrCRMSearchFailed):
		return report{Scope: strictDiagnosticScope, Overall: overall, Error: "CRM_UNAVAILABLE"}, code
	case errors.Is(err, ports.ErrCRMSourceInvalidResponse):
		return report{Scope: strictDiagnosticScope, Overall: overall, Error: "CRM_INVALID_RESPONSE"}, code
	default:
		return report{Scope: strictDiagnosticScope, Overall: overall, Error: "DIAGNOSTIC_FAILED"}, code
	}
}
