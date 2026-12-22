package chatprompt

import (
	"strconv"
	"strings"
	"testing"
)

func TestLoreSlangPrompts(t *testing.T) {
	static := LoreSlangStatic()
	if !strings.HasPrefix(static, LoreStatic()) || !strings.Contains(static, `{"lore":[...],"slang":[{"term":"...","meaning":"..."}]}`) {
		t.Errorf("LoreSlangStatic does not extend the lore instruction:\n%s", static)
	}
	turns := []Turn{{Name: "Ann", Text: "quiz"}}
	user := LoreSlangUser([]string{"a"}, turns)
	plain := LoreUser([]string{"a"}, turns)
	body := plain[:strings.LastIndex(plain, "\nReturn ")]
	if !strings.HasPrefix(user, body) || !strings.HasSuffix(user, `as {"lore":[...],"slang":[...]}.`) {
		t.Errorf("LoreSlangUser:\n%s", user)
	}
}

func TestParseLoreSlangJSON(t *testing.T) {
	item := func(term, meaning string) string {
		return `{"term":` + strconv.Quote(term) + `,"meaning":` + strconv.Quote(meaning) + `}`
	}
	lore, slang, ok := ParseLoreSlangJSON("```json\n" + `{"lore":["x y"],"slang":[` + item("kvitka", "a flower pot") + `]}` + "\n```")
	if !ok || len(lore) != 1 || len(slang) != 1 || slang[0] != (SlangTerm{Term: "kvitka", Meaning: "a flower pot"}) {
		t.Fatalf("lore=%v slang=%v ok=%v", lore, slang, ok)
	}
	// No slang key is the plain lore answer.
	if lore, slang, ok := ParseLoreSlangJSON(`{"lore":[]}`); !ok || len(lore) != 0 || slang != nil {
		t.Errorf("no slang: %v %v %v", lore, slang, ok)
	}
	// A bad slang part costs the slang only.
	for _, bad := range []string{`"nope"`, `null`, `[1,2]`, `[{"term":5,"meaning":"a flower pot"}]`, `{}`} {
		lore, slang, ok := ParseLoreSlangJSON(`{"lore":["x y"],"slang":` + bad + `}`)
		if !ok || len(lore) != 1 || len(slang) != 0 {
			t.Errorf("slang %s: %v %v %v", bad, lore, slang, ok)
		}
	}
	// Length bounds drop the item; at most three are taken.
	long := strings.Repeat("x", 41)
	all := []string{
		item("x", "a good meaning"), item(long, "a good meaning"), item("ok1", "no"), item("ok2", strings.Repeat("y", 161)),
		item("t1", "meaning one"), item("t2", "meaning two"), item("t3", "meaning three"), item("t4", "meaning four"),
	}
	_, slang, ok = ParseLoreSlangJSON(`{"lore":[],"slang":[` + strings.Join(all, ",") + `]}`)
	if !ok || len(slang) != 3 || slang[0].Term != "t1" || slang[2].Term != "t3" {
		t.Errorf("bounds: %v %v", slang, ok)
	}
	// A bad lore part or another key is still no answer.
	for _, raw := range []string{`{"slang":[]}`, `{"lore":"x","slang":[]}`, `{"lore":[],"other":1}`, `{"lore":[],"slang":[],"x":1}`, `nonsense`} {
		if _, _, ok := ParseLoreSlangJSON(raw); ok {
			t.Errorf("%s parsed", raw)
		}
	}
}
