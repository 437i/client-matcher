package matcher

import (
	"slices"
	"strings"

	"github.com/437i/client-matcher/backend/internal/domain/client"
)

const RuleVersion = 5

type Status string

const (
	StatusReady                Status = "ready"
	StatusRequiresConfirmation Status = "requires_confirmation"
	StatusBlocked              Status = "blocked"
)

type Field string

const (
	FieldFullName   Field = "full_name"
	FieldLastName   Field = "last_name"
	FieldFirstName  Field = "first_name"
	FieldPatronymic Field = "patronymic"
	FieldBirthday   Field = "birthday"
)

type Code string

const (
	CodeExact                   Code = "exact"
	CodeNormalizedMatch         Code = "normalized_match"
	CodeAliasMatch              Code = "alias_match"
	CodeProbableMatch           Code = "probable_match"
	CodeMismatch                Code = "mismatch"
	CodeMissing                 Code = "missing"
	CodeUnstructuredSiteName    Code = "unstructured_site_name"
	CodeCRMTitleUFConflict      Code = "crm_title_uf_conflict"
	CodeCRMTitleUFRoleUncertain Code = "crm_title_uf_role_uncertain"
)

type FieldCheck struct {
	Field               Field
	Code                Code
	CRMValue, SiteValue *string
}

type CRMNameConflict struct {
	Field Field
	Code  Code
}

type Assessment struct {
	Status               Status
	Checks               []FieldCheck
	ConfirmationRequired bool
	FullNameMismatch     *FullNameMismatch
	CRMNameConflicts     []CRMNameConflict
}

type FullNameMismatch struct {
	CRMValue, SiteValue string
}

func Assess(crm client.CRMClient, site client.SiteClient) Assessment {
	crmNameConflicts := assessTitleUF(crm)
	birthday := FieldCheck{FieldBirthday, compareBirthday(crm.Birthday, site.Birthday), dateValue(crm.Birthday), dateValue(site.Birthday)}
	if site.UnstructuredName != "" {
		return Assessment{
			Status: StatusRequiresConfirmation,
			Checks: []FieldCheck{
				{Field: FieldFullName, Code: CodeUnstructuredSiteName, SiteValue: value(site.UnstructuredName)},
				birthday,
			},
			ConfirmationRequired: true,
			CRMNameConflicts:     crmNameConflicts,
		}
	}
	if crm.UnstructuredName != "" {
		crm.LastName, crm.FirstName = "", ""
	}
	checks := []FieldCheck{
		{FieldLastName, compareName(crm.LastName, site.LastName, false), value(crm.LastName), value(site.LastName)},
		{FieldFirstName, compareName(crm.FirstName, site.ShortName, true), value(crm.FirstName), value(site.ShortName)},
		birthday,
	}
	var fullNameMismatch *FullNameMismatch
	if strings.TrimSpace(crm.SourceFullName) != "" {
		checks[0], checks[1], fullNameMismatch = assessTitle(crm, site, crmNameConflicts)
	}
	if swapped, remainder := swappedSiteRoles(crm, site, crmNameConflicts); swapped {
		checks = []FieldCheck{{Field: FieldFullName, Code: CodeProbableMatch}, checks[2]}
		fullNameMismatch = remainder
	}
	if fullNameMismatch != nil {
		checks = append(checks[:len(checks)-1], FieldCheck{Field: FieldFullName, Code: CodeMismatch}, birthday)
	}
	status := StatusReady
	if fullNameMismatch != nil || len(crmNameConflicts) > 0 {
		status = StatusRequiresConfirmation
	}
	for _, check := range checks {
		if check.Code != CodeExact && check.Code != CodeNormalizedMatch {
			status = StatusRequiresConfirmation
			break
		}
	}
	return Assessment{
		Status: status, Checks: checks, ConfirmationRequired: status == StatusRequiresConfirmation,
		FullNameMismatch: fullNameMismatch, CRMNameConflicts: crmNameConflicts,
	}
}

func compareName(a, b string, given bool) Code {
	rawA, rawB := a, b
	a, b = client.NormalizeName(a), client.NormalizeName(b)
	switch {
	case a == "" || b == "":
		return CodeMissing
	case rawA == rawB:
		return CodeExact
	case a == b:
		return CodeNormalizedMatch
	case given && client.GivenNameAliases(a, b):
		return CodeAliasMatch
	case client.ProbableNameMatch(a, b):
		return CodeProbableMatch
	default:
		return CodeMismatch
	}
}

func value(s string) *string {
	if client.NormalizeName(s) == "" {
		return nil
	}
	return &s
}

func dateValue(d *client.Date) *string {
	if d == nil {
		return nil
	}
	s := d.String()
	return &s
}

func compareBirthday(a, b *client.Date) Code {
	if a == nil || b == nil {
		return CodeMissing
	}
	if !a.IsValid() || !b.IsValid() {
		return CodeMismatch
	}
	if *a == *b {
		return CodeExact
	}
	return CodeMismatch
}

func (a Assessment) ConfirmationCodes() []string {
	codes := []string{}
	if a.FullNameMismatch != nil {
		codes = append(codes, "name:mismatch")
	}
	for _, conflict := range a.CRMNameConflicts {
		codes = append(codes, "name:"+string(conflict.Code))
	}
	for _, check := range a.Checks {
		if check.Code == CodeExact || check.Code == CodeNormalizedMatch {
			continue
		}
		field := "name"
		if check.Field == FieldBirthday {
			field = "birthday"
		}
		codes = append(codes, field+":"+string(check.Code))
	}
	slices.Sort(codes)
	return slices.Compact(codes)
}
