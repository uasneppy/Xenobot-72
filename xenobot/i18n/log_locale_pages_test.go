//go:build testtools

package i18n

// logLocalePages holds the rows of the log_ keys of the settings pages (see logLocaleShared).
var logLocalePages = map[string]int{
	"log_w_set":          12,
	"log_w_step":         12,
	"log_w_ping":         48,
	"log_l_modules":      10,
	"log_l_skipped":      12,
	"log_w_exported":     36,
	"log_w_imported":     36,
	"log_w_reset":        28,
	"log_w_all":          8,
	"log_w_copied":       52,
	"log_w_topic":        16,
	"log_w_ritual_topic": 24,
	"log_w_avoided":      24,
	"log_w_media":        20,
	"log_w_lore_items":   20,
}
