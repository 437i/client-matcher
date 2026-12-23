package client

import "testing"

func TestStrictGivenNameRelation(t *testing.T) {
	tests := []struct {
		name string
		a, b string
		want GivenNameRelation
	}{
		{"equal case", "Иван", "иван", GivenNameEqual},
		{"equal yo", "Пётр", "петр", GivenNameEqual},
		{"equal spaces", "  Иван ", "иван", GivenNameEqual},
		{"sasha equals sasha", "Саша", "Саша", GivenNameAmbiguousShort},
		{"zhenya equals zhenya", "Женя", "Женя", GivenNameAmbiguousShort},
		{"alik equals alik", "Алик", "Алик", GivenNameAmbiguousShort},
		{"vanya equals vanya", "Ваня", "Ваня", GivenNameEqual},
		{"sofya equals sofya", "Софья", "Софья", GivenNameEqual},
		{"sasha shura ambiguous transitive", "Саша", "Шура", GivenNameAmbiguousShort},
		{"sasha alexander", "Саша", "Александр", GivenNameAmbiguousShort},
		{"sasha alexandra", "Саша", "Александра", GivenNameAmbiguousShort},
		{"zhenya evgeny", "Женя", "Евгений", GivenNameAmbiguousShort},
		{"zhenya evgenia", "Женя", "Евгения", GivenNameAmbiguousShort},
		{"alik alexander", "Алик", "Александр", GivenNameAmbiguousShort},
		{"vanya ivan", "Ваня", "Иван", GivenNameDirectUnique},
		{"petya pyotr", "Петя", "Пётр", GivenNameDirectUnique},
		{"sofya sofia", "Софья", "София", GivenNameDirectUnique},
		{"daniil danila", "Даниил", "Данила", GivenNameDirectUnique},
		{"daniil danil", "Даниил", "Данил", GivenNameDirectUnique},
		{"alexander alexandra", "Александр", "Александра", GivenNameTransitiveOnly},
		{"typo", "Александр", "Алексанр", GivenNameNoMatch},
		{"letters swapped", "Иван", "Ивна", GivenNameNoMatch},
		{"different names", "Иван", "Пётр", GivenNameNoMatch},
		{"homoglyph latin a", "Иван", "Ив\u0061н", GivenNameNoMatch},
		{"empty left", "", "Иван", GivenNameNoMatch},
		{"empty right", "Иван", "   ", GivenNameNoMatch},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := StrictGivenNameRelation(tt.a, tt.b); got != tt.want {
				t.Fatalf("StrictGivenNameRelation(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.want)
			}
			if got := StrictGivenNameRelation(tt.b, tt.a); got != tt.want {
				t.Fatalf("StrictGivenNameRelation(%q, %q) = %d, want %d (symmetry)", tt.b, tt.a, got, tt.want)
			}
		})
	}
}
