// Package imitation decides whether a member's names copy an administrator's. It imports the
// standard library, lookalike and namecanon only, holds no state and logs nothing.
package imitation

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/lookalike"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/namecanon"
)

// Person is the three profile names of a Telegram user.
type Person struct {
	First    string
	Last     string
	Username string
}

const (
	// minLetters is how many letters an administrator's one-word name needs before a copy of
	// it counts: two people called Alex are left alone.
	minLetters = 8
	// minUsername is the shortest administrator username a look-alike is judged against.
	minUsername = 5
)

// roleWords are the words that claim a position and name nobody: a copy of an administrator's
// name with one of them added is still a copy.
var roleWords = func() map[string]bool {
	words := map[string]bool{}
	for _, word := range strings.Fields(
		// en
		"admin admins administrator moderator mod support owner " +
			// uk, ru
			"адмін адміністратор адміністраторка модератор модераторка підтримка власник власниця " +
			"админ администратор поддержка владелец владелица " +
			// es, pt
			"administrador administradora moderador moderadora soporte dueño propietario propietaria " +
			"suporte dono dona proprietário proprietária " +
			// fr
			"administrateur administratrice modérateur modératrice soutien assistance propriétaire " +
			// hi
			"एडमिन व्यवस्थापक प्रशासक मॉडरेटर सपोर्ट सहायता मालिक स्वामी " +
			// id
			"pengurus pengelola dukungan pemilik") {
		words[fold(word)] = true
	}
	return words
}()

// overlay reports whether r is a combining mark written over a letter to disguise it. The
// vowel marks of scripts such as Devanagari are outside these blocks and are kept.
func overlay(r rune) bool {
	return r >= 0x0300 && r <= 0x036f || r >= 0x1ab0 && r <= 0x1aff ||
		r >= 0x1dc0 && r <= 0x1dff || r >= 0x20d0 && r <= 0x20ff
}

// fold reads one word: lower case, look-alike letters as one, and nothing but letters, marks
// and digits.
func fold(word string) string {
	return strings.Map(func(r rune) rune {
		// U+02BC, the Ukrainian apostrophe, is a letter to Unicode and punctuation here.
		if r == 0x02bc || overlay(r) || !unicode.IsLetter(r) && !unicode.IsMark(r) && !unicode.IsNumber(r) {
			return -1
		}
		return r
	}, lookalike.Fold(word).Text())
}

// words are the folded words of a person's full name, without the empty ones.
func words(p Person) []string {
	canon, ok := namecanon.Of(p.First, p.Last, "")
	if !ok {
		return nil
	}
	var out []string
	for _, word := range strings.Fields(canon.First + " " + canon.Last) {
		if folded := fold(word); folded != "" {
			out = append(out, folded)
		}
	}
	return out
}

func allRoleWords(list []string) bool {
	return !slices.ContainsFunc(list, func(word string) bool { return !roleWords[word] })
}

// nameCopies reports whether the member's full name is the administrator's, alone or with role
// words added.
func nameCopies(member, admin []string) bool {
	if len(member) == 0 || allRoleWords(admin) {
		return false
	}
	name := strings.Join(admin, "")
	letters := 0
	for _, r := range name {
		if unicode.IsLetter(r) {
			letters++
		}
	}
	if len(admin) < 2 && letters < minLetters {
		return false
	}
	if strings.Join(member, "") == name {
		return true
	}
	rest := slices.DeleteFunc(slices.Clone(member), func(word string) bool { return roleWords[word] })
	return len(rest) < len(member) && strings.Join(rest, "") == name
}

// handle is a username as it looks: characters that read alike are one.
func handle(username string) string {
	s := strings.ReplaceAll(strings.ToLower(username), "_", "")
	return strings.NewReplacer("rn", "m", "vv", "w", "0", "o", "1", "l", "i", "l", "5", "s").Replace(s)
}

func usernameCopies(member, admin string) bool {
	if member == "" || utf8.RuneCountInString(admin) < minUsername || strings.EqualFold(member, admin) {
		return false
	}
	return handle(member) == handle(admin)
}

// Imitates reports whether member copies the name or the username of one of admins. The caller
// leaves the member, bots and anonymous administrators out of admins.
func Imitates(member Person, admins []Person) bool {
	name := words(member)
	for _, admin := range admins {
		if usernameCopies(member.Username, admin.Username) || nameCopies(name, words(admin)) {
			return true
		}
	}
	return false
}

// Hash is a fingerprint of the administrators' names, whatever their order: 16 hex characters
// that change when an administrator is added, removed or renamed.
func Hash(admins []Person) string {
	parts := make([]string, 0, len(admins))
	for _, admin := range admins {
		var b strings.Builder
		for _, field := range []string{admin.First, admin.Last, admin.Username} {
			b.WriteString(strconv.Itoa(len(field)))
			b.WriteByte(':')
			b.WriteString(field)
		}
		parts = append(parts, b.String())
	}
	slices.Sort(parts)
	sum := sha256.Sum256([]byte(strings.Join(parts, "")))
	return hex.EncodeToString(sum[:8])
}
