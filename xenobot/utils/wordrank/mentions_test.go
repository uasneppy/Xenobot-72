package wordrank

import "testing"

func TestMentions(t *testing.T) {
	for _, c := range []struct {
		text, name string
		want       bool
	}{
		{"Кіт у Марією обраної", "Марія", true},
		{"Привіт від Андрієві", "Андрій", true},
		{"ask Olenas brother", "Olena", true},
		{"Оленівка далеко", "Олена", false},
		{"Alexandra came", "Alexander", false},
		{"Мар’яну бачили", "Мар'яна", true},
		{"nobody", "", false},
	} {
		if got := Mentions(c.text, c.name); got != c.want {
			t.Errorf("Mentions(%q, %q) = %v", c.text, c.name, got)
		}
	}
}
