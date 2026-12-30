package wordrank

import "testing"

// Whoever Mentions would find is among the candidates.
func TestNameIndexCandidates(t *testing.T) {
	names := []string{"Olena Kovalenko", "Олена", "Will", "Bo", "Марія", "Саша Грей"}
	index := NameIndex{}
	for i, name := range names {
		index.Add(int64(i), name)
	}
	for _, text := range []string{
		"I drove Olena home", "Я відвезла Олену", "Then Will left", "And Bo came", "Дзвонили Марії", "Sasha and Саші", "nothing",
	} {
		found := index.Candidates(text)
		for i, name := range names {
			if Mentions(text, name) && !found[int64(i)] {
				t.Errorf("%q: %q is not a candidate", text, name)
			}
		}
	}
}
