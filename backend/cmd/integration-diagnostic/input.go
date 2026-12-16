//go:build integrationdiagnostic

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"github.com/437i/client-matcher/backend/internal/domain/client"
)

const maxInput = 16 << 10

var errInput = errors.New("INVALID_INPUT")

type diagnosticInput struct {
	Bitrix bitrixInput `json:"bitrix"`
	Site   struct {
		ControlID               string  `json:"control_site_id"`
		ExpectedBackendDatabase *string `json:"expected_backend_database"`
		ExpectedBackendUser     *string `json:"expected_backend_user"`
	} `json:"site"`
	Admin confirmations `json:"admin_confirmations"`
}

type bitrixInput struct {
	ControlID string `json:"control_item_id"`
	Fragments struct {
		Title      string `json:"title"`
		LastName   string `json:"last_name"`
		FirstName  string `json:"first_name"`
		Patronymic string `json:"patronymic"`
	} `json:"field_fragments"`
	ORField         string `json:"or_probe_field"`
	Search          string `json:"adapter_search_query"`
	Pagination      string `json:"pagination_query"`
	DateFilterField string `json:"date_filter_field"`
	Birthday        string `json:"expected_birthday"`
}

type confirmations struct {
	SiteDBLogging             bool             `json:"site_db_logging_confirmed"`
	SiteDBLoggingRiskAccepted bool             `json:"site_db_logging_risk_accepted"`
	Ingress                   bool             `json:"bitrix_ingress_logging_confirmed"`
	IngressRiskAccepted       bool             `json:"bitrix_ingress_logging_risk_accepted"`
	Site                      siteConfirmation `json:"site_pgbouncer"`
	OD                        odConfirmation   `json:"od_route"`
}

type siteConfirmation struct {
	Mode        string `json:"pool_mode"`
	Version     string `json:"pgbouncer_version"`
	MaxPrepared *int   `json:"max_prepared_statements"`
	Confirmed   bool   `json:"dba_confirmed"`
}

type odConfirmation struct {
	Route     string `json:"route"`
	Mode      string `json:"pool_mode"`
	Confirmed bool   `json:"dba_confirmed"`
}

func readInput(path string) (diagnosticInput, error) {
	data, err := readPrivateInput(path)
	if err != nil {
		return diagnosticInput{}, err
	}
	return decodeInput(data)
}

func readPrivateInput(path string) ([]byte, error) {
	before, err := os.Lstat(path)
	if err != nil || !privateFile(before) {
		return nil, errInput
	}
	// O_NOFOLLOW rejects a substituted symlink. O_NONBLOCK avoids a substituted FIFO hanging open.
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errInput
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !privateFile(opened) || !os.SameFile(before, opened) {
		return nil, errInput
	}
	current, err := os.Lstat(path)
	if err != nil || !privateFile(current) || !os.SameFile(opened, current) {
		return nil, errInput
	}
	data, err := io.ReadAll(io.LimitReader(file, maxInput+1))
	if err != nil || len(data) > maxInput {
		return nil, errInput
	}
	return data, nil
}

func privateFile(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Geteuid()) && info.Mode().IsRegular() && info.Mode().Perm()&0077 == 0 && info.Size() <= maxInput
}

func decodeInput(data []byte) (diagnosticInput, error) {
	var input diagnosticInput
	if len(data) > maxInput || !decodeStrictInput(data, &input) || !input.valid() {
		return diagnosticInput{}, errInput
	}
	return input, nil
}

func decodeStrictInput(data []byte, input any) bool {
	return decodeStrictInputWithNullStrings(data, input, false)
}

func decodeStrictInputWithNullStrings(data []byte, input any, nullableStrings bool) bool {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if !utf8.Valid(data) || !checkInputValue(decoder, reflect.TypeOf(input).Elem(), nullableStrings) {
		return false
	}
	if _, err := decoder.Token(); err != io.EOF {
		return false
	}
	return json.Unmarshal(data, input) == nil
}

// Check exact field names, types and duplicates before encoding/json fills the structs.
func checkInputValue(decoder *json.Decoder, expected reflect.Type, nullableStrings bool) bool {
	token, err := decoder.Token()
	if err != nil {
		return false
	}
	if expected.Kind() == reflect.Pointer {
		if token == nil {
			return nullableStrings || expected.Elem().Kind() != reflect.String
		}
		expected = expected.Elem()
	}
	switch expected.Kind() {
	case reflect.Slice:
		if token != json.Delim('[') {
			return false
		}
		for decoder.More() {
			if !checkInputValue(decoder, expected.Elem(), nullableStrings) {
				return false
			}
		}
		closeToken, err := decoder.Token()
		return err == nil && closeToken == json.Delim(']')
	case reflect.Struct:
		if token != json.Delim('{') {
			return false
		}
		seen := make(map[string]bool)
		for decoder.More() {
			rawKey, err := decoder.Token()
			key, ok := rawKey.(string)
			if err != nil || !ok || seen[key] {
				return false
			}
			seen[key] = true
			var fieldType reflect.Type
			for i := range expected.NumField() {
				field := expected.Field(i)
				if field.Tag.Get("json") == key {
					fieldType = field.Type
					break
				}
			}
			if fieldType == nil || !checkInputValue(decoder, fieldType, nullableStrings) {
				return false
			}
		}
		closeToken, err := decoder.Token()
		return err == nil && closeToken == json.Delim('}')
	case reflect.String:
		_, ok := token.(string)
		return ok
	case reflect.Bool:
		_, ok := token.(bool)
		return ok
	case reflect.Int:
		_, ok := token.(json.Number)
		return ok
	default:
		return false
	}
}

var versionPattern = regexp.MustCompile(`^[0-9]{1,4}\.[0-9]{1,4}(\.[0-9]{1,4})?([+-][0-9A-Za-z.-]{1,16})?$`)

func (in diagnosticInput) valid() bool {
	b, s, o := in.Bitrix, in.Admin.Site, in.Admin.OD
	for _, id := range []string{b.ControlID, in.Site.ControlID} {
		if id != "" && canonicalID(id) == 0 {
			return false
		}
	}
	database, user := in.Site.ExpectedBackendDatabase, in.Site.ExpectedBackendUser
	if (database != nil || user != nil) && (!validBackendIdentifier(database) || !validBackendIdentifier(user)) {
		return false
	}
	for _, value := range []string{b.Fragments.Title, b.Fragments.LastName, b.Fragments.FirstName, b.Fragments.Patronymic, b.Search, b.Pagination} {
		if len(value) > 256 || (value != "" && strings.TrimSpace(value) == "") || strings.ContainsFunc(value, unicode.IsControl) {
			return false
		}
	}
	if b.Birthday != "" {
		if len(b.Birthday) != 10 {
			return false
		}
		if _, err := client.ParseDate(b.Birthday); err != nil {
			return false
		}
	}
	if b.DateFilterField != "" && (b.dateFilterAnchor().Value == "" || b.Birthday == "") {
		return false
	}
	return oneOf(b.ORField, "", "title", "last_name", "first_name", "patronymic") &&
		oneOf(s.Mode, "", "session", "transaction", "statement", "unknown") &&
		oneOf(o.Mode, "", "session", "transaction", "statement", "unknown", "not_applicable") &&
		oneOf(o.Route, "", "direct", "pgbouncer", "unknown") &&
		(oneOf(s.Version, "", "unknown") || versionPattern.MatchString(s.Version)) &&
		(s.MaxPrepared == nil || *s.MaxPrepared >= 0)
}

func validBackendIdentifier(value *string) bool {
	return value != nil && *value != "" && len(*value) <= 63 &&
		strings.TrimSpace(*value) == *value && !strings.ContainsFunc(*value, unicode.IsControl)
}

func canonicalID(s string) int64 {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 || strconv.FormatInt(n, 10) != s {
		return 0
	}
	return n
}

func oneOf(s string, options ...string) bool {
	for _, option := range options {
		if s == option {
			return true
		}
	}
	return false
}
