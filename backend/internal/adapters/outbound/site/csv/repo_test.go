package csv

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/437i/client-matcher/backend/internal/domain/client"
)

func TestGetByIDs(t *testing.T) {
	repo, err := NewCSVSiteRepo(writeCSV(t, "id,title,birthday\n1,Ваня Иванов,1982-04-15\n"))
	if err != nil {
		t.Fatal(err)
	}
	const id int64 = 1
	want, err := repo.GetByID(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetByIDs(t.Context(), []int64{9, id, id})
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
	if got, err := repo.GetByIDs(ctx, []int64{id}); got != nil || err != context.Canceled {
		t.Fatalf("canceled batch: %v, %v", got, err)
	}
}

func writeCSV(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "site.csv")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}
	return path
}

func TestSiteRepo(t *testing.T) {
	repo, err := NewCSVSiteRepo(writeCSV(t, "id,title,birthday\n"+
		"3586,Ваня Иванов,1982-04-15\n"+
		"3587,Алим Бек кызы,1972-11-04\n"+
		"3588,Одиночка,\n"+
		"0, ,\n"+
		"8,Имя Фамилия,2020-02-30\n"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	cl, err := repo.GetByID(ctx, 3586)
	if err != nil {
		t.Fatal(err)
	}
	if cl.ShortName != "Ваня" || cl.LastName != "Иванов" || (cl.Birthday == nil || *cl.Birthday != (client.Date{Day: 15, Month: 4, Year: 1982})) {
		t.Errorf("unexpected record: %+v", cl)
	}

	multi, err := repo.GetByID(ctx, 3587)
	if err != nil || multi.FullName != "Алим Бек кызы" || multi.UnstructuredName != "Алим Бек кызы" || multi.ShortName != "" || multi.LastName != "" {
		t.Errorf("unexpected record: %+v, err %v", multi, err)
	}

	cl.Birthday.Year = 1
	again, err := repo.GetByID(ctx, 3586)
	if err != nil || again.Birthday.Year != 1982 {
		t.Fatalf("date copy: %+v, %v", again, err)
	}
	for id, name := range map[int64]string{3588: "Одиночка", 0: ""} {
		record, err := repo.GetByID(ctx, id)
		if err != nil || record.UnstructuredName != name || record.LastName != "" || record.ShortName != "" || record.Birthday != nil {
			t.Fatalf("unknown roles: %+v, %v", record, err)
		}
	}
	for _, id := range []int64{8, 9} {
		if _, err := repo.GetByID(ctx, id); !errors.Is(err, client.ErrSiteNotFound) {
			t.Errorf("GetByID(%d): got %v, want ErrSiteNotFound", id, err)
		}
	}
}

func TestSiteRepoPreservesFullName(t *testing.T) {
	const title = "  Иван   Иванов-Сидоров  "
	repo, err := NewCSVSiteRepo(writeCSV(t, "id,title,birthday\n"+
		" 1 ,"+title+", 2010-01-01 \n2,,\n3,   ,\n4,  Одиночка ,\n5,  Иван   Петрович Сидоров  ,\n6,Иван  Петрович Сидоров Орлов,\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		want client.SiteClient
	}{
		{"structured", client.SiteClient{
			ID: 1, FullName: title, ShortName: "Иван", LastName: "Иванов-Сидоров",
			Birthday: &client.Date{Year: 2010, Month: 1, Day: 1},
		}},
		{"empty", client.SiteClient{ID: 2}},
		{"spaces", client.SiteClient{ID: 3, FullName: "   "}},
		{"unstructured", client.SiteClient{ID: 4, FullName: "  Одиночка ", UnstructuredName: "Одиночка"}},
		{"three words", client.SiteClient{ID: 5, FullName: "  Иван   Петрович Сидоров  ", UnstructuredName: "Иван   Петрович Сидоров"}},
		{"four words", client.SiteClient{ID: 6, FullName: "Иван  Петрович Сидоров Орлов", UnstructuredName: "Иван  Петрович Сидоров Орлов"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := repo.GetByID(t.Context(), tc.want.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.FullName != tc.want.FullName {
				t.Errorf("FullName = %q, want %q", got.FullName, tc.want.FullName)
			}
			if got.ID != tc.want.ID || got.ShortName != tc.want.ShortName || got.LastName != tc.want.LastName ||
				got.UnstructuredName != tc.want.UnstructuredName || !reflect.DeepEqual(got.Birthday, tc.want.Birthday) {
				t.Errorf("parsed record = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestSiteRepoDuplicateID(t *testing.T) {
	_, err := NewCSVSiteRepo(writeCSV(t, "id,title,birthday\n1,Ваня Иванов,1982-04-15\n+01,Петя Петров,1982-04-15\n"))
	if !errors.Is(err, ErrDuplicateID) {
		t.Errorf("got %v, want ErrDuplicateID", err)
	}
}

func TestSiteRepoCanceled(t *testing.T) {
	repo, err := NewCSVSiteRepo(writeCSV(t, "id,title,birthday\n0,Demo,\n"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := repo.GetByID(ctx, 0); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
