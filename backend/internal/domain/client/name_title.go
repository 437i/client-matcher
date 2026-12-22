package client

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// NameWord retains the offsets of a Stage 0 primary token in the original title.
type NameWord struct {
	Primary    string
	Start, End int
}

type NameSpan struct{ Start, End int }

func (s NameSpan) Present() bool { return s.End > s.Start }

func TitleWords(raw string) []NameWord {
	var words []NameWord
	var primary strings.Builder
	var start, end int
	flush := func() {
		if primary.Len() == 0 {
			return
		}
		words = append(words, NameWord{Primary: primary.String(), Start: start, End: end})
		primary.Reset()
	}
	// NFC segments preserve source positions even when folding changes length.
	var iter norm.Iter
	iter.InitString(norm.NFC, raw)
	for !iter.Done() {
		pos := iter.Pos()
		segment := strings.ReplaceAll(foldNameCase(string(iter.Next())), "ё", "е")
		for _, r := range segment {
			if unicode.IsLetter(r) || unicode.IsNumber(r) {
				if primary.Len() == 0 {
					start = pos
				}
				end = iter.Pos()
				primary.WriteRune(r)
			} else {
				flush()
			}
		}
	}
	flush()
	return words
}

func UniqueNameSpan(words []NameWord, role string) NameSpan {
	tokens := TokenizeName(role)
	if len(tokens) == 0 {
		return NameSpan{}
	}
	var found NameSpan
	for i := 0; i+len(tokens) <= len(words); i++ {
		match := true
		for j, token := range tokens {
			if words[i+j].Primary != token.Forms[0].Value {
				match = false
				break
			}
		}
		if match {
			if found.Present() {
				return NameSpan{}
			}
			found = NameSpan{Start: i, End: i + len(tokens)}
		}
	}
	return found
}

// HasCRMTitleRoles reports whether surname and given name have unambiguous
// positions in a two- or three-word CRM title.
func HasCRMTitleRoles(raw string, words []NameWord) bool {
	if len(words) < 2 || len(words) > 3 || strings.TrimSpace(raw[:words[0].Start]) != "" || strings.TrimSpace(raw[words[len(words)-1].End:]) != "" {
		return false
	}
	for i, word := range words {
		if !word.HasSpaceBoundaries(raw) || strings.ContainsFunc(raw[word.Start:word.End], unicode.IsNumber) {
			return false
		}
		if i > 0 && strings.TrimSpace(raw[words[i-1].End:word.Start]) != "" {
			return false
		}
		if word.Primary == "и" || word.Primary == "and" {
			return false
		}
		for _, previous := range words[:i] {
			if previous.Primary == word.Primary {
				return false
			}
		}
	}
	return true
}

func (w NameWord) HasSpaceBoundaries(raw string) bool {
	before, _ := utf8.DecodeLastRuneInString(raw[:w.Start])
	after, _ := utf8.DecodeRuneInString(raw[w.End:])
	return (w.Start == 0 || unicode.IsSpace(before)) && (w.End == len(raw) || unicode.IsSpace(after))
}
