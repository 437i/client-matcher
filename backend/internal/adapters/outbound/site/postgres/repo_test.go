package postgres

import (
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestBuildSitePreservesRawTitle(t *testing.T) {
	tests := []struct {
		name         string
		title        pgtype.Text
		fullName     string
		unstructured string
		shortName    string
		lastName     string
	}{
		{name: "null", title: pgtype.Text{String: "ignored"}},
		{name: "empty", title: pgtype.Text{Valid: true}},
		{name: "whitespace only", title: pgtype.Text{String: "  	 ", Valid: true}, fullName: "  	 "},
		{name: "one word", title: pgtype.Text{String: "  Иван ", Valid: true}, fullName: "  Иван ", unstructured: "Иван"},
		{name: "two words", title: pgtype.Text{String: "  Иван   Иванов-Сидоров  ", Valid: true}, fullName: "  Иван   Иванов-Сидоров  ", shortName: "Иван", lastName: "Иванов-Сидоров"},
		{name: "three words", title: pgtype.Text{String: "  Иван   Петрович Сидоров  ", Valid: true}, fullName: "  Иван   Петрович Сидоров  ", unstructured: "Иван   Петрович Сидоров"},
		{name: "four words", title: pgtype.Text{String: "Иван  Петрович Сидоров Орлов", Valid: true}, fullName: "Иван  Петрович Сидоров Орлов", unstructured: "Иван  Петрович Сидоров Орлов"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := buildSite(1, tt.title, nil)
			if got.FullName != tt.fullName {
				t.Errorf("FullName = %q, want %q", got.FullName, tt.fullName)
			}
			if got.UnstructuredName != tt.unstructured || got.ShortName != tt.shortName || got.LastName != tt.lastName {
				t.Errorf("parsed name = (%q, %q, %q), want (%q, %q, %q)",
					got.UnstructuredName, got.ShortName, got.LastName, tt.unstructured, tt.shortName, tt.lastName)
			}
		})
	}
}
