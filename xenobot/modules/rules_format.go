package modules

import (
	"regexp"
	"strings"

	tgmd2html "github.com/PaulSonOfLars/gotg_md2html"
)

var htmlTagPattern = regexp.MustCompile(`(?i)<\/?[a-z][^>]*>`)

// normalizeRulesForHTML returns the stored rules as the HTML to send, "" when they are blank. Every writer
// (/setrules, the menu's editor, a backup of this bot) stores the output of MD2HTMLV2, which is HTML with
// every literal <, > and & escaped, so the stored text is sent as it is: converting it from Markdown again
// would escape its entities a second time ("&amp;" shown to members) and read its literal * and _ as
// formatting.
//
// The one text no writer can have stored is a "<" outside a tag. A row that holds one and no tag at all is
// raw text written by hand or by another program, which Telegram would refuse as HTML, so it alone is still
// converted, as every row with no tag was before.
func normalizeRulesForHTML(rawRules string) string {
	if strings.TrimSpace(rawRules) == "" {
		return ""
	}
	if strings.Contains(rawRules, "<") && !htmlTagPattern.MatchString(rawRules) {
		return tgmd2html.MD2HTMLV2(rawRules)
	}
	return rawRules
}
