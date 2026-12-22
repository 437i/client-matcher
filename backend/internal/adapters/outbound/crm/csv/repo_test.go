package csv

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
)

func TestGetByIDs(t *testing.T) {
	repo := newRepo(t, crmData)
	const id string = "1352"
	want, err := repo.GetByID(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetByIDs(t.Context(), []string{"missing", id, id})
	if err != nil || len(got) != 1 || !reflect.DeepEqual(got[id], want) || got[id].Birthday == nil {
		t.Fatalf("records = %v, err = %v, want %+v", got, err, want)
	}
	got[id].Birthday.Year = 1
	again, err := repo.GetByID(t.Context(), id)
	if err != nil || !reflect.DeepEqual(again, want) {
		t.Fatalf("stored record changed: %+v, %v", again, err)
	}
	if got, err := repo.GetByIDs(t.Context(), nil); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("empty batch: %v, %v", got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := repo.GetByIDs(ctx, []string{id}); got != nil || err != context.Canceled {
		t.Fatalf("canceled batch: %v, %v", got, err)
	}
}

const crmData = `id,title,birthday,clinic
1352,Иванов Иван Бек кызы,1982-04-15,Наименование Организации
1353,Иванова Мария,1990-01-02,"ООО ""Рога, и копыта"""
1354,Королёв Пётр Сергеевич,2001-09-09,НИИ им. Денисова
`

func writeCSV(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "crm.csv")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}
	return path
}

func newRepo(t *testing.T, content string) *CSVCRMRepo {
	t.Helper()
	repo, err := NewCSVCRMRepo(writeCSV(t, content))
	if err != nil {
		t.Fatalf("NewCSVCRMRepo: %v", err)
	}
	return repo
}

func ids(list []client.CRMClient) []string {
	out := make([]string, 0, len(list))
	for _, c := range list {
		out = append(out, c.ID)
	}
	return out
}

func TestGetByID(t *testing.T) {
	repo := newRepo(t, crmData)
	ctx := context.Background()

	cl, err := repo.GetByID(ctx, "1352")
	if err != nil {
		t.Fatal(err)
	}
	if cl.SourceFullName != "Иванов Иван Бек кызы" {
		t.Errorf("unexpected name: %+v", cl)
	}
	if cl.Birthday == nil || *cl.Birthday != (client.Date{Day: 15, Month: 4, Year: 1982}) {
		t.Errorf("unexpected birthday: %+v", cl.Birthday)
	}

	quoted, _ := repo.GetByID(ctx, "1353")
	if quoted.Clinic != `ООО "Рога, и копыта"` || quoted.Patronymic != "" {
		t.Errorf("unexpected record: %+v", quoted)
	}

	if _, err := repo.GetByID(ctx, "nope"); !errors.Is(err, client.ErrCRMNotFound) {
		t.Errorf("got %v, want ErrCRMNotFound", err)
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := repo.GetByID(canceled, "1352"); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v, want context.Canceled", err)
	}
}

func TestSearch(t *testing.T) {
	repo := newRepo(t, crmData)

	tests := []struct {
		name  string
		query string
		limit int
		want  []string
	}{
		{"last name", "Иванов", 10, []string{"1352", "1353"}},
		{"case insensitive", "иванов", 10, []string{"1352", "1353"}},
		{"prefix", "кор", 10, []string{"1354"}},
		{"ye matches yo", "королев", 10, []string{"1354"}},
		{"first name first", "Иван Иванов", 10, []string{"1352"}},
		{"last and first name", "Иванова Мария", 10, []string{"1353"}},
		{"patronymic word", "бек", 10, []string{"1352"}},
		{"not found", "Сидоров", 10, []string{}},
		{"blank", "   ", 10, []string{}},
		{"limit", "Иванов", 1, []string{"1352"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := repo.Search(context.Background(), tc.query, ports.CRMSearchOptions{Limit: tc.limit})
			if err != nil {
				t.Fatal(err)
			}
			if got == nil {
				t.Fatal("Search must return a non-nil slice")
			}
			if !slices.Equal(ids(got), tc.want) {
				t.Errorf("Search(%q) = %v, want %v", tc.query, ids(got), tc.want)
			}
		})
	}
}

func TestSearchWithRealisticNameAnomalies(t *testing.T) {
	content := `id,title,birthday,clinic
1,Семенов Артем Ильич,2015-01-23,A
2,Захарова Дарья Николаевна,2021-05-16,A
3,Джабраилов Магомед-Амин Юсупович,2017-03-05,A
4,Coколов Даниил Игоревич,2016-06-30,A
8,Волков Александр Тимурович,2020-12-15,A
5,Белова Полина Сергеевна,2019-07-11,A
6,Белова Полина Сергеевна,2019-07-11,B
7,Иванов Иван,2015-01-01,A
`
	repo := newRepo(t, content)

	tests := []struct {
		name  string
		query string
		want  []string
	}{
		{"first name", "артем", []string{"1"}},
		{"patronymic", "ильич", []string{"1"}},
		{"words in any order", "ильич семен", []string{"1"}},
		{"diminutive", "даша", []string{"2"}},
		{"given name alias from site form", "саша волков", []string{"8"}},
		{"hyphenated first name", "амин магомед", []string{"3"}},
		{"mixed Latin and Cyrillic letters", "соколов", []string{"4"}},
		{"single typo", "соколоФ", []string{"4"}},
		{"substring inside word", "ванов", []string{"7"}},
		{"duplicate source records are both returned", "полина белова", []string{"5", "6"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := repo.Search(context.Background(), tc.query, ports.CRMSearchOptions{Limit: 50})
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(ids(got), tc.want) {
				t.Errorf("Search(%q) = %v, want %v", tc.query, ids(got), tc.want)
			}
		})
	}
}

func TestSearchRanksExactMatchesBeforeBroaderMatches(t *testing.T) {
	repo := newRepo(t, `id,title,birthday,clinic
1,Иванова Мария,1990-01-02,A
2,Иванов Иван,1982-04-15,A
`)

	got, err := repo.Search(context.Background(), "иванов", ports.CRMSearchOptions{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"2", "1"}
	if !slices.Equal(ids(got), want) {
		t.Errorf("ranked IDs = %v, want %v", ids(got), want)
	}
}

func TestSearchResultIsIndependentCopy(t *testing.T) {
	repo := newRepo(t, crmData)
	first, _ := repo.Search(context.Background(), "Иванов", ports.CRMSearchOptions{Limit: 10})
	first[0].Birthday.Year = 1
	first[0].Clinic = "changed"
	first[0].Patronymic = "changed"

	again, _ := repo.GetByID(context.Background(), "1352")
	if again.Birthday.Year == 1 || again.Clinic == "changed" || again.Patronymic == "changed" {
		t.Error("mutating a result must not affect the repository")
	}
}

func TestLoadSkipsBadRowsAndHandlesBOM(t *testing.T) {
	content := "\ufeffid,title,birthday,clinic\n" +
		"1,Иванов Иван,1982-04-15,A\n" +
		"2,Только,1982-04-15,B\n" + // нет имени
		"3,Петров Пётр,not-a-date,C\n" + // битая дата
		"4,Сидоров Сидор,1982-04-15\n" + // не хватает колонки
		",Безымянный Ид,1982-04-15,D\n" + // пустой id
		"5,Орлов Олег,1982-04-15,E\n"
	repo := newRepo(t, content)

	for _, id := range []string{"1", "2", "5"} {
		if _, err := repo.GetByID(context.Background(), id); err != nil {
			t.Errorf("record %s must be loaded: %v", id, err)
		}
	}
	for _, id := range []string{"3", "4"} {
		if _, err := repo.GetByID(context.Background(), id); !errors.Is(err, client.ErrCRMNotFound) {
			t.Errorf("record %s must be skipped, got %v", id, err)
		}
	}
}

func TestLoadFileLevelErrors(t *testing.T) {
	t.Run("duplicate id", func(t *testing.T) {
		_, err := NewCSVCRMRepo(writeCSV(t, "id,title,birthday,clinic\n1,Иванов Иван,1982-04-15,A\n1,Петров Пётр,1982-04-15,B\n"))
		if !errors.Is(err, ErrDuplicateID) {
			t.Errorf("got %v, want ErrDuplicateID", err)
		}
	})
	t.Run("wrong header", func(t *testing.T) {
		if _, err := NewCSVCRMRepo(writeCSV(t, "id,name,birthday,clinic\n")); err == nil {
			t.Error("expected error")
		}
	})
	t.Run("missing file", func(t *testing.T) {
		if _, err := NewCSVCRMRepo(filepath.Join(t.TempDir(), "missing.csv")); err == nil {
			t.Error("expected error")
		}
	})
}

func TestIncompleteRows(t *testing.T) {
	repo := newRepo(t, "id,title,birthday,clinic\none,Саша,,A\nempty,,,A\nbad,Тестов Иван,0000-01-01,A\n")
	ctx := context.Background()
	for _, id := range []string{"one", "empty"} {
		c, err := repo.GetByID(ctx, id)
		if err != nil || c.FirstName != "" || c.LastName != "" || c.Patronymic != "" || c.Birthday != nil || (id == "one" && c.SourceFullName != "Саша") {
			t.Fatalf("unknown roles: %+v, %v", c, err)
		}
	}
	if _, err := repo.GetByID(ctx, "bad"); !errors.Is(err, client.ErrCRMNotFound) {
		t.Fatalf("bad date: %v", err)
	}
	for query, want := range map[string]int{"саша": 1, "александр": 0, "": 0} {
		got, err := repo.Search(ctx, query, ports.CRMSearchOptions{Limit: 10})
		if err != nil || len(got) != want {
			t.Fatalf("search %q: %v, %v", query, got, err)
		}
	}
}

func TestSearchBirthdayBeforeCandidateWindow(t *testing.T) {
	const query = "Иванов"
	var rows strings.Builder
	rows.WriteString("id,title,birthday,clinic\n")
	for id := 1000; id < 1201; id++ {
		fmt.Fprintf(&rows, "%d,Иванов Иван,,\n", id)
	}
	rows.WriteString("1201,Иванов Иван,2012-02-29,\n1202,Иванова Анна,2012-02-29,\n")
	repo := newRepo(t, rows.String())
	for _, tc := range []struct {
		name      string
		birthday  *client.Date
		wantFirst string
	}{
		{"site birthday", &client.Date{Year: 2012, Month: 2, Day: 29}, "1201"},
		{"site without birthday", nil, "1000"},
		{"site invalid birthday", &client.Date{Year: 2011, Month: 2, Day: 29}, "1000"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := repo.Search(t.Context(), query, ports.CRMSearchOptions{Limit: 200, Birthday: tc.birthday})
			if err != nil || len(got) != 200 {
				t.Fatalf("search returned %d records, err = %v", len(got), err)
			}
			if got[0].ID != tc.wantFirst {
				t.Fatalf("first ID = %s, want %s", got[0].ID, tc.wantFirst)
			}
			for i, record := range got[1:] {
				wantID := 1000 + i
				if tc.wantFirst != "1201" {
					wantID++
				}
				if record.ID != strconv.Itoa(wantID) {
					t.Fatalf("record %d = %s, want %d", i+1, record.ID, wantID)
				}
			}
		})
	}
}

func TestSearchNameScoreTakesPrecedenceOverBirthday(t *testing.T) {
	repo := newRepo(t, `id,title,birthday,clinic
1,Иванов Иван Петрович,,
2,Иванов Иван,2012-02-29,
`)
	birthday := client.Date{Year: 2012, Month: 2, Day: 29}
	got, err := repo.Search(t.Context(), "Иванов Иван Петрович", ports.CRMSearchOptions{Limit: 2, Birthday: &birthday})
	if err != nil || len(got) != 2 {
		t.Fatalf("search returned %d records, err = %v", len(got), err)
	}
	if got[0].ID != "1" || got[1].ID != "2" {
		t.Fatalf("search IDs = [%s %s], want [1 2]", got[0].ID, got[1].ID)
	}
	if got[0].Birthday != nil || got[1].Birthday == nil || *got[1].Birthday != birthday {
		t.Fatalf("search birthdays = [%v %v], want [nil %v]", got[0].Birthday, got[1].Birthday, birthday)
	}
}

func TestCRMTitlePreservesCSVWhitespace(t *testing.T) {
	const title = " Иванов   Иван "
	repo := newRepo(t, "id,title,birthday,clinic\n42,\""+title+"\",2000-01-01,Fixture\n")
	card, err := repo.GetByID(t.Context(), "42")
	if err != nil || card.SourceFullName != title {
		t.Fatalf("title = %q, error = %v", card.SourceFullName, err)
	}
	results, err := repo.Search(t.Context(), "Ваня Иванов", ports.CRMSearchOptions{Limit: 50})
	if err != nil || len(results) != 1 || results[0].ID != card.ID {
		t.Fatalf("search = %v, error = %v", results, err)
	}
}
