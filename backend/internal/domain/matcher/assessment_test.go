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
		name, last, first string
		birthday          *client.Date
		codes             [3]Code
		status            Status
	}{
		{"exact", "Семёнов", "Александр", d, [3]Code{CodeExact, CodeExact, CodeExact}, StatusReady},
		{"normalized", " СЕМЕНОВ ", "александр", d, [3]Code{CodeNormalizedMatch, CodeNormalizedMatch, CodeExact}, StatusReady},
		{"alias", "Семёнов", "Саша", d, [3]Code{CodeExact, CodeAliasMatch, CodeExact}, StatusRequiresConfirmation},
		{"mixed script", "Cемёнов", "Александр", d, [3]Code{CodeProbableMatch, CodeExact, CodeExact}, StatusRequiresConfirmation},
		{"transpose", "Смеёнов", "Александр", d, [3]Code{CodeProbableMatch, CodeExact, CodeExact}, StatusRequiresConfirmation},
		{"prefix", "Семёнов", "Алексан", d, [3]Code{CodeExact, CodeMismatch, CodeExact}, StatusRequiresConfirmation},
		{"substring", "Семёнов", "лександр", d, [3]Code{CodeExact, CodeMismatch, CodeExact}, StatusRequiresConfirmation},
		{"absent name", "", "", nil, [3]Code{CodeMissing, CodeMissing, CodeMissing}, StatusRequiresConfirmation},
		{"different date", "Семёнов", "Александр", &client.Date{Year: 2000, Month: 1, Day: 2}, [3]Code{CodeExact, CodeExact, CodeMismatch}, StatusRequiresConfirmation},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := Assess(crm, client.SiteClient{LastName: tt.last, ShortName: tt.first, Birthday: tt.birthday})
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
			got := Assess(crm, site)
			if got.Status != tc.status || got.Checks[0].Code != tc.lastCode || got.Checks[1].Code != tc.firstCode || got.ConfirmationRequired != (tc.status == StatusRequiresConfirmation) || (got.FullNameMismatch != nil) != tc.mismatch {
				t.Fatalf("assessment = %+v; want %s, %s, %s, full mismatch %v", got, tc.status, tc.lastCode, tc.firstCode, tc.mismatch)
			}
		})
	}
}

func TestAssessSwappedSiteRoles(t *testing.T) {
	date := &client.Date{Year: 2000, Month: 1, Day: 1}
	for _, tc := range []struct {
		title, last, first, siteLast, siteFirst string
		mismatch                                bool
	}{
		{"Егорова Дарья", "Егорова", "Дарья", "Дарья", "Егорова", false},
		{"Роман Лев", "Роман", "Лев", "Лев", "Роман", false},
		{"Егорова Дарья", "Егорова", "Дарья", "Даша", "Егорова", false},
		{"Егорова Дарья Лишнее", "Егорова", "Дарья", "Дарья", "Егорова", true},
	} {
		t.Run(tc.title+tc.siteLast, func(t *testing.T) {
			got := Assess(client.CRMClient{SourceFullName: tc.title, LastName: tc.last, FirstName: tc.first, Birthday: date}, client.SiteClient{LastName: tc.siteLast, ShortName: tc.siteFirst, Birthday: date})
			want := []string{"name:probable_match"}
			if tc.mismatch {
				want = []string{"name:mismatch", "name:probable_match"}
			}
			if got.Status != StatusRequiresConfirmation || got.Checks[0].Field != Field("full_name") || got.Checks[0].Code != CodeProbableMatch || !slices.Equal(got.ConfirmationCodes(), want) {
				t.Fatalf("assessment %+v, codes %v", got, got.ConfirmationCodes())
			}
			if got.Checks[len(got.Checks)-1].Field != FieldBirthday || len(got.Checks) != 2+btoi(tc.mismatch) {
				t.Fatalf("checks: %+v", got.Checks)
			}
		})
	}
}

func TestAssessFullNameRemainderPreservesNameChecks(t *testing.T) {
	date := &client.Date{Year: 2000, Month: 1, Day: 1}
	got := Assess(
		client.CRMClient{SourceFullName: "Иванов Иван Лишнее", Birthday: date},
		client.SiteClient{LastName: "Иванов", ShortName: "Иван", Birthday: date},
	)
	wantFields := []Field{FieldLastName, FieldFirstName, FieldFullName, FieldBirthday}
	if got.Status != StatusRequiresConfirmation || len(got.Checks) != len(wantFields) || !slices.Equal(got.ConfirmationCodes(), []string{"name:mismatch"}) {
		t.Fatalf("assessment = %+v, codes = %v", got, got.ConfirmationCodes())
	}
	for i, field := range wantFields {
		if got.Checks[i].Field != field {
			t.Fatalf("check %d = %+v, want field %s", i, got.Checks[i], field)
		}
	}
	if got.Checks[0].Code != CodeExact || got.Checks[1].Code != CodeExact || got.Checks[2].Code != CodeMismatch {
		t.Fatalf("checks = %+v", got.Checks)
	}
}

func TestAssessPreferUFAndBoundaries(t *testing.T) {
	date := &client.Date{Year: 2000, Month: 1, Day: 1}
	nextDate := &client.Date{Year: 2000, Month: 1, Day: 2}
	for _, tc := range []struct {
		name       string
		crm        client.CRMClient
		site       client.SiteClient
		status     Status
		fields     []Field
		codes      []Code
		conflicts  []CRMNameConflict
		auditCodes []string
	}{
		{
			name:   "SITE surname matching CRM given name does not steal UF role",
			crm:    client.CRMClient{SourceFullName: "Егорова Дарья", LastName: "Егорова", FirstName: "Дарья", Birthday: date},
			site:   client.SiteClient{ShortName: "Мария", LastName: "Дарья", Birthday: date},
			status: StatusRequiresConfirmation,
			fields: []Field{FieldLastName, FieldFirstName, FieldBirthday},
			codes:  []Code{CodeMismatch, CodeMismatch, CodeExact},
		},
		{
			name:   "one confirmed role does not report a full name swap",
			crm:    client.CRMClient{SourceFullName: "Егорова Дарья", LastName: "Егорова", Birthday: date},
			site:   client.SiteClient{ShortName: "Егорова", LastName: "Дарья", Birthday: date},
			status: StatusRequiresConfirmation,
			fields: []Field{FieldLastName, FieldFirstName, FieldBirthday},
			codes:  []Code{CodeMissing, CodeExact, CodeExact},
		},
		{
			name:   "swapped title words without UF retain direct first behavior",
			crm:    client.CRMClient{SourceFullName: "Егорова Дарья", Birthday: date},
			site:   client.SiteClient{ShortName: "Егорова", LastName: "Дарья", Birthday: date},
			status: StatusReady,
			fields: []Field{FieldLastName, FieldFirstName, FieldBirthday},
			codes:  []Code{CodeExact, CodeExact, CodeExact},
		},
		{
			name:   "conflicting swapped UF retains direct first behavior",
			crm:    client.CRMClient{SourceFullName: "Иванов Иван", LastName: "Иван", FirstName: "Иванов", Birthday: date},
			site:   client.SiteClient{ShortName: "Иван", LastName: "Иванов", Birthday: date},
			status: StatusRequiresConfirmation,
			fields: []Field{FieldLastName, FieldFirstName, FieldBirthday},
			codes:  []Code{CodeExact, CodeExact, CodeExact},
			conflicts: []CRMNameConflict{
				{Field: FieldLastName, Code: CodeCRMTitleUFRoleUncertain},
				{Field: FieldFirstName, Code: CodeCRMTitleUFRoleUncertain},
			},
			auditCodes: []string{"name:crm_title_uf_role_uncertain"},
		},
		{
			name:       "swapped roles preserve birthday mismatch",
			crm:        client.CRMClient{SourceFullName: "Егорова Дарья", LastName: "Егорова", FirstName: "Дарья", Birthday: date},
			site:       client.SiteClient{ShortName: "Егорова", LastName: "Дарья", Birthday: nextDate},
			status:     StatusRequiresConfirmation,
			fields:     []Field{FieldFullName, FieldBirthday},
			codes:      []Code{CodeProbableMatch, CodeMismatch},
			auditCodes: []string{"birthday:mismatch", "name:probable_match"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := Assess(tc.crm, tc.site)
			if got.Status != tc.status || got.ConfirmationRequired != (tc.status == StatusRequiresConfirmation) {
				t.Fatalf("status=%s confirmation=%t, want %s", got.Status, got.ConfirmationRequired, tc.status)
			}
			if len(got.Checks) != len(tc.fields) || len(got.Checks) != len(tc.codes) {
				t.Fatalf("checks=%+v, want fields=%v codes=%v", got.Checks, tc.fields, tc.codes)
			}
			for i, check := range got.Checks {
				if check.Field != tc.fields[i] || check.Code != tc.codes[i] {
					t.Errorf("check %d=%+v, want field=%s code=%s", i, check, tc.fields[i], tc.codes[i])
				}
			}
			if !slices.Equal(got.CRMNameConflicts, tc.conflicts) {
				t.Errorf("CRM name conflicts=%v, want %v", got.CRMNameConflicts, tc.conflicts)
			}
			if tc.auditCodes != nil && !slices.Equal(got.ConfirmationCodes(), tc.auditCodes) {
				t.Errorf("confirmation codes=%v, want %v", got.ConfirmationCodes(), tc.auditCodes)
			}
		})
	}
}

func btoi(v bool) int {
	if v {
		return 1
	}
	return 0
}

func TestAssessUnstructuredSiteName(t *testing.T) {
	date := &client.Date{Year: 2000, Month: 1, Day: 1}
	const nameCode Code = "unstructured_site_name"
	crm := client.CRMClient{
		SourceFullName: "Иванов Иван Петрович", LastName: "Иванов", FirstName: "Иван",
		Patronymic: "Петрович", Birthday: date,
	}
	for _, tc := range []struct {
		name, title  string
		birthday     *client.Date
		birthdayCode Code
	}{
		{"three words", "Иван Петрович Иванов", date, CodeExact},
		{"one word", "Иван", date, CodeExact},
		{"missing date", "Иван Петрович Иванов", nil, CodeMissing},
		{"different date", "Иван Петрович Иванов", &client.Date{Year: 2000, Month: 1, Day: 2}, CodeMismatch},
	} {
		t.Run(tc.name, func(t *testing.T) {
			card := crm
			if tc.name == "one word" {
				card = client.CRMClient{SourceFullName: "Иван", UnstructuredName: "Иван", Birthday: date}
			}
			got := Assess(card, client.SiteClient{FullName: tc.title, UnstructuredName: tc.title, Birthday: tc.birthday})
			if got.Status != StatusRequiresConfirmation || !got.ConfirmationRequired || got.FullNameMismatch != nil || len(got.CRMNameConflicts) != 0 ||
				len(got.Checks) != 2 || got.Checks[0].Field != FieldFullName || got.Checks[0].Code != nameCode ||
				got.Checks[1].Field != FieldBirthday || got.Checks[1].Code != tc.birthdayCode {
				t.Fatalf("assessment = %+v", got)
			}
			wantCodes := []string{"name:unstructured_site_name"}
			if tc.birthdayCode != CodeExact {
				wantCodes = append([]string{"birthday:" + string(tc.birthdayCode)}, wantCodes...)
			}
			if codes := got.ConfirmationCodes(); !slices.Equal(codes, wantCodes) {
				t.Fatalf("audit codes = %v, want %v", codes, wantCodes)
			}
		})
	}

	t.Run("CRM conflict before clearing roles", func(t *testing.T) {
		crm.UnstructuredName = crm.SourceFullName
		crm.FirstName = "Пётр"
		got := Assess(crm, client.SiteClient{UnstructuredName: "Иван Петрович Иванов", Birthday: date})
		want := CRMNameConflict{Field: FieldFirstName, Code: CodeCRMTitleUFConflict}
		if !slices.Equal(got.CRMNameConflicts, []CRMNameConflict{want}) || got.Status != StatusRequiresConfirmation ||
			len(got.Checks) != 2 || got.Checks[0].Code != nameCode || got.Checks[1].Code != CodeExact {
			t.Fatalf("assessment = %+v, want conflict %+v", got, want)
		}
	})
}
