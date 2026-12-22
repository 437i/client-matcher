package matcher

import (
	"slices"
	"testing"

	"github.com/437i/client-matcher/backend/internal/domain/client"
)

func TestAssessIgnoresCRMUF(t *testing.T) {
	date := &client.Date{Year: 2000, Month: 1, Day: 1}
	crm := client.CRMClient{SourceFullName: "Иванов Иван", LastName: "Петров", FirstName: "Пётр", Patronymic: "Петрович", Birthday: date}
	site := client.SiteClient{LastName: "Иванов", ShortName: "Иван", Birthday: date}
	got := Assess(crm, site)
	if got.Status != StatusReady || len(got.CRMNameConflicts) != 0 || len(got.ConfirmationCodes()) != 0 {
		t.Fatalf("assessment: %+v", got)
	}
}

func TestAssess(t *testing.T) {
	d := &client.Date{Year: 2000, Month: 1, Day: 1}
	crm := client.CRMClient{SourceFullName: "Семёнов Александр Иванович", Birthday: d}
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
		{"Иванов Иван", "", "Пётр", "", "Иванов", "Иван", CodeExact, CodeExact, StatusReady, false},
		{"Петров Иван", "Иванов", "", "", "Иванов", "Иван", CodeMismatch, CodeExact, StatusRequiresConfirmation, false},
		{"Иванов Иван Петрович", "", "", "", "Иванов", "Иван", CodeExact, CodeExact, StatusReady, false},
		{"Иванов Иван Петрович", "", "", "Петрович", "Иванов", "Иван", CodeExact, CodeExact, StatusReady, false},
		{"Иванов Иван Петрович", "", "", "Иванович", "Иванов", "Иван", CodeExact, CodeExact, StatusReady, false},
		{"Иванов Иван Петров", "", "", "Иванович", "Иванов", "Иван", CodeExact, CodeExact, StatusRequiresConfirmation, true},
		{"Иванов Иван", "", "", "Петрович", "Иванов", "Иван", CodeExact, CodeExact, StatusReady, false},
		{"Иванов Иван", "Петров", "Пётр", "Иванович", "Иванов", "Иван", CodeExact, CodeExact, StatusReady, false},
		{"  ", "Иванов", "", "", "Иванов", "Иван", CodeMissing, CodeMissing, StatusRequiresConfirmation, false},
		{"Иванов Александр Петрович", "", "", "", "Иванов", "Саша", CodeExact, CodeAliasMatch, StatusRequiresConfirmation, false},
		{"Иванов Александр Петров", "", "Александр", "", "Иванов", "Саша", CodeExact, CodeAliasMatch, StatusRequiresConfirmation, true},
		{"Сидоров Иван Петрович", "Сидоров", "", "Петрович", "Иванов", "Иван", CodeMismatch, CodeExact, StatusRequiresConfirmation, false},
		{"Иванов Иван .", "", "", "", "Иванов", "Иван", CodeExact, CodeExact, StatusRequiresConfirmation, true},
		{"Иванов Иван Петрович Лишнее", "", "", "", "Иванов", "Иван", CodeExact, CodeExact, StatusRequiresConfirmation, true},
		{"Иванов Иван Ильич", "", "", "", "Иванов", "Иван", CodeExact, CodeExact, StatusRequiresConfirmation, true},
		{"Иванов Иван Ильич", "", "", "ильич", "Иванов", "Иван", CodeExact, CodeExact, StatusRequiresConfirmation, true},
		{"Иванов Иван-Петрович", "", "", "", "Иванов", "Иван", CodeExact, CodeMissing, StatusRequiresConfirmation, false},
		{"Иванов Иван Иван", "", "", "", "Иванов", "Иван", CodeExact, CodeMissing, StatusRequiresConfirmation, false},
		{"Иванов", "", "Иванов", "", "Иванов", "Иван", CodeExact, CodeMissing, StatusRequiresConfirmation, false},
		{"Иванов", "", "", "", "Иванов", "Иванов", CodeMissing, CodeMissing, StatusRequiresConfirmation, false},
		{"Иванов Иван", "", "", "", "", "", CodeMissing, CodeMissing, StatusRequiresConfirmation, false},
		{"Петрович Иван Иванов-Сидоров", "", "", "", "Иванов Сидоров", "Иван", CodeMissing, CodeExact, StatusRequiresConfirmation, false},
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

	t.Run("conflicting UF ignored", func(t *testing.T) {
		crm.UnstructuredName = crm.SourceFullName
		crm.FirstName = "Пётр"
		got := Assess(crm, client.SiteClient{UnstructuredName: "Иван Петрович Иванов", Birthday: date})
		if len(got.CRMNameConflicts) != 0 || got.Status != StatusRequiresConfirmation ||
			len(got.Checks) != 2 || got.Checks[0].Code != nameCode || got.Checks[1].Code != CodeExact {
			t.Fatalf("assessment = %+v", got)
		}
	})
}
