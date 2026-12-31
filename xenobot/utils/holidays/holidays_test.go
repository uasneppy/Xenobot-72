package holidays

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func names0(code, date string) string {
	d, err := time.Parse(time.DateOnly, date)
	if err != nil {
		panic(err)
	}
	var out []string
	for _, h := range On(code, d.Year(), d.Month(), d.Day()) {
		out = append(out, h.Name)
	}
	return strings.Join(out, ",")
}

func TestEaster(t *testing.T) {
	for _, date := range []string{"2026-04-05", "2027-03-28", "2028-04-16"} {
		if got := names0("de", date); got != "Easter" {
			t.Errorf("western Easter %s = %q", date, got)
		}
	}
	for _, date := range []string{"2026-04-12", "2027-05-02", "2028-04-16"} {
		if got := names0("ua", date); got != "Easter" {
			t.Errorf("Orthodox Easter %s = %q", date, got)
		}
	}
}

func TestOn(t *testing.T) {
	cases := []struct{ code, date, want string }{
		{"ua", "2027-01-01", "New Year"},
		{"ua", "2026-08-24", "Independence Day"},           // fixed
		{"ua", "2026-05-21", "Vyshyvanka Day"},             // 3rd Thursday
		{"ua", "2026-05-31", "Trinity Sunday"},             // Orthodox Easter+49
		{"cz", "2026-04-06", "Easter Monday"},              // western Easter+1
		{"br", "2026-02-17", "Carnival"},                   // western Easter-47
		{"gb", "2026-05-04", "Early May bank holiday"},     // 1st Monday
		{"gb", "2026-05-25", "Spring bank holiday"},        // last Monday
		{"gb", "2027-05-31", "Spring bank holiday"},        // last Monday on the 31st
		{"ca", "2026-05-18", "Victoria Day"},               // Monday before 25 May
		{"ca", "2027-05-24", "Victoria Day"},               // 24 May is a Monday
		{"us", "2026-11-26", "Thanksgiving"},               // 4th Thursday
		{"us", "2027-01-18", "Martin Luther King Jr. Day"}, // 3rd Monday
		{"pl", "2024-05-03", "Constitution Day"},           // one rule
		{"es", "2029-04-01", "Easter"},                     // Easter on the 1st of a month
		{"ua", "2027-01-07", ""},                           // not the old Christmas
		{"ua", "2026-05-09", ""},                           // mourning days are left out
		{"ua", "2026-10-14", ""},
		{"ua", "2026-11-28", ""}, // Holodomor remembrance
		{"pl", "2026-11-01", ""},
		{"us", "2026-05-25", ""}, // Memorial Day
		{"xx", "2027-01-01", ""},
	}
	for _, c := range cases {
		if got := names0(c.code, c.date); got != c.want {
			t.Errorf("On(%s, %s) = %q, want %q", c.code, c.date, got, c.want)
		}
	}
}

func TestTwoOnOneDay(t *testing.T) {
	if got := names0("pt", "2038-04-25"); got != "Easter,Freedom Day" {
		t.Errorf("got %q", got)
	}
}

func TestCountries(t *testing.T) {
	for _, code := range Countries {
		if !Valid(code) || Name(code) == "" || len(rules[code]) == 0 {
			t.Errorf("country %q is incomplete", code)
		}
		if hs := On(code, 2027, time.January, 1); len(hs) != 1 || !hs[0].NewYear {
			t.Errorf("%s New Year = %+v", code, hs)
		}
	}
	if Valid("") || Name("xx") != "" {
		t.Error("an unknown code is accepted")
	}
}

func TestLeafPackage(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatal("no files", err)
	}
	for _, name := range files {
		parsed, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, spec := range parsed.Imports {
			path, _ := strconv.Unquote(spec.Path.Value)
			if first, _, _ := strings.Cut(path, "/"); strings.Contains(first, ".") {
				t.Errorf("%s imports %q", name, path)
			}
		}
	}
}
