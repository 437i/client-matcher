package config

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/matcher"
)

const (
	CRMCSV              = "csv"
	CRMBitrix24         = "bitrix24"
	SiteCSV             = "csv"
	SitePostgres        = "postgres"
	TransportDirect     = "direct"
	TransportProduction = "production-direct"
)

// Фиксированная сущность и поля Bitrix24 для подтверждённого профиля
// day_and_title. Значения соответствуют константам адаптера
// internal/adapters/outbound/crm/bitrix24 (entityTypeID, titleField,
// birthdayField); адаптер дополнительно перепроверяет профиль.
const (
	strictEntityTypeID            = 135
	strictFieldID                 = "id"
	strictFieldTitle              = "title"
	strictFieldBirthday           = "ufCrm7_1656048422"
	strictReviewConditionMaxBytes = 1024
)

// strictProfileEnvKeys — полная группа переменных подтверждённого профиля.
// Профиль активен только при хотя бы одной непустой переменной группы.
var strictProfileEnvKeys = []string{
	"VERIFICATION_PROFILE_RULE_VERSION",
	"VERIFICATION_PROFILE_PREDICATE_VERSION",
	"VERIFICATION_PROFILE_CHARACTER_CLASSES",
	"VERIFICATION_PROFILE_FILTER_SUBSTRING",
	"VERIFICATION_PROFILE_FILTER_OR_LOGIC",
	"VERIFICATION_PROFILE_FILTER_CASE_INSENSITIVE",
	"VERIFICATION_PROFILE_FILTER_UNICODE_NORMALIZED",
	"VERIFICATION_PROFILE_FILTER_YO_EQUIVALENT",
	"VERIFICATION_PROFILE_FILTER_HYPHEN_LITERAL",
	"VERIFICATION_PROFILE_ENTITY_TYPE_ID",
	"VERIFICATION_PROFILE_FIELD_ID",
	"VERIFICATION_PROFILE_FIELD_TITLE",
	"VERIFICATION_PROFILE_FIELD_BIRTHDAY",
	"VERIFICATION_PROFILE_VISIBILITY",
	"VERIFICATION_PROFILE_VERIFIED_AT",
	"VERIFICATION_PROFILE_VALID_UNTIL",
	"VERIFICATION_PROFILE_REVIEW_CONDITION",
}

type Config struct {
	CorrectionEnabled  bool
	CRMSource          string
	Bitrix24WebhookURL string
	SiteSource         string
	DBTransport        string
	SiteDB             DBConfig
	DB                 DBConfig
	Server             ServerConfig
	CSV                CSVConfig
	Discovery          DiscoveryConfig
	StrictProfile      *ports.StrictVerificationProfile
}

type DiscoveryConfig struct {
	Enabled                     bool
	AutoLinkEnabled             bool
	Interval                    time.Duration
	BatchSize                   int
	MaxBaselineIDs              int
	Overlap                     time.Duration
	ReconciliationInterval      time.Duration
	WorkerConcurrency           int
	MaxAttempts                 int
	BackoffBase                 time.Duration
	BackoffMax                  time.Duration
	VerificationMaxPages        int
	VerificationTimeout         time.Duration
	VerificationMaxAge          time.Duration
	CaseProcessingTimeout       time.Duration
	VerificationMaxHTTPAttempts int
	VerificationCooldownBase    time.Duration
	VerificationCooldownMax     time.Duration
	VerificationPagePause       time.Duration
	VerificationPredicateLimit  int
	Lease                       time.Duration
	Timeout                     time.Duration
}

type DBConfig struct {
	Host     string
	Port     string
	User     string
	Password string
	Name     string
	SSLMode  string
}

type ServerConfig struct {
	Addr string
}

type CSVConfig struct {
	CRMPath  string
	SitePath string
}

type envReader struct {
	errs []error
}

func (r *envReader) required(key string) string {
	v := os.Getenv(key)
	if v == "" {
		r.errs = append(r.errs, fmt.Errorf("%s is required", key))
	}
	return v
}

func (r *envReader) optional(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func Load() (Config, error) {
	r := &envReader{}
	source := r.optional("SITE_SOURCE", SiteCSV)

	cfg := Config{
		CRMSource:   r.optional("CRM_SOURCE", CRMCSV),
		SiteSource:  source,
		DBTransport: r.optional("DB_TRANSPORT", TransportDirect),
		Server:      ServerConfig{Addr: ":" + r.optional("PORT", "8080")},
	}
	if raw, present := os.LookupEnv("CORRECTION_ENABLED"); present {
		switch raw {
		case "true":
			cfg.CorrectionEnabled = true
		case "false":
		default:
			r.errs = append(r.errs, errors.New("CORRECTION_ENABLED must be true or false"))
		}
	}
	switch cfg.CRMSource {
	case CRMCSV:
		cfg.CSV.CRMPath = r.required("CRM_PATH")
	case CRMBitrix24:
		cfg.Bitrix24WebhookURL = r.required("WEBHOOK_URL")
		if cfg.Bitrix24WebhookURL != "" {
			if err := ValidateBitrix24WebhookURL(cfg.Bitrix24WebhookURL); err != nil {
				r.errs = append(r.errs, err)
			}
		}
	default:
		r.errs = append(r.errs, errors.New("CRM_SOURCE must be csv or bitrix24"))
	}
	if source != SiteCSV && source != SitePostgres {
		r.errs = append(r.errs, errors.New("SITE_SOURCE must be csv or postgres"))
	}
	switch cfg.DBTransport {
	case TransportDirect:
		cfg.DB = r.database("DB_")
		cfg.DB.SSLMode = r.optional("DB_SSLMODE", "prefer")
		switch source {
		case SiteCSV:
			cfg.CSV.SitePath = r.required("SITE_PATH")
		case SitePostgres:
			cfg.SiteDB = r.database("SITE_DB_")
			cfg.SiteDB.SSLMode = r.required("SITE_DB_SSLMODE")
		}
	case TransportProduction:
		cfg.Server.Addr = "127.0.0.1:8080"
		if cfg.CRMSource != CRMBitrix24 {
			r.errs = append(r.errs, errors.New("DB_TRANSPORT=production-direct requires CRM_SOURCE=bitrix24"))
		}
		if source != SitePostgres {
			r.errs = append(r.errs, errors.New("DB_TRANSPORT=production-direct requires SITE_SOURCE=postgres"))
		}
		cfg.SiteDB = r.productionDatabase("SITE_")
		cfg.DB = r.productionDatabase("OD_")
	default:
		r.errs = append(r.errs, errors.New("DB_TRANSPORT must be direct or production-direct"))
	}
	cfg.Discovery = r.discovery(source)
	cfg.StrictProfile = r.strictProfile()
	if err := errors.Join(r.errs...); err != nil {
		return Config{}, err
	}

	return cfg, nil
}

func ValidateBitrix24WebhookURL(raw string) error {
	invalid := errors.New("WEBHOOK_URL must be a classic HTTPS webhook or an HTTP loopback IP URL with path /")
	u, err := url.Parse(raw)
	if err != nil || !validHost(u.Hostname()) || strings.HasSuffix(u.Host, ":") || (u.Port() != "" && !validPort(u.Port())) || u.User != nil ||
		strings.ContainsAny(raw, "%?#\\") {
		return invalid
	}
	if u.Scheme == "http" {
		ip, err := netip.ParseAddr(u.Hostname())
		if err == nil && ip.IsLoopback() && u.Path == "/" {
			return nil
		}
		return invalid
	}
	if u.Scheme != "https" {
		return invalid
	}
	parts := strings.Split(u.Path, "/")
	if len(parts) != 5 || parts[0] != "" || parts[1] != "rest" || parts[4] != "" {
		return invalid
	}
	id, err := strconv.ParseUint(parts[2], 10, 64)
	if err != nil || id == 0 || parts[3] == "" || parts[3] == "." || parts[3] == ".." || u.EscapedPath() != u.Path {
		return invalid
	}
	return nil
}

func (r *envReader) discovery(siteSource string) DiscoveryConfig {
	cfg := DiscoveryConfig{}
	if raw, present := os.LookupEnv("DISCOVERY_ENABLED"); present {
		switch raw {
		case "true":
			cfg.Enabled = true
		case "false":
		default:
			r.errs = append(r.errs, errors.New("DISCOVERY_ENABLED must be true or false"))
		}
	}
	if raw, present := os.LookupEnv("AUTO_LINK_ENABLED"); present {
		switch raw {
		case "true":
			cfg.AutoLinkEnabled = true
		case "false":
		default:
			r.errs = append(r.errs, errors.New("AUTO_LINK_ENABLED must be true or false"))
		}
	}
	cfg.Interval = r.positiveDuration("DISCOVERY_INTERVAL", "5m")
	cfg.BatchSize = r.boundedInt("DISCOVERY_BATCH_SIZE", 100, 1, 1000)
	cfg.MaxBaselineIDs = r.boundedInt("DISCOVERY_MAX_BASELINE_IDS", 500000, 1, 10000000)
	cfg.Overlap = r.positiveDuration("DISCOVERY_OVERLAP", "24h")
	cfg.ReconciliationInterval = r.positiveDuration("RECONCILIATION_INTERVAL", "24h")
	cfg.WorkerConcurrency = r.boundedInt("WORKER_CONCURRENCY", 1, 1, 8)
	cfg.MaxAttempts = r.boundedInt("MAX_ATTEMPTS", 3, 1, 10)
	cfg.BackoffBase = r.positiveDuration("DISCOVERY_BACKOFF_BASE", "5m")
	cfg.BackoffMax = r.positiveDuration("DISCOVERY_BACKOFF_MAX", "20m")
	if cfg.BackoffBase > 0 && cfg.BackoffMax > 0 && cfg.BackoffBase > cfg.BackoffMax {
		r.errs = append(r.errs, errors.New("DISCOVERY_BACKOFF_BASE must not exceed DISCOVERY_BACKOFF_MAX"))
	}
	cfg.VerificationMaxPages = r.boundedInt("VERIFICATION_MAX_PAGES", 20, 1, 100)
	cfg.VerificationTimeout = r.positiveDuration("VERIFICATION_TIMEOUT", "15s")
	cfg.VerificationMaxAge = r.positiveDuration("VERIFICATION_MAX_AGE", "60s")
	if cfg.VerificationMaxAge > 60*time.Second {
		r.errs = append(r.errs, errors.New("VERIFICATION_MAX_AGE must not exceed 60s"))
	}
	cfg.CaseProcessingTimeout = r.positiveDuration("CASE_PROCESSING_TIMEOUT", "60s")
	cfg.VerificationMaxHTTPAttempts = r.boundedInt("VERIFICATION_MAX_HTTP_ATTEMPTS", 24, 1, 1000)
	cfg.VerificationCooldownBase = r.positiveDuration("VERIFICATION_COOLDOWN_BASE", "60s")
	cfg.VerificationCooldownMax = r.positiveDuration("VERIFICATION_COOLDOWN_MAX", "5m")
	if cfg.VerificationCooldownBase > 0 && cfg.VerificationCooldownMax > 0 &&
		cfg.VerificationCooldownBase > cfg.VerificationCooldownMax {
		r.errs = append(r.errs, errors.New("VERIFICATION_COOLDOWN_BASE must not exceed VERIFICATION_COOLDOWN_MAX"))
	}
	cfg.VerificationPagePause = r.nonNegativeDuration("VERIFICATION_PAGE_PAUSE", "500ms")
	cfg.VerificationPredicateLimit = r.boundedInt("VERIFICATION_PREDICATE_LIMIT", 16, 1, 128)
	cfg.Lease = r.positiveDuration("DISCOVERY_LEASE", "2m")
	cfg.Timeout = r.positiveDuration("DISCOVERY_TIMEOUT", "30s")
	if cfg.Lease > 0 && cfg.Timeout > 0 && cfg.Lease <= cfg.Timeout {
		r.errs = append(r.errs, errors.New("DISCOVERY_LEASE must exceed DISCOVERY_TIMEOUT"))
	}
	if cfg.Lease > 0 && cfg.CaseProcessingTimeout > 0 && cfg.Lease <= cfg.CaseProcessingTimeout {
		r.errs = append(r.errs, errors.New("DISCOVERY_LEASE must exceed CASE_PROCESSING_TIMEOUT"))
	}
	if cfg.VerificationTimeout > 0 && cfg.CaseProcessingTimeout > 0 &&
		(cfg.CaseProcessingTimeout <= 30*time.Second ||
			cfg.VerificationTimeout > (cfg.CaseProcessingTimeout-30*time.Second)/2) {
		r.errs = append(r.errs, errors.New("CASE_PROCESSING_TIMEOUT must be at least 2x VERIFICATION_TIMEOUT + 30s"))
	}
	if cfg.Overlap > 0 && cfg.Interval > 0 && cfg.Overlap < cfg.Interval {
		r.errs = append(r.errs, errors.New("DISCOVERY_OVERLAP must be at least DISCOVERY_INTERVAL"))
	}
	if cfg.ReconciliationInterval > 0 && cfg.Interval > 0 && cfg.ReconciliationInterval < cfg.Interval {
		r.errs = append(r.errs, errors.New("RECONCILIATION_INTERVAL must be at least DISCOVERY_INTERVAL"))
	}
	if cfg.Enabled && siteSource != SitePostgres {
		r.errs = append(r.errs, errors.New("DISCOVERY_ENABLED=true requires SITE_SOURCE=postgres"))
	}
	if cfg.AutoLinkEnabled && !cfg.Enabled {
		r.errs = append(r.errs, errors.New("AUTO_LINK_ENABLED=true requires DISCOVERY_ENABLED=true"))
	}
	return cfg
}

func (r *envReader) positiveDuration(key, def string) time.Duration {
	v, err := time.ParseDuration(r.optional(key, def))
	if err != nil || v <= 0 {
		r.errs = append(r.errs, fmt.Errorf("%s must be a positive duration", key))
		return 0
	}
	return v
}

func (r *envReader) boundedInt(key string, def, min, max int) int {
	raw := r.optional(key, strconv.Itoa(def))
	v, err := strconv.Atoi(raw)
	if err != nil || v < min || v > max {
		r.errs = append(r.errs, fmt.Errorf("%s must be an integer from %d to %d", key, min, max))
		return 0
	}
	return v
}

func (r *envReader) nonNegativeDuration(key, def string) time.Duration {
	raw := r.optional(key, def)
	v, err := time.ParseDuration(raw)
	if err != nil || v < 0 {
		r.errs = append(r.errs, fmt.Errorf("%s must be a non-negative duration", key))
		return 0
	}
	return v
}

func strictProfileActive() bool {
	for _, key := range strictProfileEnvKeys {
		if os.Getenv(key) != "" {
			return true
		}
	}
	return false
}

// strictProfile собирает подтверждённый профиль только при активной группе
// VERIFICATION_PROFILE_*. Полностью пустая группа означает отсутствие профиля
// и безопасный ручной путь. Ошибки называют переменную и не выводят значения.
func (r *envReader) strictProfile() *ports.StrictVerificationProfile {
	if !strictProfileActive() {
		return nil
	}
	valid := true
	add := func(err error) {
		r.errs = append(r.errs, err)
		valid = false
	}
	required := func(key string) (string, bool) {
		raw := os.Getenv(key)
		if raw == "" {
			add(fmt.Errorf("%s is required", key))
			return "", false
		}
		return raw, true
	}
	requiredInt := func(key string) (int, bool) {
		raw, ok := required(key)
		if !ok {
			return 0, false
		}
		v, err := strconv.Atoi(raw)
		if err != nil {
			add(fmt.Errorf("%s must be an integer", key))
			return 0, false
		}
		return v, true
	}
	requiredBool := func(key string) (bool, bool) {
		raw, ok := required(key)
		if !ok {
			return false, false
		}
		switch raw {
		case "true":
			return true, true
		case "false":
			return false, true
		default:
			add(fmt.Errorf("%s must be true or false", key))
			return false, false
		}
	}

	ruleVersion, ok := requiredInt("VERIFICATION_PROFILE_RULE_VERSION")
	if ok && !matcher.StrictRuleVersionCompatible(ruleVersion) {
		add(errors.New("VERIFICATION_PROFILE_RULE_VERSION is not supported"))
	}
	predicateVersion, ok := requiredInt("VERIFICATION_PROFILE_PREDICATE_VERSION")
	if ok && predicateVersion != ports.StrictPredicateVersion {
		add(errors.New("VERIFICATION_PROFILE_PREDICATE_VERSION is not supported"))
	}

	var characterClasses []ports.StrictCharacterClass
	if raw, ok := required("VERIFICATION_PROFILE_CHARACTER_CLASSES"); ok {
		classes, err := parseStrictCharacterClasses(raw)
		if err != nil {
			add(errors.New("VERIFICATION_PROFILE_CHARACTER_CLASSES must list unique valid character classes"))
		} else {
			characterClasses = classes
		}
	}

	substring, ok := requiredBool("VERIFICATION_PROFILE_FILTER_SUBSTRING")
	if ok && !substring {
		add(errors.New("VERIFICATION_PROFILE_FILTER_SUBSTRING must be true"))
	}
	orLogic, ok := requiredBool("VERIFICATION_PROFILE_FILTER_OR_LOGIC")
	if ok && !orLogic {
		add(errors.New("VERIFICATION_PROFILE_FILTER_OR_LOGIC must be true"))
	}
	caseInsensitive, _ := requiredBool("VERIFICATION_PROFILE_FILTER_CASE_INSENSITIVE")
	unicodeNormalized, _ := requiredBool("VERIFICATION_PROFILE_FILTER_UNICODE_NORMALIZED")
	yoEquivalent, _ := requiredBool("VERIFICATION_PROFILE_FILTER_YO_EQUIVALENT")
	hyphenLiteral, _ := requiredBool("VERIFICATION_PROFILE_FILTER_HYPHEN_LITERAL")

	entityTypeID, ok := requiredInt("VERIFICATION_PROFILE_ENTITY_TYPE_ID")
	if ok && entityTypeID != strictEntityTypeID {
		add(errors.New("VERIFICATION_PROFILE_ENTITY_TYPE_ID is not supported"))
	}
	fieldID, ok := required("VERIFICATION_PROFILE_FIELD_ID")
	if ok && fieldID != strictFieldID {
		add(errors.New("VERIFICATION_PROFILE_FIELD_ID is not supported"))
	}
	fieldTitle, ok := required("VERIFICATION_PROFILE_FIELD_TITLE")
	if ok && fieldTitle != strictFieldTitle {
		add(errors.New("VERIFICATION_PROFILE_FIELD_TITLE is not supported"))
	}
	fieldBirthday, ok := required("VERIFICATION_PROFILE_FIELD_BIRTHDAY")
	if ok && fieldBirthday != strictFieldBirthday {
		add(errors.New("VERIFICATION_PROFILE_FIELD_BIRTHDAY is not supported"))
	}

	visibilityRaw, ok := required("VERIFICATION_PROFILE_VISIBILITY")
	visibility := ports.StrictVisibilityScope(visibilityRaw)
	if ok && !ports.StrictVisibilityScopeValid(visibility) {
		add(errors.New("VERIFICATION_PROFILE_VISIBILITY is not supported"))
	}

	verifiedRaw, verifiedOK := required("VERIFICATION_PROFILE_VERIFIED_AT")
	var verifiedAt time.Time
	if verifiedOK {
		parsed, err := time.Parse(time.RFC3339, verifiedRaw)
		if err != nil {
			add(errors.New("VERIFICATION_PROFILE_VERIFIED_AT must be RFC3339"))
			verifiedOK = false
		} else {
			verifiedAt = parsed
		}
	}
	validUntilRaw, validUntilOK := required("VERIFICATION_PROFILE_VALID_UNTIL")
	var validUntil time.Time
	if validUntilOK {
		parsed, err := time.Parse(time.RFC3339, validUntilRaw)
		if err != nil {
			add(errors.New("VERIFICATION_PROFILE_VALID_UNTIL must be RFC3339"))
			validUntilOK = false
		} else {
			validUntil = parsed
		}
	}
	if verifiedOK && validUntilOK && !validUntil.After(verifiedAt) {
		add(errors.New("VERIFICATION_PROFILE_VALID_UNTIL must be after VERIFICATION_PROFILE_VERIFIED_AT"))
	}

	reviewCondition, ok := required("VERIFICATION_PROFILE_REVIEW_CONDITION")
	if ok && (strings.TrimSpace(reviewCondition) == "" ||
		len(reviewCondition) > strictReviewConditionMaxBytes ||
		strings.ContainsFunc(reviewCondition, unicode.IsControl)) {
		add(errors.New("VERIFICATION_PROFILE_REVIEW_CONDITION must be a non-empty string up to 1024 bytes without control characters"))
	}

	if !valid {
		return nil
	}
	return &ports.StrictVerificationProfile{
		RuleVersion:      ruleVersion,
		PredicateVersion: predicateVersion,
		CharacterClasses: characterClasses,
		FilterSemantics: &ports.StrictTitleFilterSemantics{
			Substring:         substring,
			OrLogic:           orLogic,
			CaseInsensitive:   caseInsensitive,
			UnicodeNormalized: unicodeNormalized,
			YoEquivalent:      yoEquivalent,
			HyphenLiteral:     hyphenLiteral,
		},
		EntityTypeID: entityTypeID,
		Fields: ports.StrictVerificationFields{
			ID:       fieldID,
			Title:    fieldTitle,
			Birthday: fieldBirthday,
		},
		Visibility:      visibility,
		VerifiedAt:      verifiedAt,
		ValidUntil:      validUntil,
		ReviewCondition: reviewCondition,
	}
}

func parseStrictCharacterClasses(raw string) ([]ports.StrictCharacterClass, error) {
	parts := strings.Split(raw, ",")
	classes := make([]ports.StrictCharacterClass, 0, len(parts))
	seen := make(map[ports.StrictCharacterClass]bool, len(parts))
	for _, part := range parts {
		item := strings.TrimSpace(part)
		class := ports.StrictCharacterClass(item)
		if item == "" || !ports.StrictCharacterClassValid(class) || seen[class] {
			return nil, errors.New("invalid character classes")
		}
		seen[class] = true
		classes = append(classes, class)
	}
	return classes, nil
}

func (r *envReader) database(prefix string) DBConfig {
	cfg := DBConfig{
		Host: r.required(prefix + "HOST"), Name: r.required(prefix + "NAME"),
		User: r.required(prefix + "USER"), Password: r.required(prefix + "PASSWORD"),
	}
	cfg.Port = r.required(prefix + "PORT")
	return cfg
}

func (r *envReader) productionDatabase(prefix string) DBConfig {
	cfg := r.database(prefix)
	cfg.SSLMode = "disable"
	if cfg.Host != "" && !validHost(cfg.Host) {
		r.errs = append(r.errs, fmt.Errorf("%sHOST must be a DNS name or IP address", prefix))
	}
	if cfg.Port != "" && !validPort(cfg.Port) {
		r.errs = append(r.errs, fmt.Errorf("%sPORT must be a decimal port from 1 to 65535", prefix))
	}
	return cfg
}

func validHost(host string) bool {
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.Zone() == ""
	}
	host = strings.TrimSuffix(host, ".")
	if len(host) > 253 {
		return false
	}
	for label := range strings.SplitSeq(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, ch := range label {
			if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '-') {
				return false
			}
		}
	}
	return true
}

func validPort(raw string) bool {
	port, err := strconv.ParseUint(raw, 10, 16)
	return err == nil && port > 0
}
