package matcher

import (
	"slices"
	"testing"

	"github.com/437i/client-matcher/backend/internal/domain/client"
)

func TestAssess(t *testing.T) {
	d := &client.Date{Year: 2000, Month: 1, Day: 1}
	crm := client.CRMClient{LastName: "Семёнов", FirstName: "Александр", Patronymic: "Иванович", Birthday: d}
	for _, tt := range []struct {
		name, last, first, unstructured string
		birthday                        *client.Date
		codes                           [3]Code
		status                          Status
	}{
		{"exact", "Семёнов", "Александр", "", d, [3]Code{CodeExact, CodeExact, CodeExact}, StatusReady},
		{"normalized", " СЕМЕНОВ ", "александр", "", d, [3]Code{CodeNormalizedMatch, CodeNormalizedMatch, CodeExact}, StatusReady},
		{"alias", "Семёнов", "Саша", "", d, [3]Code{CodeExact, CodeAliasMatch, CodeExact}, StatusRequiresConfirmation},
		{"mixed script", "Cемёнов", "Александр", "", d, [3]Code{CodeProbableMatch, CodeExact, CodeExact}, StatusRequiresConfirmation},
		{"transpose", "Смеёнов", "Александр", "", d, [3]Code{CodeProbableMatch, CodeExact, CodeExact}, StatusRequiresConfirmation},
		{"prefix", "Семёнов", "Алексан", "", d, [3]Code{CodeExact, CodeMismatch, CodeExact}, StatusRequiresConfirmation},
		{"substring", "Семёнов", "лександр", "", d, [3]Code{CodeExact, CodeMismatch, CodeExact}, StatusRequiresConfirmation},
		{"unknown roles", "", "", "Саша", nil, [3]Code{CodeMissing, CodeMissing, CodeMissing}, StatusRequiresConfirmation},
		{"different date", "Семёнов", "Александр", "", &client.Date{Year: 2000, Month: 1, Day: 2}, [3]Code{CodeExact, CodeExact, CodeMismatch}, StatusRequiresConfirmation},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := Assess(crm, client.SiteClient{LastName: tt.last, ShortName: tt.first, UnstructuredName: tt.unstructured, Birthday: tt.birthday})
			if got.Status != tt.status || got.ConfirmationRequired != (tt.status == StatusRequiresConfirmation) || len(got.Checks) != 3 {
				t.Fatalf("assessment: %+v", got)
			}
			for i, f := range []Field{FieldLastName, FieldFirstName, FieldBirthday} {
				if got.Checks[i].Field != f || got.Checks[i].Code != tt.codes[i] {
					t.Fatalf("check %d: %+v", i, got.Checks[i])
				}
			}
		})
	}
}

func TestConfirmationCodes(t *testing.T) {
	a := Assess(client.CRMClient{}, client.SiteClient{})
	if got := a.ConfirmationCodes(); !slices.Equal(got, []string{"birthday:missing", "name:missing"}) {
		t.Fatalf("audit codes: %v", got)
	}
	a.CRMNameConflicts = []CRMNameConflict{
		{Field: FieldPatronymic, Code: CodeCRMTitleUFRoleUncertain},
		{Field: FieldFirstName, Code: CodeCRMTitleUFConflict},
		{Field: FieldLastName, Code: CodeCRMTitleUFConflict},
	}
	if got := a.ConfirmationCodes(); !slices.Equal(got, []string{
		"birthday:missing", "name:crm_title_uf_conflict", "name:crm_title_uf_role_uncertain", "name:missing",
	}) {
		t.Fatalf("sorted audit codes: %v", got)
	}
}

func TestAssessTitleUFConfirmation(t *testing.T) {
	date := &client.Date{Year: 2000, Month: 1, Day: 1}
	site := client.SiteClient{LastName: "Иванов", ShortName: "Иван", Birthday: date}
	for _, tc := range []struct {
		name, last, code string
	}{
		{"confirmed surname", "Иванов", "name:crm_title_uf_conflict"},
		{"no confirmed role", "", "name:crm_title_uf_role_uncertain"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			crm := client.CRMClient{SourceFullName: "Иванов Иван", LastName: tc.last, FirstName: "Пётр", Birthday: date}
			got := Assess(crm, site)
			if codes := got.ConfirmationCodes(); got.Status != StatusRequiresConfirmation || !got.ConfirmationRequired || !slices.Equal(codes, []string{tc.code}) {
				t.Fatalf("status %s, confirmation %v, codes %v, want requires_confirmation and [%s]", got.Status, got.ConfirmationRequired, codes, tc.code)
			}
		})
	}

	t.Run("strict equivalence", func(t *testing.T) {
		for _, tc := range []struct{ title, uf string }{
			{"Иванов Иван", "Иванов"},
			{"Иванов Иван", "иванов"},
			{"Семёнов Семён", "Семенов"},
			{"Иванов Анна Мария", "Иванов"},
			{"Иванов-Сидоров Иван", "Иванов Сидоров"},
		} {
			conflicts := assessTitleUF(client.CRMClient{SourceFullName: tc.title, LastName: tc.uf})
			if len(conflicts) != 0 {
				t.Errorf("title %q, UF %q, conflicts %v", tc.title, tc.uf, conflicts)
			}
		}
	})

	t.Run("strict punctuation", func(t *testing.T) {
		for _, tc := range []struct{ title, uf string }{
			{"Иванов Анна Мария Петрович", "Анна.Мария"},
			{"Иванов Анна Мария Петрович", "Анна_Мария"},
			{"Иванов Анна Мария Петрович", "Анна/Мария"},
			{"Иванов Анна Мария Петрович", "Анна’Мария"},
		} {
			got := assessTitleUF(client.CRMClient{SourceFullName: tc.title, LastName: "Иванов", FirstName: tc.uf, Patronymic: "Петрович"})
			if !slices.Contains(got, CRMNameConflict{Field: FieldFirstName, Code: CodeCRMTitleUFConflict}) {
				t.Errorf("UF %q conflicts: %v", tc.uf, got)
			}
		}
	})

	t.Run("unstructured CRM retains the source UF", func(t *testing.T) {
		crm := client.CRMClient{SourceFullName: "Иванов Иван", UnstructuredName: "Иванов Иван", LastName: "Иванов", FirstName: "Пётр"}
		got := Assess(crm, site)
		if !slices.Contains(got.CRMNameConflicts, CRMNameConflict{Field: FieldFirstName, Code: CodeCRMTitleUFConflict}) || got.Status != StatusRequiresConfirmation {
			t.Fatalf("assessment: %+v", got)
		}
	})

	t.Run("extra title word does not create a UF conflict", func(t *testing.T) {
		got := assessTitleUF(client.CRMClient{SourceFullName: "Иванов Иван Петрович Лишнее", LastName: "Иванов", FirstName: "Иван", Patronymic: "Петрович"})
		if len(got) != 0 {
			t.Fatalf("conflicts: %v", got)
		}
	})

	t.Run("alias and homoglyph do not prove UF equivalence", func(t *testing.T) {
		for _, tc := range []struct{ title, uf string }{
			{"Иванов Иван", "Ваня"},
			{"Иванов Иван", "Iван"},
		} {
			got := assessTitleUF(client.CRMClient{SourceFullName: tc.title, LastName: "Иванов", FirstName: tc.uf})
			if !slices.Contains(got, CRMNameConflict{Field: FieldFirstName, Code: CodeCRMTitleUFConflict}) {
				t.Errorf("UF %q conflicts: %v", tc.uf, got)
			}
		}
	})

	t.Run("patronymic suffix does not cancel a UF conflict", func(t *testing.T) {
		crm := client.CRMClient{SourceFullName: "Иванов Иван Петрович", LastName: "Иванов", FirstName: "Иван", Patronymic: "Иванович"}
		got := Assess(crm, site)
		if !slices.Contains(got.CRMNameConflicts, CRMNameConflict{Field: FieldPatronymic, Code: CodeCRMTitleUFConflict}) || got.Status != StatusRequiresConfirmation {
			t.Fatalf("assessment: %+v", got)
		}
	})

	t.Run("title matching SITE does not suppress conflict", func(t *testing.T) {
		crm := client.CRMClient{SourceFullName: "Иванов Иван", LastName: "Иванов", FirstName: "Пётр"}
		got := Assess(crm, site)
		if !slices.Contains(got.CRMNameConflicts, CRMNameConflict{Field: FieldFirstName, Code: CodeCRMTitleUFConflict}) || got.Status != StatusRequiresConfirmation {
			t.Fatalf("assessment: %+v", got)
		}
	})
}

func TestAssessTitleUFRoleOrder(t *testing.T) {
	date := &client.Date{Year: 2000, Month: 1, Day: 1}
	for _, tc := range []struct {
		name, title, last, first, siteFirst string
		codes                               []string
	}{
		{"A swapped UF roles", "Иванов Иван", "Иван", "Иванов", "Иван", []string{"name:crm_title_uf_role_uncertain"}},
		{"B surname in first name position", "Иванов Иван", "Иван", "", "Иван", []string{"name:crm_title_uf_role_uncertain"}},
		{"C first name in surname position", "Иванов Иван", "", "Иванов", "Иван", []string{"name:crm_title_uf_role_uncertain"}},
		{"D SITE alias cannot suppress UF uncertainty", "Иванов Александр", "", "Пётр", "Саша", []string{"name:alias_match", "name:crm_title_uf_role_uncertain"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			crm := client.CRMClient{SourceFullName: tc.title, LastName: tc.last, FirstName: tc.first, Birthday: date}
			site := client.SiteClient{LastName: "Иванов", ShortName: tc.siteFirst, Birthday: date}
			got := Assess(crm, site)
			if got.Status != StatusRequiresConfirmation || !got.ConfirmationRequired || !slices.Equal(got.ConfirmationCodes(), tc.codes) {
				t.Fatalf("assessment: %+v, codes %v; want requires_confirmation and %v", got, got.ConfirmationCodes(), tc.codes)
			}
		})
	}
}

func TestAssessAuthoritativeTitle(t *testing.T) {
	date, err := client.ParseDate("2006-04-16")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		title, last, first, patronymic, siteLast, siteFirst string
		lastCode, firstCode                                 Code
		status                                              Status
		mismatch                                            bool
	}{
		{"Иванов Иван", "", "Пётр", "", "Иванов", "Иван", CodeExact, CodeExact, StatusRequiresConfirmation, false},
		{"Петров Иван", "Иванов", "", "", "Иванов", "Иван", CodeMissing, CodeExact, StatusRequiresConfirmation, false},
		{"Иванов Иван Петрович", "", "", "", "Иванов", "Иван", CodeExact, CodeExact, StatusReady, false},
		{"Иванов Иван Петрович", "", "", "Петрович", "Иванов", "Иван", CodeExact, CodeExact, StatusReady, false},
		{"Иванов Иван Петрович", "", "", "Иванович", "Иванов", "Иван", CodeExact, CodeExact, StatusRequiresConfirmation, false},
		{"Иванов Иван Петров", "", "", "Иванович", "Иванов", "Иван", CodeExact, CodeExact, StatusRequiresConfirmation, true},
		{"Иванов Иван", "", "", "Петрович", "Иванов", "Иван", CodeExact, CodeExact, StatusRequiresConfirmation, false},
		{"Иванов Иван", "Петров", "Пётр", "Иванович", "Иванов", "Иван", CodeExact, CodeExact, StatusRequiresConfirmation, false},
		{"  ", "Иванов", "", "", "Иванов", "Иван", CodeExact, CodeMissing, StatusRequiresConfirmation, false},
		{"Иванов Александр Петрович", "", "", "", "Иванов", "Саша", CodeExact, CodeAliasMatch, StatusRequiresConfirmation, false},
		{"Иванов Александр Петров", "", "Александр", "", "Иванов", "Саша", CodeExact, CodeAliasMatch, StatusRequiresConfirmation, true},
		{"Сидоров Иван Петрович", "Сидоров", "", "Петрович", "Иванов", "Иван", CodeMismatch, CodeExact, StatusRequiresConfirmation, false},
		{"Иванов Иван Петрович Лишнее", "", "", "", "Иванов", "Иван", CodeExact, CodeExact, StatusRequiresConfirmation, true},
		{"Иванов Иван Ильич", "", "", "", "Иванов", "Иван", CodeExact, CodeExact, StatusRequiresConfirmation, true},
		{"Иванов Иван Ильич", "", "", "ильич", "Иванов", "Иван", CodeExact, CodeExact, StatusReady, false},
		{"Иванов Иван-Петрович", "", "", "", "Иванов", "Иван", CodeExact, CodeExact, StatusRequiresConfirmation, true},
		{"Иванов Иван Иван", "", "", "", "Иванов", "Иван", CodeExact, CodeMissing, StatusRequiresConfirmation, false},
		{"Иванов", "", "Иванов", "", "Иванов", "Иван", CodeExact, CodeMissing, StatusRequiresConfirmation, false},
		{"Иванов", "", "", "", "Иванов", "Иванов", CodeMissing, CodeMissing, StatusRequiresConfirmation, false},
		{"Иванов Иван", "", "", "", "", "", CodeMissing, CodeMissing, StatusRequiresConfirmation, false},
		{"Петрович Иван Иванов-Сидоров", "", "", "", "Иванов Сидоров", "Иван", CodeNormalizedMatch, CodeExact, StatusReady, false},
		{"Иванов Ивани", "", "Ивани", "", "Иванов", "Иваны", CodeExact, CodeProbableMatch, StatusRequiresConfirmation, false},
	} {
		t.Run(tc.title+"/"+tc.last+"/"+tc.first+"/"+tc.patronymic+"/"+tc.siteFirst, func(t *testing.T) {
			crm := client.CRMClient{SourceFullName: tc.title, LastName: tc.last, FirstName: tc.first, Patronymic: tc.patronymic, Birthday: &date}
			site := client.SiteClient{LastName: tc.siteLast, ShortName: tc.siteFirst, Birthday: &date}
			if tc.siteFirst == "" {
				site.UnstructuredName = "Иванов Иван"
			}
			got := Assess(crm, site)
			if got.Status != tc.status || got.Checks[0].Code != tc.lastCode || got.Checks[1].Code != tc.firstCode || got.ConfirmationRequired != (tc.status == StatusRequiresConfirmation) || (got.FullNameMismatch != nil) != tc.mismatch {
				t.Fatalf("assessment = %+v; want %s, %s, %s, full mismatch %v", got, tc.status, tc.lastCode, tc.firstCode, tc.mismatch)
			}
		})
	}
}
