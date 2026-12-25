package http_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/437i/client-matcher/backend/internal/adapters/inbound/http/handlers"
	"github.com/437i/client-matcher/backend/openapi"
)

// strictVerificationHTTPForbiddenFields — внутренние поля строгой проверки,
// которые не должны попадать в публичный HTTP-контракт.
func strictVerificationHTTPForbiddenFields() []string {
	return []string{
		"title_superset_proven",
		"TitleSupersetProven",
		"title_predicates",
		"title_plan",
		"strict_profile",
		"predicate_version",
		"filter_semantics",
		"character_classes",
		"surname",
		"verification_mode",
		"verification_stage",
	}
}

func TestStrictVerificationHTTPContractExcludesInternalFields(t *testing.T) {
	jsonSpec := string(openapi.JSON)
	yamlSpec := string(openapi.YAML)
	for _, forbidden := range strictVerificationHTTPForbiddenFields() {
		if strings.Contains(jsonSpec, forbidden) {
			t.Errorf("openapi JSON contains forbidden field %q", forbidden)
		}
		if strings.Contains(yamlSpec, forbidden) {
			t.Errorf("openapi YAML contains forbidden field %q", forbidden)
		}
	}

	caseType := reflect.TypeOf(handlers.CaseResponse{})
	for _, field := range reflect.VisibleFields(caseType) {
		tag := field.Tag.Get("json")
		name := strings.Split(tag, ",")[0]
		if name == "" {
			name = field.Name
		}
		for _, forbidden := range strictVerificationHTTPForbiddenFields() {
			if strings.EqualFold(name, forbidden) || strings.EqualFold(field.Name, forbidden) {
				t.Errorf("handlers.CaseResponse exposes forbidden JSON field %q (Go %s)", name, field.Name)
			}
		}
	}

	// Новых полей в CaseResponse не добавлено: контракт списка дел не меняется.
	want := []string{
		"site_id", "state", "reason_code", "manual_only", "search_status",
		"search_completed_at", "candidate_count", "attempt_count", "retry_at",
		"discovered_at", "source_created_at", "first_opened_at", "updated_at",
		"revision", "linked_link_id", "linked_crm_id", "allowed_actions",
	}
	got := caseResponseJSONFieldNames(t, caseType)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("handlers.CaseResponse JSON fields = %v, want %v", got, want)
	}
}

func caseResponseJSONFieldNames(t *testing.T, typ reflect.Type) []string {
	t.Helper()
	names := make([]string, 0, typ.NumField())
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		if field.Anonymous {
			names = append(names, caseResponseJSONFieldNames(t, field.Type)...)
			continue
		}
		tag := field.Tag.Get("json")
		if tag == "" || tag == "-" {
			names = append(names, field.Name)
			continue
		}
		names = append(names, strings.Split(tag, ",")[0])
	}
	return names
}
