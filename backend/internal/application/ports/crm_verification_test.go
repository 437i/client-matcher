package ports

import "testing"

func TestStrictVerificationContractConstants(t *testing.T) {
	if StrictPredicateVersion != 1 {
		t.Fatalf("StrictPredicateVersion = %d, want 1", StrictPredicateVersion)
	}
	if StrictStageInitial != "initial" || StrictStageFinal != "final" || StrictStageDiagnostic != "diagnostic" {
		t.Fatalf("stage values = %q/%q/%q", StrictStageInitial, StrictStageFinal, StrictStageDiagnostic)
	}
	for _, reason := range []StrictVerificationReason{
		StrictReasonTitleFilterUnverified,
		StrictReasonUnsupported,
	} {
		if reason == "" {
			t.Fatal("empty strict verification reason")
		}
	}
	if StrictReasonTitleFilterUnverified != "title_filter_unverified" || StrictReasonUnsupported != "unsupported" {
		t.Fatalf("reasons changed: %q/%q", StrictReasonTitleFilterUnverified, StrictReasonUnsupported)
	}
	if StrictVerificationDayAndFull != "day_and_full" || StrictVerificationDayAndTitle != "day_and_title" {
		t.Fatalf("mode values changed: %q/%q", StrictVerificationDayAndFull, StrictVerificationDayAndTitle)
	}
}

func TestStrictCharacterClassAndVisibilityValidation(t *testing.T) {
	for _, class := range []StrictCharacterClass{
		StrictCharacterClassCyrillic,
		StrictCharacterClassYo,
		StrictCharacterClassHyphen,
		StrictCharacterClassUnicodeNFC,
	} {
		if !StrictCharacterClassValid(class) {
			t.Fatalf("valid class %q rejected", class)
		}
	}
	for _, class := range []StrictCharacterClass{"", "latin", "Cyrillic"} {
		if StrictCharacterClassValid(class) {
			t.Fatalf("invalid class %q accepted", class)
		}
	}
	for _, scope := range []StrictVisibilityScope{StrictVisibilityOwnerAssumptionAll, StrictVisibilityVerifiedAll} {
		if !StrictVisibilityScopeValid(scope) {
			t.Fatalf("valid visibility %q rejected", scope)
		}
	}
	for _, scope := range []StrictVisibilityScope{"", "unknown", "ALL"} {
		if StrictVisibilityScopeValid(scope) {
			t.Fatalf("invalid visibility %q accepted", scope)
		}
	}
}
