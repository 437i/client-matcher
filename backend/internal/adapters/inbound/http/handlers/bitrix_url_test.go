package handlers

import (
	"errors"
	"testing"
)

func TestBitrixChildCardURL(t *testing.T) {
	const prefix = "https://bitrix.podari-zhizn.ru/page/children_database/deti/type/135/details/"

	tests := []struct {
		name string
		id   string
		want string
	}{
		{name: "minimum positive ID", id: "1", want: prefix + "1/"},
		{name: "ordinary ID", id: "26176", want: prefix + "26176/"},
		{name: "large ID", id: "9876543210123", want: prefix + "9876543210123/"},
		{name: "maximum int64", id: "9223372036854775807", want: prefix + "9223372036854775807/"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := bitrixChildCardURL(tt.id)
			if err != nil {
				t.Fatalf("bitrixChildCardURL(%q) error = %v", tt.id, err)
			}
			if got != tt.want {
				t.Fatalf("bitrixChildCardURL(%q) = %q, want %q", tt.id, got, tt.want)
			}
		})
	}
}

func TestBitrixChildCardURLRejectsInvalidCRMID(t *testing.T) {
	tests := []struct {
		name string
		id   string
	}{
		{name: "empty", id: ""},
		{name: "zero", id: "0"},
		{name: "negative", id: "-123"},
		{name: "plus sign", id: "+123"},
		{name: "leading zeros", id: "00123"},
		{name: "leading space", id: " 123"},
		{name: "trailing space", id: "123 "},
		{name: "tab", id: "\t123"},
		{name: "newline", id: "123\n"},
		{name: "letters", id: "12a3"},
		{name: "decimal", id: "12.3"},
		{name: "exponent", id: "1e3"},
		{name: "int64 overflow", id: "9223372036854775808"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := bitrixChildCardURL(tt.id)
			if !errors.Is(err, errInvalidBitrixCRMID) {
				t.Fatalf("bitrixChildCardURL(%q) error = %v, want %v", tt.id, err, errInvalidBitrixCRMID)
			}
			if got != "" {
				t.Fatalf("bitrixChildCardURL(%q) URL = %q, want empty string", tt.id, got)
			}
		})
	}
}
