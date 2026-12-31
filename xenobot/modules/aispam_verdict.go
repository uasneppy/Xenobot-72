package modules

import (
	"cmp"

	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// What the AI spam filter thought of a message, in words (Phase 58): the kind of spam and how sure it was.
// They are stored with the record and shown to admins; the number is only in the process log.

// aispamVeryBar is the probability from which a verdict reads "very sure". Chosen by the author, not
// measured.
const aispamVeryBar = 0.97

// aispamCertainty puts a verdict's probability into words. bar is the one it was held to.
func aispamCertainty(probability, bar float64) string {
	switch {
	case probability < bar:
		return modrecords.CertaintyUnsure
	case probability >= aispamVeryBar:
		return modrecords.CertaintyVery
	}
	return modrecords.CertaintySure
}

// aispamCategoryOf is the kind of spam in a provider's answer, "" for none and for one nobody knows.
func aispamCategoryOf(choice string) string {
	switch choice {
	case modrecords.CategoryPromotion, modrecords.CategoryScam, modrecords.CategoryLinkSpam, modrecords.CategoryRepetition:
		return choice
	}
	return ""
}

var aispamKindKeys = map[string]string{
	modrecords.CategoryPromotion:  "spam_kind_promotion",
	modrecords.CategoryScam:       "spam_kind_scam",
	modrecords.CategoryLinkSpam:   "spam_kind_link_spam",
	modrecords.CategoryRepetition: "spam_kind_repetition",
	modrecords.CategoryPicture:    "spam_kind_picture",
	modrecords.CategoryHarassment: "abuse_kind_harassment",
	modrecords.CategoryThreat:     "abuse_kind_threat",
}

var aispamSureKeys = map[string]string{
	modrecords.CertaintyUnsure: "spam_sure_not",
	modrecords.CertaintySure:   "spam_sure",
	modrecords.CertaintyVery:   "spam_sure_very",
}

// aispamVerdictWords reads "scam, very sure"; "" for a record no model judged.
func aispamVerdictWords(tr *i18n.Translator, category, certainty string) string {
	sure, judged := aispamSureKeys[certainty]
	if !judged {
		return ""
	}
	return settingsText(tr, cmp.Or(aispamKindKeys[category], "spam_kind_other")) + ", " + settingsText(tr, sure)
}
