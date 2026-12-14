package client

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

//go:embed data/name_aliases_core.json
var aliasCoreJSON string

//go:embed data/name_spelling_variants.json
var aliasVariantsJSON string

func loadAliasData(coreJSON, variantsJSON string) (map[string][]string, [][]string, error) {
	core, err := loadAliasCore(coreJSON)
	if err != nil {
		return nil, nil, fmt.Errorf("name_aliases_core.json: %w", err)
	}
	var variants [][]string
	if err := json.Unmarshal([]byte(variantsJSON), &variants); err != nil {
		return nil, nil, fmt.Errorf("name_spelling_variants.json: %w", err)
	}
	if len(variants) == 0 {
		return nil, nil, fmt.Errorf("name_spelling_variants.json: empty dictionary")
	}
	for i, group := range variants {
		if len(group) < 2 {
			return nil, nil, fmt.Errorf("name_spelling_variants.json: group %d needs at least two variants", i)
		}
		if err := normalizeAliasGroup(group, ""); err != nil {
			return nil, nil, fmt.Errorf("name_spelling_variants.json: group %d: %w", i, err)
		}
	}
	return core, variants, nil
}

func loadAliasCore(source string) (map[string][]string, error) {
	if !json.Valid([]byte(source)) {
		return nil, fmt.Errorf("invalid JSON")
	}
	decoder := json.NewDecoder(strings.NewReader(source))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil, fmt.Errorf("expected an object")
	}
	// Read keys individually so repeated JSON keys cannot silently replace a group.
	core := make(map[string][]string)
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		official, err := normalizeAliasWord(key.(string))
		if err != nil {
			return nil, err
		}
		if _, exists := core[official]; exists {
			return nil, fmt.Errorf("duplicate official name %q", official)
		}
		var aliases []string
		if err := decoder.Decode(&aliases); err != nil {
			return nil, fmt.Errorf("name %q: %w", official, err)
		}
		if len(aliases) == 0 {
			return nil, fmt.Errorf("name %q: empty alias list", official)
		}
		if err := normalizeAliasGroup(aliases, official); err != nil {
			return nil, fmt.Errorf("name %q: %w", official, err)
		}
		core[official] = aliases
	}
	if len(core) == 0 {
		return nil, fmt.Errorf("empty dictionary")
	}
	return core, nil
}

func normalizeAliasWord(raw string) (string, error) {
	word := NormalizeName(raw)
	tokens := nameWords(word)
	if len(tokens) != 1 || tokens[0] != word {
		return "", fmt.Errorf("expected one name token, got %q", raw)
	}
	return word, nil
}

func normalizeAliasGroup(group []string, official string) error {
	seen := make(map[string]bool, len(group))
	for i, raw := range group {
		word, err := normalizeAliasWord(raw)
		if err != nil {
			return err
		}
		if word == official || seen[word] {
			return fmt.Errorf("self-reference or duplicate name %q", word)
		}
		group[i] = word
		seen[word] = true
	}
	return nil
}

func mustBuildSearchAliases() map[string][]string {
	core, variants, err := loadAliasData(aliasCoreJSON, aliasVariantsJSON)
	if err != nil {
		panic(err)
	}
	return buildSearchAliases(core, variants)
}

func buildSearchAliases(core map[string][]string, variants [][]string) map[string][]string {
	aliases := buildNameAliases()
	for official, forms := range core {
		for _, form := range forms {
			aliases[official] = append(aliases[official], form)
			aliases[form] = append(aliases[form], official)
		}
	}
	for _, group := range variants {
		for i, word := range group {
			aliases[word] = append(aliases[word], group[:i]...)
			aliases[word] = append(aliases[word], group[i+1:]...)
		}
	}
	for word, forms := range aliases {
		slices.Sort(forms)
		aliases[word] = slices.Compact(forms)
	}
	return aliases
}
