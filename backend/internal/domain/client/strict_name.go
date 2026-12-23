package client

import "slices"

type GivenNameRelation uint8

const (
	GivenNameNoMatch GivenNameRelation = iota
	GivenNameEqual
	GivenNameDirectUnique
	GivenNameAmbiguousShort
	GivenNameTransitiveOnly
)

type strictNameIndex struct {
	coreAliases    map[string]map[string]struct{}
	aliasOfficials map[string][]string
	variantGroups  map[string]map[int]struct{}
	neighbors      map[string]map[string]struct{}
}

var strictNames = mustBuildStrictNameIndex()

func mustBuildStrictNameIndex() strictNameIndex {
	core, variants, err := loadAliasData(aliasCoreJSON, aliasVariantsJSON)
	if err != nil {
		panic(err)
	}
	return newStrictNameIndex(core, variants)
}

func newStrictNameIndex(core map[string][]string, variants [][]string) strictNameIndex {
	index := strictNameIndex{
		coreAliases:    make(map[string]map[string]struct{}, len(core)),
		aliasOfficials: make(map[string][]string),
		variantGroups:  make(map[string]map[int]struct{}),
		neighbors:      make(map[string]map[string]struct{}),
	}
	addEdge := func(a, b string) {
		if index.neighbors[a] == nil {
			index.neighbors[a] = make(map[string]struct{})
		}
		index.neighbors[a][b] = struct{}{}
		if index.neighbors[b] == nil {
			index.neighbors[b] = make(map[string]struct{})
		}
		index.neighbors[b][a] = struct{}{}
	}
	for official, aliases := range core {
		set := make(map[string]struct{}, len(aliases))
		for _, alias := range aliases {
			set[alias] = struct{}{}
			index.aliasOfficials[alias] = append(index.aliasOfficials[alias], official)
			addEdge(official, alias)
		}
		index.coreAliases[official] = set
	}
	for groupID, group := range variants {
		for _, word := range group {
			if index.variantGroups[word] == nil {
				index.variantGroups[word] = make(map[int]struct{})
			}
			index.variantGroups[word][groupID] = struct{}{}
		}
		for i := 0; i < len(group); i++ {
			for j := i + 1; j < len(group); j++ {
				addEdge(group[i], group[j])
			}
		}
	}
	for alias, officials := range index.aliasOfficials {
		slices.Sort(officials)
		index.aliasOfficials[alias] = slices.Compact(officials)
	}
	return index
}

// StrictGivenNameRelation определяет строгое отношение имён без fuzzy-сравнения
// и сворачивания гомоглифов: только точное равенство, прямая связь по словарю
// и вариантам написания либо связь через цепочку словаря.
func StrictGivenNameRelation(a, b string) GivenNameRelation {
	a = NormalizeName(a)
	b = NormalizeName(b)
	if a == "" || b == "" {
		return GivenNameNoMatch
	}
	index := strictNames
	if a == b {
		if index.sideAmbiguous(a) {
			return GivenNameAmbiguousShort
		}
		return GivenNameEqual
	}
	direct := index.isAliasOfOfficial(b, a) || index.isAliasOfOfficial(a, b) || index.sameVariantGroup(a, b)
	if direct {
		if index.directAmbiguous(a, b) {
			return GivenNameAmbiguousShort
		}
		return GivenNameDirectUnique
	}
	if index.connected(a, b) {
		if index.sideAmbiguous(a) || index.sideAmbiguous(b) {
			return GivenNameAmbiguousShort
		}
		return GivenNameTransitiveOnly
	}
	return GivenNameNoMatch
}

func (index strictNameIndex) isAliasOfOfficial(official, alias string) bool {
	_, ok := index.coreAliases[official][alias]
	return ok
}

func (index strictNameIndex) sameVariantGroup(a, b string) bool {
	left, right := index.variantGroups[a], index.variantGroups[b]
	if len(left) == 0 || len(right) == 0 {
		return false
	}
	if len(left) > len(right) {
		left, right = right, left
	}
	for groupID := range left {
		if _, ok := right[groupID]; ok {
			return true
		}
	}
	return false
}

func (index strictNameIndex) sideAmbiguous(word string) bool {
	return len(index.aliasOfficials[word]) > 1 || len(index.variantGroups[word]) > 1
}

func (index strictNameIndex) directAmbiguous(a, b string) bool {
	return index.sideAmbiguous(a) || index.sideAmbiguous(b)
}

func (index strictNameIndex) connected(from, to string) bool {
	visited := map[string]struct{}{from: {}}
	queue := []string{from}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		for next := range index.neighbors[current] {
			if next == to {
				return true
			}
			if _, seen := visited[next]; !seen {
				visited[next] = struct{}{}
				queue = append(queue, next)
			}
		}
	}
	return false
}
