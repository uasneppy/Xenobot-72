package wordrank

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// NameIndex finds which of very many names a text may mention, so that Mentioned is asked only about those.
// It holds every form of every name word.
type NameIndex map[string][]int64

// Add puts one name of id into the index.
func (x NameIndex) Add(id int64, name string) {
	put := func(word string) {
		if ids := x[word]; !slices.Contains(ids, id) {
			x[word] = append(ids, id)
		}
	}
	for _, part := range mentionWords(name) {
		put(part.text)
		if utf8.RuneCountInString(part.text) >= minRunes && strings.ContainsFunc(part.text, unicode.IsLetter) {
			for form := range formsOf(part.text) {
				put(form)
			}
		}
	}
}

// Candidates are the IDs with a name word among the words of text: no other ID's name is mentioned in it.
func (x NameIndex) Candidates(text string) map[int64]bool {
	ids := map[int64]bool{}
	for _, w := range mentionWords(text) {
		for _, id := range x[w.text] {
			ids[id] = true
		}
	}
	return ids
}
