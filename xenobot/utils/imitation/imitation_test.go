package imitation

import "testing"

func TestImitates(t *testing.T) {
	john := Person{First: "John", Last: "Smith", Username: "john_smith"}
	alex := Person{First: "Alex", Username: "alex"}
	long := Person{First: "Alexander"}
	cyr := Person{First: "Оксана", Last: "Коваль", Username: "oksana_koval"}
	mira := Person{First: "Mira", Last: "Moon", Username: "mira_wills"}
	admins := []Person{john, alex, long, cyr, mira}
	for _, tc := range []struct {
		name   string
		member Person
		want   bool
	}{
		{"same full name", Person{First: "John", Last: "Smith"}, true},
		{"case, spacing, emoji and punctuation", Person{First: "  JOHN.", Last: "smith 🔥!"}, true},
		{"one field holds both names", Person{First: "JohnSmith"}, true},
		{"look-alike letters", Person{First: "Jоhn", Last: "Ѕmith"}, true},
		{"invisible characters", Person{First: "Jo\u200bhn", Last: "Smi\u00adth"}, true},
		{"full-width letters", Person{First: "Ｊｏｈｎ", Last: "Smith"}, true},
		{"overlay marks", Person{First: "J\u0336ohn", Last: "Smith"}, true},
		{"one long word of the admin", Person{First: "alexander"}, true},
		{"a short single name is left alone", Person{First: "Alex"}, false},
		{"Cyrillic admin, Latin copy", Person{First: "Oкcaнa", Last: "Кoвaль"}, true},
		{"with a role word", Person{First: "John Smith", Last: "| Admin"}, true},
		{"role word first", Person{First: "Support", Last: "John Smith"}, true},
		{"Ukrainian role word", Person{First: "Оксана Коваль", Last: "(адмін)"}, true},
		{"Russian role word with a look-alike", Person{First: "Оксана Коваль", Last: "пoддержкa"}, true},
		{"Hindi role word", Person{First: "John Smith", Last: "एडमिन"}, true},
		{"short name with a role word", Person{First: "Alex", Last: "Admin"}, false},
		{"bare claim", Person{First: "Admin"}, false},
		{"bare claim of two words", Person{First: "Admin", Last: "Support"}, false},
		{"another word added", Person{First: "John Smith", Last: "Junior"}, false},
		{"another name", Person{First: "Jane", Last: "Smith"}, false},
		{"username copy with a zero", Person{First: "x", Username: "j0hn_smith"}, true},
		{"username without the underscore", Person{First: "x", Username: "johnsmith"}, true},
		{"username with rn for m", Person{First: "x", Username: "rnira_wills"}, true},
		{"username with vv for w", Person{First: "x", Username: "mira_vvills"}, true},
		{"username with 1 for l", Person{First: "x", Username: "mira_wi1ls"}, true},
		{"a short username is left alone", Person{First: "x", Username: "a1ex"}, false},
		{"the real same username is not a copy", Person{First: "x", Username: "John_Smith"}, false},
		{"no names at all", Person{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Imitates(tc.member, admins); got != tc.want {
				t.Errorf("Imitates(%+v) = %v, want %v", tc.member, got, tc.want)
			}
		})
	}
}

func TestImitatesNobody(t *testing.T) {
	if Imitates(Person{First: "John", Last: "Smith"}, nil) {
		t.Error("nobody to imitate")
	}
	// An admin whose name is made of role words only is a claim, not a name.
	if Imitates(Person{First: "Administrator"}, []Person{{First: "Administrator"}}) {
		t.Error("a role word is not an administrator's name")
	}
}

func TestHash(t *testing.T) {
	a, b := Person{First: "A", Last: "B"}, Person{First: "C", Username: "d"}
	if Hash([]Person{a, b}) != Hash([]Person{b, a}) {
		t.Error("the order of the administrators must not matter")
	}
	for name, other := range map[string][]Person{
		"one fewer": {a}, "renamed": {a, {First: "C", Username: "e"}}, "moved between fields": {{First: "AB"}, b},
	} {
		if Hash(other) == Hash([]Person{a, b}) {
			t.Errorf("%s gave the same hash", name)
		}
	}
}
