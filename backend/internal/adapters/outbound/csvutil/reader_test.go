package csvutil

import (
	"encoding/csv"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestReadFileModes(t *testing.T) {
	header := []string{"id", "title", "birthday"}
	const data = "\ufeff ID , TITLE , Birthday \n" +
		" 1 ,  a   b  , 2010-01-01 \n" +
		"2,,\n" +
		"3,short\n" +
		"4,ba\"re,\n" +
		"5, \"x\",2010-01-01\n" +
		"6,\"  quoted  \",\n"
	for _, tc := range []struct {
		name string
		read func(string, []string) ([]Row, error)
		want []Row
	}{
		{"trimmed", ReadFile, []Row{
			{Line: 2, Fields: []string{"1", "a   b", "2010-01-01"}},
			{Line: 3, Fields: []string{"2", "", ""}},
			{Line: 6, Fields: []string{"5", "x", "2010-01-01"}},
			{Line: 7, Fields: []string{"6", "quoted", ""}},
		}},
		{"raw", ReadFileRaw, []Row{
			{Line: 2, Fields: []string{" 1 ", "  a   b  ", " 2010-01-01 "}},
			{Line: 3, Fields: []string{"2", "", ""}},
			{Line: 7, Fields: []string{"6", "  quoted  ", ""}},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Run("fields_and_skipped_rows", func(t *testing.T) {
				got, err := tc.read(writeTestCSV(t, data), header)
				if err != nil || !reflect.DeepEqual(got, tc.want) {
					t.Fatalf("rows = %#v, err = %v, want %#v", got, err, tc.want)
				}
			})
			t.Run("invalid_header", func(t *testing.T) {
				if got, err := tc.read(writeTestCSV(t, "id,wrong,birthday\n"), header); err == nil || got != nil {
					t.Fatalf("rows = %#v, err = %v, want header error", got, err)
				}
			})
			t.Run("quoted_header", func(t *testing.T) {
				path := writeTestCSV(t, "id, \"title\",birthday\n")
				if _, err := tc.read(path, header); err != nil {
					t.Fatalf("read quoted header: %v", err)
				}
			})
			t.Run("fatal_quote", func(t *testing.T) {
				path := writeTestCSV(t, "id,title,birthday\n1,ok,\n2,\"unfinished\n3,ok,\n")
				if got, err := tc.read(path, header); !errors.Is(err, csv.ErrQuote) || got != nil {
					t.Fatalf("rows = %#v, err = %v, want csv.ErrQuote", got, err)
				}
			})
		})
	}
}

func writeTestCSV(t *testing.T, data string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "input.csv")
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
