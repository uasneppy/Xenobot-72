//go:build testtools

package i18n

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"unicode/utf8"
)

const settingsKeyPrefix = "settings_"

// settingsLimit is the UI-SPEC length ceiling of one settings string, counted in runes of
// the template: English against max, every other language against other.
type settingsLimit struct {
	max   int
	other int
}

// settingsLocaleLimits is the "Max EN" and "Max other" columns of the UI-SPEC "New locale
// keys" table, for the keys that exist so far. The test fails when it does not cover
// exactly the settings_ keys of the locale files, so a plan that adds a key adds its row.
var settingsLocaleLimits = map[string]settingsLimit{
	"settings_header_main":       {24, 34},
	"settings_header":            {36, 50},
	"settings_page_captcha":      {14, 18},
	"settings_choose":            {90, 126},
	"settings_btn_open_here":     {20, 28},
	"settings_btn_open_private":  {24, 32},
	"settings_main_hint":         {100, 140},
	"settings_main_owner":        {48, 68},
	"settings_btn_back":          {12, 16},
	"settings_btn_close":         {12, 16},
	"settings_captcha_time":      {36, 50},
	"settings_btn_minutes":       {10, 12},
	"settings_not_your_menu":     {110, 160},
	"settings_not_admin":         {90, 130},
	"settings_no_restrict":       {110, 160},
	"settings_check_failed":      {110, 160},
	"settings_min_value":         {50, 70},
	"settings_max_value":         {50, 70},
	"settings_cannot_open_alert": {60, 84},
	"settings_cannot_open":       {140, 196},
	"settings_closed":            {24, 34},
	"settings_start_not_admin":   {90, 126},
	"settings_start_invalid":     {110, 154},

	// Page and card strings (plan 09-05). settings_lockdown_reason is not here on
	// purpose: the reason line reuses lockdown_reason_line (D-29).
	"settings_page_staff":              {14, 18},
	"settings_page_lockdown":           {14, 18},
	"settings_page_antiflood":          {14, 18},
	"settings_state_linked":            {14, 20},
	"settings_state_not_linked":        {14, 20},
	"settings_state_staff_n":           {14, 20},
	"settings_state_lock_none":         {14, 20},
	"settings_state_lock_active":       {14, 20},
	"settings_state_lock_lifting":      {14, 20},
	"settings_state_limit":             {14, 20},
	"settings_state_off_plain":         {10, 14},
	"settings_btn_yes":                 {12, 16},
	"settings_btn_no":                  {12, 16},
	"settings_staff_linked_to":         {60, 84},
	"settings_staff_linked_hidden":     {40, 56},
	"settings_btn_staff_pick_n":        {24, 32},
	"settings_staff_pick_private_hint": {80, 112},
	"settings_staff_not_linked":        {60, 84},
	"settings_staff_link_hint":         {100, 140},
	"settings_staff_readonly":          {110, 154},
	"settings_staff_pick":              {60, 84},
	"settings_btn_link":                {28, 38},
	"settings_btn_unlink":              {28, 38},
	"settings_notice_linked":           {70, 98},
	"settings_notice_unlinked":         {70, 98},
	"settings_lockdown_none":           {80, 112},
	"settings_lockdown_triggers":       {80, 112},
	"settings_trigger_joins":           {70, 98},
	"settings_trigger_flood":           {70, 98},
	"settings_trigger_ai":              {76, 106},
	"settings_btn_trigger_joins":       {24, 32},
	"settings_btn_trigger_flood":       {24, 32},
	"settings_btn_trigger_ai":          {24, 32},
	"settings_lockdown_basic":          {100, 140},
	"settings_lockdown_unreadable":     {100, 140},
	"settings_captcha_status":          {24, 34},
	"settings_captcha_mode":            {40, 56},
	"settings_captcha_action":          {40, 56},
	"settings_captcha_fallback_note":   {110, 154},
	"settings_btn_captcha_toggle":      {24, 32},
	"settings_opt_math":                {10, 12},
	"settings_opt_text":                {10, 12},
	"settings_opt_turnstile":           {10, 12},
	"settings_opt_kick":                {10, 12},
	"settings_opt_ban":                 {10, 12},
	"settings_opt_mute":                {10, 12},
	"settings_opt_warn":                {10, 12},
	"settings_opt_tban":                {14, 18},
	"settings_opt_tmute":               {14, 18},
	"settings_antiflood_limit":         {36, 50},
	"settings_antiflood_rule":          {130, 182},
	"settings_antiflood_off":           {70, 98},
	"settings_antiflood_action":        {36, 50},
	"settings_antiflood_mute_endless":  {30, 44},
	"settings_antiflood_delete":        {40, 56},
	"settings_antiflood_action_note":   {110, 154},
	"settings_antiflood_now_on":        {100, 140},
	"settings_btn_antiflood_delete":    {36, 48},
	"settings_card_expired":            {80, 112},
	"settings_staff_no_group":          {120, 170},
	"settings_staff_pick_more":         {120, 170},

	// The shared duration screen and the timed action word (Phase 26, plan 26-03).
	"settings_opt_timed":            {24, 30},
	"settings_duration_intro_tmute": {120, 170},
	"settings_duration_intro_tban":  {120, 170},
	"settings_duration_hint":        {100, 140},

	// The Warnings page's warn expiry: its line, its full-width button and the expiry screen (Phase 26, plan 26-07).
	"settings_warns_expiry_line": {30, 50},
	"settings_btn_warns_expiry":  {24, 30},

	// The Escalation page (Phase 26, plan 26-10). The page name, the Add and Remove cells and the toggle are binding
	// at the rendered ceilings of TestSettingsLabelLengths.
	"settings_page_esc":             {14, 18},
	"settings_state_esc_steps":      {15, 17},
	"settings_esc_group_note":       {141, 158},
	"settings_esc_intro":            {231, 269},
	"settings_esc_state":            {32, 31},
	"settings_esc_step_line":        {19, 19},
	"settings_esc_step_line_last":   {29, 34},
	"settings_esc_no_steps":         {58, 89},
	"settings_esc_forget_line":      {62, 72},
	"settings_esc_hint":             {119, 149},
	"settings_btn_esc_toggle":       {25, 24},
	"settings_btn_esc_add":          {14, 20},
	"settings_btn_esc_remove":       {17, 24},
	"settings_esc_step_intro":       {87, 123},
	"settings_esc_example_added":    {126, 154},
	"settings_esc_refuse_last_step": {85, 109},
	"settings_esc_stale":            {110, 113},
	"settings_warns_expiry_intro":   {90, 130},
	"settings_warns_expiry_hint":    {180, 240},

	// The settings hub and the owner gate (plan 10-02). The ceilings are the UI-SPEC "New
	// locale keys" columns; the alert and reply rows are held lower than Telegram's 200 so a
	// long translation still fits.
	"settings_page_groups":       {14, 18},
	"settings_page_access":       {14, 18},
	"settings_btn_groups":        {12, 18},
	"settings_main_state_line":   {60, 84},
	"settings_state_access_on":   {20, 28},
	"settings_state_access_off":  {20, 28},
	"settings_list_intro":        {80, 112},
	"settings_list_hint":         {200, 280},
	"settings_list_empty":        {140, 200},
	"settings_access_status":     {50, 70},
	"settings_access_on_desc":    {100, 140},
	"settings_access_off_desc":   {130, 182},
	"settings_btn_access_toggle": {36, 40},
	"settings_access_confirm":    {240, 336},
	"settings_gate_owner_only":   {120, 160},
	"settings_access_owner_only": {120, 160},
	"settings_pick_unavailable":  {120, 160},
	"settings_refuse_owner_only": {70, 98},
	"settings_start_owner_only":  {70, 98},

	// The /help entry (plan 09-13, widened by plan 10-02).
	"settings_help_msg": {1500, 1820},

	// The message editor (plan 11-01). The ceilings are the UI-SPEC "New locale keys" columns.
	"settings_page_welcome":                {12, 18},
	"settings_page_goodbye":                {12, 18},
	"settings_page_rules":                  {12, 18},
	"settings_btn_edit_set_text":           {18, 20},
	"settings_state_set":                   {10, 14},
	"settings_state_not_set":               {12, 18},
	"settings_state_default":               {12, 18},
	"settings_edit_line_text":              {40, 56},
	"settings_edit_line_media":             {40, 56},
	"settings_edit_line_buttons":           {40, 56},
	"settings_edit_state_text_len":         {30, 42},
	"settings_edit_state_buttons_n":        {30, 42},
	"settings_edit_media_photo":            {14, 20},
	"settings_edit_media_video":            {14, 20},
	"settings_edit_media_file":             {16, 24},
	"settings_edit_media_sticker":          {14, 20},
	"settings_edit_media_audio":            {14, 20},
	"settings_edit_media_voice":            {14, 20},
	"settings_edit_media_video_note":       {16, 24},
	"settings_edit_note_no_caption":        {90, 126},
	"settings_edit_hint_greeting":          {170, 240},
	"settings_edit_hint_rules":             {140, 196},
	"settings_edit_clean_hint_welcome":     {150, 210},
	"settings_edit_clean_hint_goodbye":     {150, 210},
	"settings_edit_line_welcome":           {20, 28},
	"settings_edit_line_goodbye":           {20, 28},
	"settings_edit_line_clean_welcome":     {28, 40},
	"settings_edit_line_clean_goodbye":     {28, 40},
	"settings_btn_edit_set_media":          {18, 20},
	"settings_btn_edit_set_buttons":        {18, 20},
	"settings_btn_edit_remove_text":        {18, 20},
	"settings_btn_edit_remove_media":       {18, 20},
	"settings_btn_edit_remove_buttons":     {18, 20},
	"settings_btn_edit_preview_text":       {18, 20},
	"settings_btn_edit_preview_media":      {18, 20},
	"settings_btn_edit_preview_buttons":    {18, 20},
	"settings_btn_edit_full_preview":       {18, 20},
	"settings_btn_edit_cancel":             {12, 20},
	"settings_edit_wait_text":              {420, 590},
	"settings_edit_wait_text_rules":        {240, 340},
	"settings_edit_wait_media":             {230, 320},
	"settings_edit_wait_buttons":           {340, 480},
	"settings_edit_wait_footer":            {110, 154},
	"settings_edit_replaced_note":          {80, 112},
	"settings_edit_removed_text_default":   {70, 98},
	"settings_edit_removed_text_rules":     {50, 70},
	"settings_edit_removed_media":          {40, 56},
	"settings_edit_removed_buttons":        {40, 56},
	"settings_edit_nothing_to_remove":      {60, 84},
	"settings_edit_wait_stopped":           {60, 84},
	"settings_edit_cancelled":              {50, 70},
	"settings_edit_cancel_nothing":         {50, 70},
	"settings_edit_group_note":             {110, 154},
	"settings_edit_prompt_closed":          {40, 56},
	"settings_edit_unavailable":            {120, 160},
	"settings_edit_prompt_stale":           {120, 160},
	"settings_edit_wait_expired":           {120, 160},
	"settings_edit_saved_text":             {40, 56},
	"settings_edit_still_waiting":          {70, 98},
	"settings_edit_saved_media":            {40, 56},
	"settings_edit_saved_buttons":          {40, 56},
	"settings_edit_album_cut":              {80, 112},
	"settings_edit_caption_ignored":        {90, 126},
	"settings_edit_nothing_to_preview":     {120, 160},
	"settings_edit_preview_sent":           {120, 160},
	"settings_edit_preview_need_start":     {120, 160},
	"settings_edit_preview_failed":         {120, 160},
	"settings_edit_refuse_need_text":       {60, 84},
	"settings_edit_refuse_need_media":      {130, 182},
	"settings_edit_refuse_too_long_filled": {150, 210},
	"settings_edit_refuse_media_text_long": {170, 238},
	"settings_edit_refuse_buttons_syntax":  {160, 224},
	"settings_edit_refuse_button_url":      {110, 154},
	"settings_edit_refuse_buttons_limit":   {120, 168},
	"settings_edit_refuse_text_buttons":    {150, 210},
	"settings_edit_refuse_access_lost":     {140, 196},
	"settings_edit_refuse_slash":           {130, 182},
	"settings_edit_preview_header":         {90, 126},
	"settings_edit_preview_header_rules":   {50, 70},
	"settings_edit_preview_buttons_body":   {40, 56},
	"settings_edit_wait_ended_note":        {120, 168},
	"settings_edit_part_text":              {14, 20},
	"settings_edit_part_media":             {14, 20},
	"settings_edit_part_buttons":           {14, 20},
	"settings_no_change_info":              {120, 160},

	// Phase 12 (plan 12-05). The five switch rows count the template as written, with {state}
	// as 7 characters, so a correct 18-character name still fits; the binding ceiling is the
	// rendered 20 of TestSettingsLabelLengths, where {state} is the one-code-point icon.
	"settings_btn_edit_switch_welcome":      {26, 26},
	"settings_btn_edit_switch_goodbye":      {26, 26},
	"settings_btn_edit_switch_clean":        {26, 26},
	"settings_btn_edit_switch_below":        {26, 26},
	"settings_btn_edit_switch_once":         {26, 26},
	"settings_edit_line_below":              {40, 56},
	"settings_edit_line_once":               {40, 56},
	"settings_edit_hint_once":               {160, 224},
	"settings_edit_hint_below_file":         {140, 196},
	"settings_edit_media_animation":         {14, 20},
	"settings_edit_refuse_media_rules_long": {170, 238},
	"settings_edit_below_unavailable":       {100, 140},
	"settings_edit_refuse_text_rules_long":  {120, 168},

	// Phase 13 (plan 13-04), the Member requirements page. The seven cell rows count the
	// template as written, with {state} as 7 characters, so a correct 18-character name still
	// fits; the binding ceiling is the rendered 20 of TestSettingsLabelLengths, where {state}
	// is the one-code-point icon.
	"settings_page_mreq":              {14, 18},
	"settings_state_mreq_on":          {14, 20},
	"settings_mreq_intro":             {110, 154},
	"settings_mreq_all_off":           {60, 84},
	"settings_mreq_line":              {20, 28},
	"settings_mreq_rule_lastname":     {28, 40},
	"settings_mreq_rule_username":     {28, 40},
	"settings_mreq_rule_russian":      {28, 40},
	"settings_mreq_rule_arabic":       {28, 40},
	"settings_mreq_rule_chinese":      {28, 40},
	"settings_mreq_rule_admin":        {28, 40},
	"settings_mreq_line_join":         {40, 56},
	"settings_mreq_line_delete":       {40, 56},
	"settings_mreq_hint_letters":      {280, 392},
	"settings_mreq_hint_blank":        {100, 140},
	"settings_mreq_hint_join":         {240, 336},
	"settings_mreq_hint_delete":       {130, 182},
	"settings_mreq_hint_mute":         {220, 308},
	"settings_btn_mreq_lastname":      {26, 26},
	"settings_btn_mreq_username":      {26, 26},
	"settings_btn_mreq_russian":       {26, 26},
	"settings_btn_mreq_arabic":        {26, 26},
	"settings_btn_mreq_chinese":       {26, 26},
	"settings_btn_mreq_admin":         {26, 26},
	"settings_btn_mreq_switch_join":   {26, 26},
	"settings_btn_mreq_switch_delete": {26, 26},
	"settings_mreq_desc_lastname":     {70, 98},
	"settings_mreq_desc_username":     {70, 98},
	"settings_mreq_desc_russian":      {170, 238},
	"settings_mreq_desc_arabic":       {170, 238},
	"settings_mreq_desc_chinese":      {170, 238},
	"settings_mreq_desc_admin":        {170, 238},
	"settings_mreq_hint_admin":        {150, 210},
	"settings_mreq_now":               {40, 56},
	"settings_mreq_choose_hint":       {100, 140},
	"settings_mreq_actions_hint":      {190, 266},
	"settings_mreq_confirm":           {40, 56},
	"settings_mreq_confirm_kick":      {170, 238},
	"settings_mreq_confirm_ban":       {170, 238},
	"settings_mreq_confirm_mute":      {180, 252},

	// Phase 14 (plan 14-02), the photo and channel rules. The two cell rows count the template
	// as written; the binding ceiling is the rendered 20 of TestSettingsLabelLengths. The
	// three here rows with {rule} are line templates, a translated rule name is spliced in.
	"settings_mreq_rule_photo":    {32, 44},
	"settings_mreq_rule_channel":  {32, 44},
	"settings_btn_mreq_photo":     {26, 26},
	"settings_btn_mreq_channel":   {26, 26},
	"settings_mreq_desc_photo":    {200, 280},
	"settings_mreq_desc_channel":  {160, 224},
	"settings_mreq_hint_photo":    {140, 196},
	"settings_mreq_hint_lookup":   {170, 238},
	"settings_mreq_here_basic":    {110, 154},
	"settings_mreq_here_nolink":   {90, 126},
	"settings_mreq_here_notadmin": {100, 140},
	"settings_mreq_here_unknown":  {90, 126},

	// Phase 15 (plan 15-03), the AI spam-name rule (rows 1 to 8 of the UI-SPEC "New settings_
	// keys" table, 255 rows in all). The cell row counts the template as written; the binding
	// ceiling is the rendered 20 of TestSettingsLabelLengths. The here row is also an alert.
	"settings_mreq_rule_ai":         {32, 44},
	"settings_btn_mreq_ai":          {26, 26},
	"settings_mreq_desc_ai":         {280, 392},
	"settings_mreq_hint_ai":         {190, 266},
	"settings_mreq_here_ai":         {90, 126},
	"settings_mreq_confirm_ai_kick": {216, 302},
	"settings_mreq_confirm_ai_ban":  {206, 288},
	"settings_mreq_confirm_ai_mute": {226, 316},

	// Phase 18 (plan 18-01), the Warnings page (rows 1, 7, 10 and 13 of the UI-SPEC "New settings_
	// keys" table). The page name is a grid cell whose binding ceiling is the rendered 20 of
	// TestSettingsLabelLengths.
	"settings_page_warns":  {18, 18},
	"settings_state_warns": {35, 40},
	"settings_warns_limit": {30, 35},
	"settings_warns_hint":  {85, 110},

	// Phase 18 (plan 18-02), the Switches, Language, Log channel and Anonymous admins pages (rows 2
	// to 6, 8, 9, 11, 12 and 14 to 30 of the same table). The page names, the log category names
	// and the lock names below are read through table fields, so make check-translations cannot
	// see them: this table and TestSettingsLabelLengths are their guard.
	"settings_page_switches":         {18, 18},
	"settings_page_lang":             {18, 18},
	"settings_page_log":              {18, 18},
	"settings_page_anon":             {18, 18},
	"settings_page_locks":            {18, 18},
	"settings_state_sw_on":           {15, 15},
	"settings_state_locks_on":        {20, 25},
	"settings_warns_action":          {45, 55},
	"settings_warns_action_inert":    {85, 105},
	"settings_btn_sw_reports":        {20, 30},
	"settings_btn_sw_approve":        {35, 35},
	"settings_sw_ping":               {100, 130},
	"settings_sw_ai_off":             {60, 70},
	"settings_sw_ai_unavailable":     {95, 120},
	"settings_page_aispam":           {12, 18},
	"settings_btn_sw_aipage":         {30, 35},
	"settings_as_line_pictures":      {40, 50},
	"settings_btn_as_pictures":       {35, 40},
	"settings_as_line_voice":         {40, 50},
	"settings_btn_as_voice":          {35, 40},
	"settings_as_voice_text":         {220, 260},
	"settings_as_no_voice_key":       {110, 130},
	"settings_sw_ai_practice":        {95, 120},
	"settings_as_line_mode":          {15, 20},
	"settings_btn_as_mode_off":       {5, 11},
	"settings_btn_as_mode_practice":  {12, 16},
	"settings_btn_as_mode_on":        {5, 12},
	"settings_as_line_improve":       {45, 55},
	"settings_btn_as_improve":        {25, 35},
	"settings_as_line_learn":         {45, 55},
	"settings_btn_as_learn":          {25, 35},
	"settings_as_learn_text":         {290, 340},
	"settings_as_checked_title":      {25, 35},
	"settings_btn_as_checked":        {25, 35},
	"settings_btn_as_review":         {25, 35},
	"settings_page_as_review":        {14, 20},
	"settings_as_review_hint":        {75, 90},
	"settings_as_review_empty":       {45, 55},
	"settings_as_improve_text":       {300, 340},
	"settings_btn_as_abuse":          {25, 35},
	"settings_as_line_abuse":         {25, 35},
	"settings_as_abuse_text":         {250, 280},
	"settings_as_abuse_needs":        {110, 130},
	"settings_as_line_week":          {105, 130},
	"settings_as_replied":            {100, 120},
	"settings_as_practice_no_log":    {100, 125},
	"settings_as_doubt_no_log":       {120, 145},
	"settings_as_operator_log":       {145, 175},
	"settings_as_practice_needs_log": {85, 105},
	"settings_as_hint":               {340, 400},
	"settings_as_no_provider":        {100, 130},
	"settings_as_group_note":         {60, 80},
	// The Protection page and its line on Main.
	"settings_page_protection":    {15, 15},
	"settings_state_prot_on":      {20, 25},
	"settings_state_prot_problem": {30, 35},
	"settings_prot_group_note":    {60, 70},
	"settings_prot_broken":        {35, 40},
	"settings_prot_no_admin":      {155, 195},
	"settings_prot_no_delete":     {105, 130},
	"settings_prot_no_restrict":   {105, 135},
	"settings_prot_no_invite":     {85, 115},
	"settings_prot_basic":         {140, 165},
	"settings_prot_unknown":       {80, 85},
	"settings_prot_ai_cannot":     {150, 180},
	"settings_prot_ai_paused":     {100, 120},
	"settings_prot_practice":      {160, 190},
	"settings_prot_captcha_web":   {145, 175},
	"settings_prot_no_redis":      {125, 150},
	"settings_prot_log_refused":   {105, 120},
	"settings_prot_autoapprove":   {35, 45},
	"settings_prot_repeat":        {20, 20},
	"settings_prot_newcomers":     {20, 20},
	"settings_prot_ai":            {15, 20},
	"settings_prot_disguised":     {20, 20},
	"settings_prot_telegram":      {30, 30},
	"settings_prot_slow":          {100, 115},
	"settings_prot_open_write":    {115, 125},
	"settings_btn_prot_set":       {35, 35},
	"settings_prot_set_ask":       {60, 70},
	"settings_prot_set_captcha":   {70, 80},
	"settings_prot_set_flood":     {65, 75},
	"settings_prot_set_repeat":    {45, 50},
	"settings_prot_set_links":     {30, 50},
	"settings_prot_set_forwards":  {45, 60},
	"settings_prot_set_disguised": {70, 90},
	"settings_prot_set_keep":      {140, 155},
	"settings_prot_set_none":      {55, 50},
	"settings_prot_set_done":      {25, 25},
	"settings_prot_set_failed":    {45, 55},
	// Phase 54: the Newcomers page and its row on the Requirements page.
	"settings_btn_mreq_newcomers": {20, 25},
	"settings_btn_nc_ai":          {35, 40},
	"settings_btn_nc_reaction":    {30, 35},
	"settings_btn_nc_repeat":      {30, 30},
	"settings_nc_ai":              {280, 300},
	"settings_nc_ai_unavailable":  {80, 100},
	"settings_page_adminguard":    {30, 30},
	"settings_ag_group_note":      {60, 70},
	"settings_ag_intro":           {220, 260},
	"settings_ag_limits":          {230, 260},
	"settings_ag_paused":          {50, 60},
	"settings_ag_paused_count":    {70, 80},
	"settings_ag_more":            {30, 30},
	"settings_ag_unpaused":        {60, 70},
	"settings_ag_already":         {50, 50},
	"settings_btn_ag":             {30, 40},
	"settings_btn_ag_unpause":     {20, 20},
	"settings_nc_existing":        {220, 250},
	"settings_nc_group_note":      {70, 70},
	"settings_nc_intro":           {160, 170},
	"settings_nc_reaction":        {230, 240},
	"settings_nc_no_restrict":     {170, 190},
	"settings_nc_repeat":          {460, 500},
	"settings_nc_repeat_advice":   {140, 160},
	"settings_nc_repeat_delete":   {15, 15},
	"settings_nc_repeat_mute":     {25, 25},
	"settings_nc_repeat_off":      {15, 15},
	"settings_nc_rule_forwards":   {20, 20},
	"settings_nc_rule_links":      {15, 15},
	"settings_nc_rule_media":      {15, 20},
	"settings_nc_rule_mentions":   {15, 20},
	"settings_nc_stored":          {150, 170},
	"settings_nc_who":             {280, 300},
	"settings_page_newcomers":     {15, 25},
	"settings_lang_current":       {35, 45},
	"settings_lang_hint":          {130, 165},
	"settings_log_status":         {35, 45},
	"settings_log_hint":           {110, 140},
	"settings_log_cat_settings":   {18, 18},
	"settings_log_cat_admin":      {18, 18},
	"settings_log_cat_user":       {18, 18},
	"settings_log_cat_reports":    {18, 18},
	"settings_log_cat_automated":  {18, 18},
	"settings_log_cat_chat":       {18, 18},
	"settings_log_cat_names":      {18, 18},
	"settings_log_cat_messages":   {18, 18},
	"settings_log_texts_note":     {310, 340},
	"settings_anon_hint":          {90, 110},
	"settings_btn_anon_toggle":    {30, 35},

	// Phase 18 (plan 18-02), the Locks page (rows 31 to 55): the intro, the two state words and
	// the 22 lock names, each name read through the table field NameKey and so a grid cell whose
	// binding ceiling is the rendered 20 of TestSettingsLabelLengths.
	"settings_locks_intro":      {145, 185},
	"settings_locks_state_on":   {15, 15},
	"settings_locks_state_off":  {15, 20},
	"settings_lock_sticker":     {18, 18},
	"settings_lock_gif":         {18, 18},
	"settings_lock_photo":       {18, 18},
	"settings_lock_video":       {18, 18},
	"settings_lock_videonote":   {18, 18},
	"settings_lock_voice":       {18, 18},
	"settings_lock_audio":       {18, 18},
	"settings_lock_document":    {18, 18},
	"settings_lock_contact":     {18, 18},
	"settings_lock_location":    {18, 18},
	"settings_lock_game":        {18, 18},
	"settings_lock_url":         {18, 18},
	"settings_lock_programs":    {14, 18},
	"settings_lock_forward":     {18, 18},
	"settings_lock_rtl":         {18, 18},
	"settings_lock_anonchannel": {18, 18},
	"settings_lock_bots":        {18, 18},
	"settings_lock_messages":    {18, 18},
	"settings_lock_comments":    {18, 18},
	"settings_lock_media":       {18, 18},
	"settings_lock_other":       {18, 18},
	"settings_lock_previews":    {18, 18},
	"settings_lock_all":         {18, 18},

	// Phase 16 (plan 16-07), the Deletion page: the Main cell's name and state word. The page
	// name is a grid cell whose binding ceiling is the rendered 20 of TestSettingsLabelLengths.
	"settings_page_del":     {14, 18},
	"settings_state_del_on": {14, 20},

	// Phase 16 (plan 16-07), the Deletion page (rows 3 to 57 of the UI-SPEC "New settings_ keys"
	// table, 312 rows in all with the two above). A name row counts the template, which has no
	// placeholder, so its binding ceiling is the rendered cell of 20 in TestSettingsLabelLengths.
	"settings_del_intro":             {125, 176},
	"settings_del_sec_service":       {18, 18},
	"settings_del_sec_bot":           {18, 18},
	"settings_del_list_svc":          {125, 176},
	"settings_del_list_bot":          {65, 92},
	"settings_del_hint_time":         {85, 120},
	"settings_del_hint_cleanservice": {75, 106},
	"settings_del_hint_punish_auto":  {120, 168},
	"settings_del_no_right":          {135, 190},
	"settings_del_right_unknown":     {90, 126},
	"settings_del_state_keep":        {10, 12},
	"settings_del_state_now":         {11, 13},
	"settings_del_state_after":       {20, 28},
	"settings_del_delay_10s":         {6, 10},
	"settings_del_delay_1m":          {6, 10},
	"settings_del_delay_10m":         {6, 10},
	"settings_del_delay_1h":          {6, 10},
	"settings_del_delay_6h":          {6, 10},
	"settings_del_delay_24h":         {6, 10},
	"settings_del_delay_custom":      {10, 12},
	"settings_del_currently":         {25, 36},
	"settings_del_svc_joined":        {18, 18},
	"settings_del_svc_left":          {18, 18},
	"settings_del_svc_photo":         {18, 18},
	"settings_del_svc_title":         {18, 18},
	"settings_del_svc_pinned":        {18, 18},
	"settings_del_svc_video":         {18, 18},
	"settings_del_svc_forum":         {18, 18},
	"settings_del_svc_boost":         {18, 18},
	"settings_del_svc_timer":         {18, 18},
	"settings_del_svc_background":    {18, 18},
	"settings_del_svc_gifts":         {18, 18},
	"settings_del_svc_other":         {18, 18},
	"settings_del_desc_joined":       {70, 98},
	"settings_del_desc_left":         {70, 98},
	"settings_del_desc_photo":        {65, 92},
	"settings_del_desc_title":        {50, 70},
	"settings_del_desc_pinned":       {85, 120},
	"settings_del_desc_video":        {85, 120},
	"settings_del_desc_forum":        {115, 162},
	"settings_del_desc_boost":        {50, 70},
	"settings_del_desc_timer":        {75, 106},
	"settings_del_desc_background":   {60, 84},
	"settings_del_desc_gifts":        {45, 64},
	"settings_del_desc_other":        {150, 210},
	"settings_del_bot_welcome":       {18, 18},
	"settings_del_bot_goodbye":       {18, 18},
	"settings_del_bot_rules":         {18, 18},
	"settings_del_bot_auto":          {18, 18},
	"settings_del_bot_manual":        {18, 18},
	"settings_del_desc_welcome":      {55, 78},
	"settings_del_desc_goodbye":      {55, 78},
	"settings_del_desc_rules":        {95, 134},
	"settings_del_desc_auto":         {110, 154},
	"settings_del_desc_manual":       {105, 148},
	"settings_del_sec_member":        {18, 18},
	"settings_del_list_mem":          {75, 105},
	"settings_del_mem_commands":      {18, 18},
	"settings_del_mem_edited":        {18, 18},
	"settings_del_mem_self":          {18, 18},
	"settings_del_desc_commands":     {120, 170},
	"settings_del_desc_edited":       {130, 185},
	"settings_del_desc_self":         {150, 210},
	"settings_del_hint_commands":     {75, 105},
	"settings_del_hint_edited":       {150, 210},
	"settings_del_hint_self":         {175, 245},
	"settings_del_hint_grace":        {85, 120},
	"settings_del_state_on":          {6, 12},
	"settings_del_state_grace":       {20, 28},
	"settings_del_delay_30s":         {6, 10},
	"settings_del_delay_5m":          {6, 10},
	"settings_del_delay_15m":         {6, 10},
	"settings_del_confirm_self":      {220, 310},

	// Phase 19 (plan 19-02), the list pages' group-menu strings (UI-SPEC rows 1 and 2).
	"settings_state_private_only": {16, 20},
	"settings_entries_group_note": {140, 200},

	// Phase 19 (plan 19-03, task 1), the Blacklist page (UI-SPEC rows 15 to 20 and 27).
	"settings_page_blacklist":  {18, 18},
	"settings_bl_intro":        {280, 320},
	"settings_bl_catch_line":   {130, 180},
	"settings_btn_bl_catch":    {34, 40},
	"settings_bl_count":        {16, 24},
	"settings_bl_empty":        {110, 170},
	"settings_bl_action_line":  {30, 40},
	"settings_bl_action_mixed": {12, 16},
	"settings_bl_opt_none":     {15, 15},

	// Phase 19 (plan 19-03, task 2), the delete card and its notices (UI-SPEC rows 3, 32 and 33).
	"settings_entries_already_removed": {70, 110},
	"settings_bl_delete_ask":           {120, 180},
	"settings_bl_removed":              {64, 100},

	// Phase 19 (plan 19-03, task 3), the Blacklist action screen (UI-SPEC rows 21 to 26 and 29).
	"settings_bl_action_count":      {14, 16},
	"settings_bl_action_intro":      {70, 110},
	"settings_bl_action_mixed_hint": {90, 140},
	"settings_bl_action_hint":       {140, 200},
	"settings_bl_action_inert":      {56, 90},
	"settings_bl_action_no_words":   {90, 140},
	"settings_btn_bl_action":        {20, 20},

	// Phase 19 (plan 19-04, task 1), the Blacklist typed add: the unavailable alert, the Add button, the prompt and the
	// saved-notice count lines (UI-SPEC rows 4, 28, 30, 31 and 34 to 38).
	"settings_entries_add_unavailable": {90, 150},
	"settings_btn_bl_add":              {20, 20},
	"settings_bl_wait":                 {340, 420},
	"settings_bl_wait_rules":           {160, 230},
	"settings_bl_saved_added":          {16, 28},
	"settings_bl_saved_already":        {32, 50},
	"settings_bl_saved_too_long":       {48, 70},
	"settings_bl_saved_too_broad":      {60, 90},
	"settings_bl_saved_failed":         {34, 54},

	// Phase 19 (plan 19-04, task 2), the door's list replies: the wait-ended note, the five part words and the refusal's
	// first line (UI-SPEC rows 5 to 10 and 39).
	"settings_entries_wait_ended_note": {100, 160},
	"settings_entries_part_words":      {16, 24},
	"settings_entries_part_keyword":    {16, 24},
	"settings_entries_part_reply":      {16, 24},
	"settings_entries_part_name":       {16, 24},
	"settings_entries_part_content":    {16, 24},
	"settings_bl_refuse_none":          {48, 80},

	// Phase 19 (plan 19-06), the two-step add's step line, the closed step-1 prompt, the step-2 content limits
	// and the blank-entry refusal (UI-SPEC rows 11 to 14).
	"settings_entries_step":                {24, 32},
	"settings_entries_step_done":           {60, 90},
	"settings_entries_refuse_blank":        {64, 100},
	"settings_entries_wait_content_limits": {76, 110},

	// Phase 19 (plan 19-07, task 1), the Filters page: its name, list page, Add button, both prompts and the saved
	// notice (UI-SPEC rows 40 to 48 and 53).
	"settings_page_filters":           {18, 18},
	"settings_flt_intro":              {150, 220},
	"settings_flt_count":              {28, 40},
	"settings_flt_empty":              {40, 64},
	"settings_btn_flt_add":            {20, 20},
	"settings_flt_wait_keyword":       {190, 280},
	"settings_flt_wait_keyword_rules": {150, 220},
	"settings_flt_keyword_line":       {40, 50},
	"settings_flt_wait_reply":         {300, 420},
	"settings_flt_saved":              {96, 150},

	// Phase 19 (plan 19-07, task 2), the Filters page's refusals, delete card and removed notice (UI-SPEC rows 49 to 52).
	"settings_flt_refuse_exists": {120, 180},
	"settings_flt_refuse_cap":    {100, 150},
	"settings_flt_delete_ask":    {150, 220},
	"settings_flt_removed":       {64, 100},

	// Phase 19 (plan 19-09, task 1), the Notes page: its name, list page, admin tag, Add button, both prompts and the
	// saved notice (UI-SPEC rows 54 to 63 and 67).
	"settings_page_notes":            {18, 18},
	"settings_notes_intro":           {110, 170},
	"settings_notes_count":           {16, 24},
	"settings_notes_empty":           {40, 64},
	"settings_notes_admin_tag":       {16, 22},
	"settings_btn_notes_add":         {20, 20},
	"settings_notes_wait_name":       {170, 250},
	"settings_notes_wait_name_rules": {80, 120},
	"settings_notes_name_line":       {32, 44},
	"settings_notes_wait_content":    {390, 540},
	"settings_notes_saved":           {100, 160},

	// Phase 19 (plan 19-09, task 2), the Notes page's refusal, delete card and removed notice (UI-SPEC rows 64 to 66).
	"settings_notes_refuse_exists": {120, 180},
	"settings_notes_delete_ask":    {100, 160},
	"settings_notes_removed":       {56, 90},

	// The Blocked sources page of a Staff Group's forward blocklist (quick task 261113-tjj, plan 3): its name, list page,
	// count, Add button, prompt, delete card, notices and the part word of the typed add.
	"settings_page_fwdblock":       {18, 18},
	"settings_fwd_intro":           {230, 330},
	"settings_fwd_count":           {28, 38},
	"settings_fwd_empty":           {90, 140},
	"settings_fwd_delete_ask":      {120, 180},
	"settings_fwd_removed":         {64, 100},
	"settings_btn_fwd_add":         {20, 20},
	"settings_fwd_wait":            {150, 220},
	"settings_fwd_wait_rules":      {160, 240},
	"settings_fwd_action_hint":     {150, 220},
	"settings_fwd_saved":           {90, 140},
	"settings_fwd_refuse_one":      {80, 120},
	"settings_entries_part_source": {16, 24},

	// The Reactions page (plan of 2026-11-18, Part 2): its name, list page, count, Add button, prompt, refusals,
	// delete card, notices and the part word of the typed add.
	"settings_page_reactions":        {18, 18},
	"settings_rct_intro":             {140, 200},
	"settings_rct_count":             {28, 38},
	"settings_rct_empty":             {40, 64},
	"settings_btn_rct_add":           {20, 20},
	"settings_rct_wait":              {170, 250},
	"settings_rct_wait_rules":        {110, 160},
	"settings_rct_refuse_two":        {100, 150},
	"settings_rct_refuse_long":       {80, 120},
	"settings_rct_refuse_emoji":      {100, 150},
	"settings_rct_refuse_exists":     {110, 170},
	"settings_rct_refuse_cap":        {90, 130},
	"settings_rct_delete_ask":        {110, 170},
	"settings_rct_removed":           {56, 90},
	"settings_rct_saved":             {90, 140},
	"settings_entries_part_reaction": {16, 24},
	// Trusted links: the page, its row on the Newcomers page, the add and the delete.
	"settings_page_trusted":         {21, 32},
	"settings_btn_nc_trusted":       {23, 34},
	"settings_tlk_intro":            {164, 191},
	"settings_tlk_count":            {29, 40},
	"settings_tlk_empty":            {31, 45},
	"settings_btn_tlk_add":          {13, 23},
	"settings_tlk_wait":             {51, 63},
	"settings_tlk_wait_rules":       {143, 159},
	"settings_tlk_refuse_one":       {45, 53},
	"settings_tlk_refuse_bad":       {121, 143},
	"settings_tlk_refuse_exists":    {52, 56},
	"settings_tlk_refuse_cap":       {56, 70},
	"settings_tlk_saved":            {22, 32},
	"settings_tlk_delete_ask":       {43, 60},
	"settings_tlk_removed":          {24, 30},
	"settings_entries_part_trusted": {24, 34},

	// The Conversations page (Phase 20): its name, body lines, buttons, the card and the data notice.
	"settings_page_chat":              {14, 18},
	"settings_state_chat_on":          {24, 34},
	"settings_chat_intro":             {220, 300},
	"settings_chat_status":            {30, 40},
	"settings_chat_provider_line":     {40, 50},
	"settings_chat_audience_line":     {60, 80},
	"settings_chat_audience_everyone": {28, 40},
	"settings_chat_audience_admins":   {28, 40},
	// The Access & trust sub-page (Phase 43) and the Conversations page's row and line for it.
	"settings_chat_audience_admins_only": {28, 40},
	"settings_chat_audience_owner_only":  {28, 40},
	"settings_chat_trust_line":           {60, 80},
	"settings_chat_trust_admins":         {28, 40},
	"settings_chat_trust_owner":          {28, 40},
	"settings_btn_chat_authority":        {24, 30},
	"settings_page_chat_authority":       {14, 18},
	"settings_chat_auth_intro":           {140, 200},
	"settings_chat_auth_hint":            {160, 200},
	"settings_chat_search_line":          {40, 50},
	"settings_btn_chat_search":           {30, 40},
	"settings_btn_chat_search_na":        {24, 30},
	"settings_chat_search_unavailable":   {70, 90},
	"settings_chat_search_confirm":       {70, 90},
	"settings_chat_search_notice":        {260, 320},
	"settings_chat_usage_f_websearch":    {30, 36},
	// The Usage screen (Phase 55).
	"settings_btn_chat_usage":             {18, 20},
	"settings_page_chat_usage":            {14, 18},
	"settings_btn_chat_usage_days":        {12, 16},
	"settings_chat_usage_period":          {60, 80},
	"settings_chat_usage_line":            {40, 50},
	"settings_chat_usage_tokens":          {60, 75},
	"settings_chat_usage_total":           {35, 45},
	"settings_chat_usage_empty":           {45, 60},
	"settings_chat_usage_calls_only":      {70, 90},
	"settings_chat_usage_delay":           {60, 80},
	"settings_chat_usage_price":           {50, 70},
	"settings_chat_usage_f_conversations": {30, 36},
	"settings_chat_usage_f_briefs":        {30, 36},
	"settings_chat_usage_f_modlog":        {30, 36},
	"settings_chat_usage_f_reactions":     {30, 36},
	"settings_chat_usage_f_toys":          {30, 36},
	"settings_chat_usage_f_chimes":        {30, 36},
	"settings_chat_usage_f_followups":     {30, 36},
	"settings_chat_usage_f_translations":  {30, 36},
	"settings_chat_usage_f_daily":         {30, 36},
	"settings_chat_usage_f_memory":        {30, 36},
	"settings_chat_usage_f_days":          {30, 36},
	"settings_chat_usage_f_summaries":     {30, 36},
	"settings_chat_usage_f_lore":          {30, 36},
	"settings_chat_usage_f_captions":      {30, 36},
	"settings_chat_usage_f_recall":        {36, 40},
	"settings_chat_usage_f_spam":          {30, 36},
	"settings_chat_usage_f_raid":          {30, 36},
	"settings_chat_usage_f_pictures":      {30, 36},
	"settings_chat_usage_f_voice":         {30, 36},
	"settings_chat_usage_f_names":         {30, 36},
	"settings_btn_chat_admins_only":       {20, 24},
	"settings_btn_chat_owner_only":        {20, 24},
	"settings_btn_chat_trust_admins":      {18, 20},
	"settings_btn_chat_trust_owner":       {18, 20},
	"settings_chat_not_set_up":            {100, 140},
	"settings_chat_provider_missing":      {120, 170},
	"settings_chat_hint":                  {120, 170},
	"settings_chat_data_notice":           {1400, 1620},
	"settings_chat_confirm":               {50, 70},
	"settings_btn_chat_toggle":            {30, 40},
	"settings_btn_chat_everyone":          {20, 20},
	"settings_btn_chat_admins":            {20, 20},
	"settings_chat_log_status":            {30, 40},
	"settings_chat_memory_status":         {30, 36},
	"settings_btn_chat_memory":            {20, 20},
	"settings_chat_memory_notice":         {800, 900},
	"settings_btn_chat_recall":            {16, 24},
	"settings_btn_chat_captions":          {18, 20},
	"settings_chat_recall_status":         {72, 104},
	"settings_chat_recall_no_key":         {100, 140},
	"settings_chat_need_conversations":    {32, 44},
	"settings_chat_need_log":              {34, 48},
	"settings_chat_recall_notice":         {220, 260},
	"settings_chat_captions_notice":       {130, 160},
	"settings_btn_chat_log":               {30, 40},
	"settings_chat_log_notice":            {640, 800},
	"settings_chat_judge_line":            {50, 70},
	"settings_btn_chat_judge_group":       {12, 16},
	"settings_btn_chat_judge_pm":          {12, 16},
	"settings_btn_chat_judge_staff":       {12, 16},

	// The Timezone page (plan of 2026-11-18, Part 3): its name, body lines, buttons, prompt, notices and the
	// preset cities.
	"settings_page_tz":            {14, 18},
	"settings_tz_current":         {40, 50},
	"settings_tz_now":             {30, 40},
	"settings_tz_is_default":      {40, 60},
	"settings_tz_default_is":      {60, 80},
	"settings_tz_hint":            {160, 230},
	"settings_btn_tz_default":     {16, 18},
	"settings_btn_tz_other":       {18, 18},
	"settings_tz_wait":            {150, 220},
	"settings_tz_saved":           {20, 30},
	"settings_tz_group_note":      {90, 130},
	"settings_tz_wait_ended_note": {90, 130},
	"settings_tz_city_kyiv":       {12, 12},
	"settings_tz_city_warsaw":     {12, 12},
	"settings_tz_city_berlin":     {12, 12},
	"settings_tz_city_london":     {12, 12},
	"settings_tz_city_lisbon":     {12, 12},
	"settings_tz_city_istanbul":   {12, 12},
	"settings_tz_city_tbilisi":    {12, 12},
	"settings_tz_city_newyork":    {12, 12},
	"settings_tz_city_utc":        {12, 12},
	// The Messages page (Phase 21, plan 21-06): its name, Main state, intro, family, list hint, the
	// seven event names and descriptions, the two state words and the group note.
	"settings_page_msgs":            {14, 18},
	"settings_state_msg_n":          {16, 22},
	"settings_state_msg_plain":      {16, 22},
	"settings_msg_intro":            {360, 440},
	"settings_msg_fam_manual":       {16, 18},
	"settings_msg_fam_manual_intro": {230, 270},
	"settings_msg_list_hint":        {45, 63},
	"settings_msg_ev_ban":           {16, 18},
	"settings_msg_ev_tban":          {16, 18},
	"settings_msg_ev_kick":          {16, 18},
	"settings_msg_ev_mute":          {16, 18},
	"settings_msg_ev_tmute":         {16, 18},
	"settings_msg_ev_unban":         {16, 18},
	"settings_msg_ev_unmute":        {16, 18},
	"settings_msg_desc_ban":         {70, 98},
	"settings_msg_desc_tban":        {70, 98},
	"settings_msg_desc_kick":        {70, 98},
	"settings_msg_desc_mute":        {70, 98},
	"settings_msg_desc_tmute":       {70, 98},
	"settings_msg_desc_unban":       {70, 98},
	"settings_msg_desc_unmute":      {70, 98},
	"settings_msg_state_custom":     {12, 18},
	"settings_msg_state_silent":     {12, 18},
	"settings_msg_group_note":       {130, 182},
	// The Silent switch of an event screen (Phase 21, plan 21-07): its line, its full-width toggle and its hint.
	"settings_msg_line_silent": {20, 28},
	"settings_btn_msg_silent":  {20, 26},
	"settings_msg_hint_silent": {90, 126},
	// The editor on an event screen (Phase 21, plan 21-08): the manual family's text prompt, which lists the
	// Welcome and event placeholders, and the family's hint.
	"settings_msg_wait_text_manual": {600, 840},
	"settings_msg_hint_manual":      {180, 252},
	// The previews of an event screen (Phase 21, plan 21-09): the line sent before a preview and the sample
	// reason a preview fills in.
	"settings_msg_preview_header": {130, 182},
	"settings_msg_sample_reason":  {30, 42},
	// The sample source a preview fills {bannedsource} with on the two forward blocklist events.
	"settings_msg_sample_source": {20, 28},
	// The private copy of an event (Phase 22, plan 22-04): its screen's title and intro, the line that says
	// whether it is on, its hint, the full-width switch and the event screen's row that opens it.
	"settings_msg_pm_title":    {20, 28},
	"settings_msg_pm_intro":    {200, 280},
	"settings_msg_line_pm":     {28, 40},
	"settings_msg_hint_pm":     {260, 364},
	"settings_btn_msg_pm":      {20, 26},
	"settings_btn_msg_pm_open": {24, 34},
	// The previews of the private copy (Phase 22, plan 22-05): the line sent before a preview of the private copy.
	"settings_msg_preview_header_pm": {140, 196},
	// Plain tone switch on the Messages hub (Phase 29, TUNE-08): its line, its full-width toggle and its hint.
	"settings_msg_line_plain_tone": {30, 42},
	"settings_btn_msg_plain_tone":  {24, 34},
	"settings_msg_hint_plain_tone": {160, 224},
	// The hub's private copies block (Phase 22, plan 22-06): the Details option's line, its full-width toggle and the
	// options hint.
	"settings_msg_line_pm_details": {30, 42},
	"settings_btn_msg_pm_details":  {24, 34},
	"settings_msg_hint_pm_options": {260, 364},
	"settings_msg_line_pm_log":     {30, 42},
	"settings_btn_msg_pm_log":      {24, 34},
	"settings_msg_hint_pm_log":     {200, 280},
	// The Automatic family (Phase 23, plan 23-03): its name, intro, the five event names and descriptions, the text
	// prompt, which lists the Welcome and event placeholders, and the family's hint.
	"settings_msg_fam_auto":       {18, 18},
	"settings_msg_fam_auto_intro": {400, 480},
	"settings_msg_ev_warn":        {16, 18},
	"settings_msg_ev_warnlimit":   {16, 18},
	"settings_msg_ev_flood":       {16, 18},
	"settings_msg_ev_blacklist":   {16, 18},
	"settings_msg_ev_fwdblock":    {16, 18},
	"settings_msg_ev_fwddelete":   {16, 18},
	"settings_msg_desc_warn":      {140, 196},
	"settings_msg_desc_warnlimit": {140, 196},
	"settings_msg_desc_flood":     {140, 196},
	"settings_msg_desc_blacklist": {140, 196},
	// Raised with {bannedsource}: both descriptions say where the source is named, and the prompt lists the placeholder.
	"settings_msg_desc_fwdblock":  {190, 220},
	"settings_msg_desc_fwddelete": {190, 220},
	"settings_msg_wait_text_auto": {1030, 1200},
	"settings_msg_hint_auto":      {400, 480},
	// The screening events (Phase 24, plan 24-04): the failed captcha and the AI spam notice in the Automatic family, the
	// Member requirements family with its four events, and the AI spam notice's Notice switch.
	"settings_msg_ev_captcha":     {18, 18},
	"settings_msg_desc_captcha":   {200, 280},
	"settings_msg_ev_aispam":      {18, 18},
	"settings_msg_desc_aispam":    {200, 280},
	"settings_msg_fam_mreq":       {18, 18},
	"settings_msg_fam_mreq_intro": {400, 480},
	"settings_msg_wait_text_mreq": {900, 1100},
	"settings_msg_hint_mreq":      {400, 480},
	"settings_msg_ev_mreqwarn":    {18, 18},
	"settings_msg_ev_mreqkick":    {18, 18},
	"settings_msg_ev_mreqban":     {18, 18},
	"settings_msg_ev_mreqmute":    {18, 18},
	"settings_msg_desc_mreqwarn":  {200, 280},
	"settings_msg_desc_mreqkick":  {200, 280},
	"settings_msg_desc_mreqban":   {200, 280},
	"settings_msg_desc_mreqmute":  {200, 280},
	"settings_btn_msg_notice":     {20, 26},
	"settings_msg_line_notice":    {20, 28},
	"settings_msg_hint_notice":    {200, 280},
	// The Lockdown family (Phase 25, plan 25-03): its name, intro, text prompt and hint, then the five event names and
	// descriptions.
	"settings_msg_fam_lockdown":       {18, 18},
	"settings_msg_fam_lockdown_intro": {400, 480},
	"settings_msg_wait_text_lockdown": {900, 1100},
	"settings_msg_hint_lockdown":      {400, 480},
	"settings_msg_ev_lockdown":        {18, 18},
	"settings_msg_ev_lockjoin":        {18, 18},
	"settings_msg_ev_lockflood":       {18, 18},
	"settings_msg_ev_lockai":          {18, 18},
	"settings_msg_ev_locklift":        {18, 18},
	"settings_msg_desc_lockdown":      {200, 280},
	"settings_msg_desc_lockjoin":      {200, 280},
	"settings_msg_desc_lockflood":     {200, 280},
	"settings_msg_desc_lockai":        {200, 280},
	"settings_msg_desc_locklift":      {200, 280},
	// The Manual defaults page (Phase 27, plan 27-05): its name, Main state, private-only note, body lines,
	// buttons, duration picker intros, saved/removed notices and appeal-link typed-wait prompt and refusal.
	"settings_page_moddefaults":         {17, 17},
	"settings_state_moddef_n":           {16, 22},
	"settings_moddef_group_note":        {160, 220},
	"settings_moddef_intro":             {200, 280},
	"settings_moddef_line_ban":          {50, 70},
	"settings_moddef_line_mute":         {50, 70},
	"settings_moddef_line_reason":       {50, 70},
	"settings_moddef_line_appeal":       {50, 70},
	"settings_moddef_permanent":         {16, 22},
	"settings_moddef_appeal_none":       {16, 24},
	"settings_moddef_dur_intro_ban":     {140, 200},
	"settings_moddef_dur_intro_mute":    {140, 200},
	"settings_btn_moddef_ban_dur":       {20, 20},
	"settings_btn_moddef_mute_dur":      {20, 20},
	"settings_btn_moddef_reason":        {32, 36},
	"settings_btn_moddef_appeal_set":    {20, 20},
	"settings_btn_moddef_appeal_remove": {20, 20},
	"settings_btn_moddef_dur_off":       {26, 36},
	"settings_moddef_saved_dur":         {40, 60},
	"settings_moddef_saved_reason":      {40, 60},
	"settings_moddef_saved_appeal":      {40, 60},
	"settings_moddef_removed_appeal":    {40, 60},
	"settings_moddef_appeal_wait":       {120, 180},
	"settings_moddef_appeal_wait_rules": {150, 220},
	"settings_moddef_appeal_wait_ended": {120, 180},
	"settings_moddef_appeal_refuse_url": {140, 200},

	// The Reason shortcuts list page (Phase 27, plan 27-06): its name, list page, count, Add button, two-step prompts,
	// refusals, delete card, notices and the two part words of the typed add.
	"settings_page_reasons":             {18, 18},
	"settings_rsn_intro":                {180, 260},
	"settings_rsn_count":                {28, 40},
	"settings_rsn_empty":                {50, 80},
	"settings_btn_rsn_add":              {20, 20},
	"settings_rsn_delete_ask":           {150, 220},
	"settings_rsn_removed":              {64, 100},
	"settings_rsn_wait_word":            {190, 280},
	"settings_rsn_wait_word_rules":      {140, 210},
	"settings_rsn_word_line":            {40, 56},
	"settings_rsn_wait_text":            {160, 240},
	"settings_rsn_wait_text_rules":      {90, 140},
	"settings_rsn_saved":                {96, 150},
	"settings_rsn_refuse_word":          {140, 210},
	"settings_rsn_refuse_text_long":     {110, 160},
	"settings_rsn_refuse_exists":        {120, 180},
	"settings_rsn_refuse_cap":           {100, 150},
	"settings_entries_part_reason_word": {20, 28},
	"settings_entries_part_reason_text": {20, 28},

	// The Advanced thresholds page (Phase 28, plan 28-05): its name, Main/area state, private-only note,
	// hub/area/item intros & lines, 6 areas, 12 items & descriptions, units, reset buttons, and notices.
	"settings_page_advanced":       {18, 18},
	"settings_state_adv_n":         {16, 22},
	"settings_adv_group_note":      {160, 220},
	"settings_adv_intro":           {200, 280},
	"settings_adv_area_line":       {40, 56},
	"settings_adv_item_line":       {80, 110},
	"settings_adv_item_detail":     {100, 140},
	"settings_adv_area_rw":         {20, 26},
	"settings_adv_area_nm":         {20, 26},
	"settings_adv_area_ab":         {20, 26},
	"settings_adv_area_mr":         {20, 26},
	"settings_adv_area_lr":         {20, 26},
	"settings_adv_area_ct":         {20, 26},
	"settings_adv_area_intro_rw":   {160, 220},
	"settings_adv_area_intro_nm":   {160, 220},
	"settings_adv_area_intro_ab":   {160, 220},
	"settings_adv_area_intro_mr":   {160, 220},
	"settings_adv_area_intro_lr":   {160, 220},
	"settings_adv_area_intro_ct":   {160, 220},
	"settings_adv_item_jsw":        {24, 32},
	"settings_adv_item_flw":        {24, 32},
	"settings_adv_item_aiw":        {24, 32},
	"settings_adv_item_fnp":        {24, 32},
	"settings_adv_item_fma":        {24, 32},
	"settings_adv_item_rna":        {24, 32},
	"settings_adv_item_rib":        {24, 32},
	"settings_adv_item_mrb":        {24, 32},
	"settings_adv_item_mrc":        {24, 32},
	"settings_adv_item_mrp":        {24, 32},
	"settings_adv_item_lrm":        {24, 32},
	"settings_adv_item_ctm":        {24, 32},
	"settings_adv_desc_jsw":        {160, 220},
	"settings_adv_desc_flw":        {160, 220},
	"settings_adv_desc_aiw":        {160, 220},
	"settings_adv_desc_fnp":        {160, 220},
	"settings_adv_desc_fma":        {160, 220},
	"settings_adv_desc_rna":        {160, 220},
	"settings_adv_desc_rib":        {160, 220},
	"settings_adv_desc_mrb":        {160, 220},
	"settings_adv_desc_mrc":        {160, 220},
	"settings_adv_desc_mrp":        {160, 220},
	"settings_adv_desc_lrm":        {160, 220},
	"settings_adv_desc_ctm":        {160, 220},
	"settings_adv_unit_s":          {10, 14},
	"settings_adv_unit_m":          {10, 14},
	"settings_adv_unit_h":          {10, 14},
	"settings_adv_unit_pct":        {10, 14},
	"settings_adv_unit_accts":      {14, 20},
	"settings_adv_unit_per_min":    {12, 16},
	"settings_adv_unit_bar":        {10, 14},
	"settings_adv_captcha_default": {32, 40},
	"settings_btn_adv_reset_item":  {26, 36},
	"settings_btn_adv_reset_area":  {28, 38},
	"settings_adv_saved":           {40, 60},
	"settings_adv_reset_item_done": {50, 70},
	"settings_adv_reset_area_done": {56, 80},

	// The Copy settings page (Phase 29, plan 29-05, TUNE-09): private-only page title,
	// Main state, group note, picker intro/empty, confirm card (header, 6 overwritten areas,
	// excluded items + one-time note), Yes button, copied notices, and Redis-unavailable alert.
	"settings_page_copy":             {14, 18},
	"settings_state_copy":            {14, 20},
	"settings_copy_group_note":       {160, 220},
	"settings_copy_intro":            {220, 310},
	"settings_copy_empty":            {170, 240},
	"settings_copy_confirm_head":     {110, 150},
	"settings_copy_confirm_areas":    {480, 660},
	"settings_copy_confirm_keep":     {320, 440},
	"settings_btn_copy_yes":          {18, 20},
	"settings_notice_copied":         {110, 150},
	"settings_notice_copied_skipped": {150, 210},
	"settings_copy_unavailable":      {120, 160},

	// The Backup page (Phase 30, plan 30-04, BKP-01..03, MSG-10): private-only page title,
	// Main state, group note, intro, selection counter, action buttons, import file wait prompt
	// and refusal, two-tap confirm buttons, and alerts.
	"settings_page_backup":               {14, 17},
	"settings_state_backup":              {16, 20},
	"settings_bkp_group_note":            {160, 220},
	"settings_bkp_intro":                 {240, 340},
	"settings_bkp_selected":              {70, 100},
	"settings_btn_bkp_all":               {20, 20},
	"settings_btn_bkp_none":              {20, 20},
	"settings_btn_bkp_export":            {20, 20},
	"settings_btn_bkp_import":            {20, 20},
	"settings_btn_bkp_reset":             {20, 20},
	"settings_bkp_pick_one":              {100, 140},
	"settings_bkp_unavailable":           {120, 160},
	"settings_bkp_import_wait":           {160, 220},
	"settings_bkp_import_wait_rules":     {180, 250},
	"settings_bkp_import_wait_ended":     {140, 200},
	"settings_bkp_import_need_file":      {120, 170},
	"settings_bkp_import_file_too_large": {140, 200},
	"settings_btn_bkp_import_yes":        {20, 20},
	"settings_btn_bkp_reset_yes":         {20, 20},

	// The Presence page (Phase 31, PRES-03): private-only page title, Main state, group note,
	// intro, status lines, hint, toggle buttons, and Conversations page shortcut button.
	"settings_page_presence":     {14, 17},
	"settings_state_presence_on": {10, 16},
	"settings_pr_group_note":     {160, 220},
	"settings_pr_intro":          {200, 260},
	"settings_pr_consensus_line": {36, 48},
	"settings_pr_threshold_line": {48, 60},
	"settings_pr_retract_line":   {40, 52},
	"settings_pr_hint":           {210, 230},
	"settings_btn_pr_consensus":  {30, 34},
	"settings_btn_pr_retract":    {28, 34},
	"settings_btn_chat_presence": {24, 30},

	// Presence contextual AI reactions (Phase 32, PRES-04, REACT-01): status line, Owner-lock
	// note, plain-text refusal alert, and 3-wide segmented mode buttons.
	"settings_pr_ai_line":        {40, 56},
	"settings_pr_ai_locked_note": {100, 150},
	"settings_pr_ai_need_owner":  {90, 140},
	"settings_btn_pr_ai_off":     {10, 14},
	"settings_btn_pr_ai_low":     {10, 14},
	"settings_btn_pr_ai_medium":  {10, 14},

	// Smarter static reactions, Cat Stickers, and Highlights Archive (Phase 33, COMM-01..03).
	"settings_pr_cat_line":          {36, 48},
	"settings_btn_pr_cat":           {28, 36},
	"settings_pr_archive_line":      {36, 52},
	"settings_btn_pr_archive":       {14, 18},
	"settings_ph_title":             {24, 36},
	"settings_ph_intro":             {220, 300},
	"settings_ph_status_line":       {24, 34},
	"settings_ph_target_linked":     {40, 56},
	"settings_ph_target_none":       {56, 80},
	"settings_ph_threshold_line":    {48, 64},
	"settings_ph_filter_line":       {40, 56},
	"settings_ph_delivery_line":     {40, 56},
	"settings_ph_hint":              {200, 280},
	"settings_ph_need_target":       {100, 140},
	"settings_btn_ph_enabled":       {32, 38},
	"settings_btn_ph_filter_pos":    {18, 18},
	"settings_btn_ph_filter_all":    {18, 18},
	"settings_btn_ph_del_copy":      {18, 18},
	"settings_btn_ph_del_fwd":       {18, 18},
	"settings_btn_ph_unlink":        {30, 40},
	"settings_ph_unlinked":          {60, 84},
	"settings_btn_rct_opts":         {18, 20},
	"settings_rct_opts_title":       {28, 36},
	"settings_rct_opts_intro":       {160, 220},
	"settings_rct_opts_empty":       {80, 120},
	"settings_rct_rule_title":       {28, 36},
	"settings_rct_rule_wb_line":     {36, 48},
	"settings_rct_rule_cap_line":    {40, 56},
	"settings_rct_rule_chance_line": {36, 48},
	"settings_rct_rule_cd_line":     {36, 48},
	"settings_btn_rct_wb":           {32, 38},
	"settings_btn_rct_cap":          {32, 38},
	"settings_rct_cd_off":           {10, 14},
	"settings_rct_cd_val":           {12, 16},

	// Room-Aware Conversations & Frictionless Catch-Up (Phase 34, CHAT-02..05).
	"settings_pr_room_line":             {32, 42},
	"settings_btn_pr_room":              {20, 24},
	"settings_btn_pr_personality":       {18, 20},
	"settings_pf_title":                 {16, 18},
	"settings_pf_intro":                 {116, 148},
	"settings_pf_text_line":             {28, 34},
	"settings_pf_sticker_line":          {22, 22},
	"settings_pf_photo_line":            {18, 20},
	"settings_pf_topics_line":           {30, 40},
	"settings_pf_names_line":            {26, 36},
	"settings_pf_none":                  {12, 16},
	"settings_pf_freq_off":              {10, 12},
	"settings_pf_freq_rare":             {8, 10},
	"settings_pf_freq_normal":           {10, 10},
	"settings_pf_freq_often":            {10, 10},
	"settings_pf_hint":                  {216, 280},
	"settings_btn_pf_text":              {18, 22},
	"settings_btn_pf_sticker":           {24, 24},
	"settings_btn_pf_photo":             {22, 22},
	"settings_btn_pf_topics":            {16, 20},
	"settings_btn_pf_names":             {16, 22},
	"settings_btn_pf_clear":             {12, 16},
	"settings_pf_wait_topics":           {198, 218},
	"settings_pf_wait_names":            {220, 246},
	"settings_pf_saved_topics":          {18, 24},
	"settings_pf_saved_names":           {16, 22},
	"settings_pf_cleared_topics":        {20, 22},
	"settings_pf_cleared_names":         {18, 22},
	"settings_pf_refuse_topics_many":    {38, 52},
	"settings_pf_refuse_topics_long":    {58, 66},
	"settings_pf_refuse_topics_invalid": {90, 130},
	"settings_pf_refuse_names_many":     {38, 50},
	"settings_pf_refuse_names_long":     {58, 66},
	"settings_pf_refuse_names_invalid":  {144, 160},
	"settings_pf_refuse_blank":          {68, 82},
	"settings_pf_refuse_lexical":        {68, 82},
	"settings_pf_inactive_note":         {156, 172},
	"settings_pf_wait_ended":            {80, 94},
	"settings_ps_title":                 {14, 20},
	"settings_ps_intro":                 {158, 194},
	"settings_ps_chime_line":            {20, 24},
	"settings_ps_tone_line":             {14, 14},
	"settings_ps_voice_line":            {26, 34},
	"settings_ps_topics_line":           {26, 32},
	"settings_ps_card_line":             {24, 30},
	"settings_ps_chime_off":             {6, 10},
	"settings_ps_chime_rare":            {6, 8},
	"settings_ps_chime_sometimes":       {12, 10},
	"settings_ps_chime_often":           {8, 10},
	"settings_ps_tone_deadpan":          {10, 18},
	"settings_ps_tone_warm":             {6, 12},
	"settings_ps_tone_playful":          {10, 14},
	"settings_ps_tone_formal":           {8, 14},
	"settings_ps_hint":                  {244, 286},
	"settings_ps_inactive_note":         {142, 190},
	"settings_btn_ps_chime":             {22, 26},
	"settings_btn_ps_tone":              {16, 16},
	"settings_btn_ps_voice":             {28, 30},
	"settings_btn_ps_topics":            {14, 18},
	"settings_btn_ps_card":              {12, 20},
	"settings_btn_pf_speaking":          {16, 22},
	"settings_btn_pf_remembers":         {16, 24},
	"settings_pm_title":                 {14, 20},
	"settings_pm_intro":                 {230, 290},
	"settings_pm_lore_line":             {26, 34},
	"settings_pm_line_summaries":        {28, 36},
	"settings_pm_room_line":             {24, 34},
	"settings_pm_followups_line":        {26, 34},
	"settings_pm_counts":                {70, 90},
	"settings_btn_pm_lore":              {24, 30},
	"settings_btn_pm_summaries":         {24, 32},
	"settings_btn_pm_followups":         {28, 36},
	"settings_btn_pm_room":              {30, 38},
	"settings_btn_pm_clear":             {20, 28},
	"settings_pm_clear_ask":             {130, 170},
	"settings_btn_pm_view":              {20, 28},
	"settings_pm_view_intro":            {40, 56},
	"settings_pm_cleared":               {24, 34},
	"settings_pm_need_memories":         {60, 90},
	"settings_pm_inactive_note":         {200, 260},
	"settings_pm_notice":                {800, 900},
	"settings_pm_hint":                  {240, 300},
	"settings_pm_hint_summaries":        {60, 90},
	"settings_pm_line_slang":            {30, 35},
	"settings_btn_pm_slang":             {35, 35},
	"settings_pm_need_lore":             {35, 45},
	"settings_pm_notice_slang":          {180, 240},
	"settings_pm_hint_slang":            {85, 100},
	"settings_btn_lb_slang":             {35, 40},
	"settings_sl_intro":                 {145, 160},
	"settings_sl_empty":                 {40, 40},
	"settings_btn_sl_add":               {20, 25},
	"settings_btn_sl_edit":              {25, 25},
	"settings_btn_sl_never":             {25, 25},
	"settings_sl_added":                 {55, 60},
	"settings_sl_never_done":            {55, 65},
	"settings_sl_gone":                  {50, 50},
	"settings_sl_suggested":             {40, 45},
	"settings_sl_wait":                  {100, 105},
	"settings_entries_part_lb_slang":    {35, 45},
	"settings_ps_need_owner":            {62, 82},
	"settings_ps_need_log":              {60, 88},
	"settings_ps_wait_topics":           {184, 200},
	"settings_ps_wait_card":             {240, 284},
	"settings_ps_refuse_card_long":      {50, 62},
	"settings_ps_saved_card":            {24, 34},
	"settings_ps_cleared_card":          {26, 30},
	"settings_ps_wait_ended":            {70, 90},
	"settings_pc_title":                 {24, 36},
	"settings_pc_intro":                 {180, 240},
	"settings_pc_ambient_line":          {36, 48},
	"settings_pc_vocative_line":         {44, 56},
	"settings_pc_pmbrief_line":          {36, 48},
	"settings_pc_locked_note":           {140, 180},
	"settings_pc_hint":                  {180, 240},
	"settings_pc_notice":                {200, 240},
	"settings_btn_pc_ambient":           {28, 36},
	"settings_btn_pc_vocative":          {28, 36},
	"settings_btn_pc_pmbrief":           {26, 36},
	"settings_pc_need_owner_conv_log":   {110, 150},
	"settings_pc_need_owner_log":        {90, 130},

	// Interactive Group Toys (Phase 35, TOYS-01..03).
	"settings_pc_referendum_line": {36, 48},
	"settings_pc_inspect_line":    {36, 48},
	"settings_btn_pc_referendum":  {28, 36},
	"settings_btn_pc_inspect":     {28, 36},

	// Shows Up: the Gestures sub-page (Phase 39, P39-20).
	"settings_btn_pr_gestures":       {14, 18},
	"settings_pa_title":              {12, 16},
	"settings_pa_intro":              {320, 360},
	"settings_pa_translate_line":     {24, 28},
	"settings_pa_remind_line":        {24, 28},
	"settings_pa_highlight_line":     {24, 30},
	"settings_pa_media_line":         {48, 52},
	"settings_pa_morning_line":       {26, 34},
	"settings_pa_night_line":         {24, 32},
	"settings_pa_inactive_translate": {110, 130},
	"settings_pa_inactive_highlight": {110, 120},
	"settings_pa_inactive_ai":        {130, 160},
	"settings_pa_admin_note":         {130, 150},
	"settings_pa_notice":             {440, 490},
	"settings_pa_hint":               {280, 310},
	"settings_btn_pa_translate":      {24, 28},
	"settings_btn_pa_remind":         {24, 28},
	"settings_btn_pa_highlight":      {24, 30},
	"settings_btn_pa_media":          {30, 32},
	"settings_btn_pa_morning":        {22, 24},
	"settings_btn_pa_night":          {20, 22},

	// Shows Up: the media screen of the Gestures sub-page and its typed add (Phase 39, P39-10, P39-20).
	"settings_btn_pa_media_list": {30, 36},
	"settings_pa_wait_ended":     {70, 90},
	"settings_pe_title":          {20, 20},
	"settings_pe_intro":          {150, 180},
	"settings_pe_empty":          {30, 40},
	"settings_pe_item_sticker":   {22, 24},
	"settings_pe_item_gif":       {10, 10},
	"settings_btn_pe_add":        {26, 30},
	"settings_pe_wait":           {120, 150},
	"settings_pe_saved":          {48, 64},
	"settings_pe_refuse_kind":    {84, 100},
	"settings_pe_refuse_full":    {84, 96},
	"settings_pe_refuse_exists":  {48, 52},
	"settings_pe_removed":        {40, 50},

	// Phase 48: the Avoided phrases screens under Speaking up.
	"settings_pv_title":          {15, 20},
	"settings_pv_intro":          {106, 121},
	"settings_pv_empty":          {15, 29},
	"settings_pv_item":           {37, 37},
	"settings_pv_hint":           {147, 166},
	"settings_pv_action_cut":     {3, 8},
	"settings_pv_action_retry":   {5, 9},
	"settings_pv_action_silent":  {6, 7},
	"settings_pv_entry":          {46, 50},
	"settings_pv_entry_hint":     {64, 75},
	"settings_pv_wait":           {127, 136},
	"settings_pv_wait_ended":     {71, 92},
	"settings_pv_saved":          {33, 43},
	"settings_pv_removed":        {15, 19},
	"settings_pv_refuse_length":  {65, 78},
	"settings_pv_refuse_exists":  {35, 36},
	"settings_pv_refuse_lexical": {58, 74},
	"settings_pv_refuse_full":    {58, 70},
	"settings_btn_pv_open":       {19, 24},
	"settings_btn_pv_add":        {14, 20},
	"settings_btn_pv_delete":     {8, 11},

	// Phase 45 (Natural Presence Upgrade): active floor, image chime-ins, mood banter & drops, Rituals & Digest sub-page.
	"settings_pc_floor_line":        {48, 66},
	"settings_btn_pc_floor":         {30, 40},
	"settings_ps_media_line":        {30, 46},
	"settings_btn_ps_media":         {30, 40},
	"settings_pe_drop_line":         {32, 46},
	"settings_btn_pe_drop":          {32, 40},
	"settings_pe_mood_saved":        {24, 38},
	"settings_pe_mood_cleared":      {24, 38},
	"settings_pe_item_sticker_mood": {26, 36},
	"settings_pe_item_gif_mood":     {22, 32},
	"settings_pa_rituals_line":      {34, 48},
	"settings_btn_pa_rituals":       {28, 38},
	"settings_pi_title":             {24, 36},
	"settings_pi_intro":             {140, 200},
	"settings_pi_morning_line":      {40, 58},
	"settings_pi_night_line":        {40, 58},
	"settings_pi_digest_line":       {46, 66},
	"settings_pi_topic_general":     {84, 120},
	"settings_pi_topic_set":         {40, 56},
	"settings_pi_inactive_note":     {140, 200},
	"settings_pi_hint":              {190, 270},
	"settings_btn_pi_morning_hour":  {16, 20},
	"settings_btn_pi_night_hour":    {16, 20},
	"settings_btn_pi_digest":        {32, 40},
	"settings_btn_pi_digest_day":    {16, 20},
	"settings_btn_pi_digest_hour":   {16, 20},
	"settings_btn_pi_unlink":        {28, 38},
	"settings_pi_day_0":             {6, 10},
	"settings_pi_day_1":             {6, 10},
	"settings_pi_day_2":             {6, 10},
	"settings_pi_day_3":             {6, 10},
	"settings_pi_day_4":             {6, 10},
	"settings_pi_day_5":             {6, 10},
	"settings_pi_day_6":             {6, 10},

	// Holidays sub-page (HOL), reached from Rituals & Digest. A country cell takes the "✅ " mark within 20.
	"settings_hd_title": {20, 30},
	"settings_hd_intro": {176, 178},
	"settings_hd_state_line": {30, 38},
	"settings_hd_country_line": {22, 22},
	"settings_hd_no_country": {12, 16},
	"settings_hd_notice": {326, 368},
	"settings_hd_hint": {124, 126},
	"settings_hd_need_country": {28, 30},
	"settings_hd_inactive_note": {68, 80},
	"settings_btn_pi_holidays": {14, 16},
	"settings_btn_hd_toggle": {22, 22},
	"settings_hd_country_ua": {18, 18},
	"settings_hd_country_pl": {18, 18},
	"settings_hd_country_de": {18, 18},
	"settings_hd_country_cz": {18, 18},
	"settings_hd_country_gb": {18, 18},
	"settings_hd_country_us": {18, 18},
	"settings_hd_country_ca": {18, 18},
	"settings_hd_country_fr": {18, 18},
	"settings_hd_country_es": {18, 18},
	"settings_hd_country_pt": {18, 18},
	"settings_hd_country_br": {18, 18},

	// Community & Birthdays sub-page (Phase 47, MIL-01..MIL-03). The birthday cell is a half-width cell: its
	// template ceiling counts {state} as seven runes, and the rendered cell is held to 20 in TestSettingsLabelLengths.
	"settings_cb_title":             {24, 36},
	"settings_cb_intro":             {160, 220},
	"settings_cb_birthdays_line":    {48, 66},
	"settings_cb_milestones_line":   {44, 60},
	"settings_cb_welcomeback_line":  {44, 60},
	"settings_cb_notice":            {280, 360},
	"settings_cb_hint":              {180, 240},
	"settings_btn_cb_birthdays":     {22, 26},
	"settings_btn_cb_birthday_hour": {16, 20},
	"settings_btn_cb_milestones":    {30, 40},
	"settings_btn_cb_welcomeback":   {30, 40},
	"settings_btn_pc_community":     {30, 40},

	// Phase 49 Task 10: Lorebook list page.
	"settings_page_lorebook":           {8, 13},
	"settings_btn_pf_lorebook":         {10, 15},
	"settings_entries_part_lb_title":   {11, 21},
	"settings_entries_part_lb_content": {13, 20},
	"settings_lb_intro":                {108, 130},
	"settings_lb_count":                {21, 29},
	"settings_lb_empty":                {34, 38},
	"settings_lb_no_keys":              {7, 19},
	"settings_lb_delete_ask":           {84, 97},
	"settings_lb_removed":              {29, 40},
	"settings_btn_lb_add":              {11, 22},
	"settings_lb_wait_title":           {71, 77},
	"settings_lb_wait_title_rules":     {23, 29},
	"settings_lb_title_line":           {27, 35},
	"settings_lb_wait_content":         {93, 102},
	"settings_lb_saved":                {69, 91},
	"settings_lb_refuse_title_long":    {48, 63},
	"settings_lb_refuse_exists":        {93, 102},
	"settings_lb_refuse_cap":           {86, 90},
	"settings_lb_refuse_content_long":  {53, 63},
	// Phase 50 Task 9: Knowledge page.
	"settings_page_knowledge":      {12, 18},
	"settings_btn_lb_knowledge":    {14, 20},
	"settings_btn_kb_add":          {16, 26},
	"settings_kb_intro":            {140, 160},
	"settings_kb_count":            {26, 32},
	"settings_kb_empty":            {30, 36},
	"settings_kb_delete_ask":       {84, 104},
	"settings_kb_removed":          {32, 38},
	"settings_kb_wait":             {72, 92},
	"settings_kb_wait_rules":       {88, 100},
	"settings_kb_saved":            {18, 24},
	"settings_kb_full":             {42, 48},
	"settings_kb_need_recall":      {66, 84},
	"settings_kb_no_key":           {76, 106},
	"settings_kb_refuse_type":      {52, 68},
	"settings_kb_refuse_large":     {36, 42},
	"settings_kb_refuse_utf8":      {32, 42},
	"settings_kb_refuse_title":     {72, 92},
	"settings_kb_refuse_download":  {46, 62},
	"settings_entries_part_kb_doc": {12, 16},
	// Phase 49 Task 11: Lorebook entry screen.
	"settings_entries_part_lb_keys":      {12, 14},
	"settings_entries_part_lb_secondary": {14, 16},
	"settings_lb_wait_keys":              {87, 89},
	"settings_lb_wait_secondary":         {86, 83},
	"settings_lb_wait_keys_rules":        {82, 100},
	"settings_lb_refuse_key_short":       {75, 75},
	"settings_lb_refuse_key_long":        {64, 67},
	"settings_lb_refuse_keys_many":       {29, 41},
	"settings_lb_keys_saved":             {46, 49},
	"settings_lb_secondary_saved":        {48, 54},
	"settings_lb_entry_content":          {25, 27},
	"settings_lb_entry_keys":             {12, 18},
	"settings_lb_entry_secondary":        {18, 20},
	"settings_lb_logic_any":              {3, 7},
	"settings_lb_logic_all":              {3, 5},
	"settings_lb_logic_notany":           {7, 8},
	"settings_lb_yes":                    {3, 3},
	"settings_lb_no":                     {2, 5},
	"settings_lb_entry_logic":            {21, 22},
	"settings_lb_entry_always":           {30, 33},
	"settings_lb_entry_chance":           {19, 25},
	"settings_lb_entry_sticky":           {27, 27},
	"settings_lb_entry_cooldown":         {29, 28},
	"settings_lb_entry_delay":            {26, 28},
	"settings_lb_entry_enabled":          {23, 25},
	"settings_btn_lb_keys":               {7, 13},
	"settings_btn_lb_secondary":          {12, 14},
	"settings_btn_lb_logic":              {17, 18},
	"settings_btn_lb_always":             {6, 8},
	"settings_btn_lb_chance":             {14, 15},
	"settings_btn_lb_sticky":             {13, 12},
	"settings_btn_lb_cooldown":           {15, 13},
	"settings_btn_lb_delay":              {12, 15},
	"settings_btn_lb_enabled":            {7, 9},
	"settings_btn_lb_delete":             {8, 11},

	// The Days page (Phase 61).
	"settings_days_off_stored":                {86, 96},
	"settings_days_card_back":                 {76, 90},
	"settings_page_days":                      {8, 8},
	"settings_btn_pf_days":                    {10, 10},
	"settings_days_intro":                     {68, 94},
	"settings_days_status_memory":             {26, 34},
	"settings_days_status_plans":              {24, 32},
	"settings_days_status_morning":            {34, 40},
	"settings_days_count":                     {46, 52},
	"settings_days_none":                      {32, 44},
	"settings_days_paused":                    {140, 172},
	"settings_days_no_writer":                 {78, 104},
	"settings_days_self_destruct":             {76, 94},
	"settings_days_notice":                    {476, 558},
	"settings_btn_days_memory":                {24, 32},
	"settings_btn_days_off":                   {28, 42},
	"settings_btn_days_plans":                 {24, 30},
	"settings_btn_days_morning":               {32, 38},
	"settings_btn_days_show":                  {16, 20},
	"settings_btn_days_wipe":                  {24, 20},
	"settings_days_need_provider":             {68, 96},
	"settings_days_need_memories":             {48, 54},
	"settings_days_need_days":                 {44, 60},
	"settings_days_need_morning":              {38, 44},
	"settings_days_card":                      {261, 303},
	"settings_days_card_also":                 {154, 159},
	"settings_days_card_off":                  {84, 104},
	"settings_days_card_wipe":                 {76, 90},
	"settings_days_card_switch_conversations": {140, 170},
	"settings_days_card_switch_log":           {140, 170},
	"settings_days_card_switch_memory":        {140, 170},
	"settings_days_card_stays":                {22, 34},
	"settings_days_chat_left":                 {71, 72},
	"settings_days_card_count":                {34, 42},
	"settings_days_deleted_all":               {26, 34},
	"settings_days_delete_failed":             {50, 52},
	"settings_days_point_deleted":             {18, 22},
	"settings_days_day_deleted":               {12, 16},
	"settings_days_list":                      {60, 76},
	"settings_days_today":                     {16, 26},
	"settings_days_month":                     {18, 22},
	"settings_days_date_year":                 {18, 20},
	"settings_days_mood":                      {16, 22},
	"settings_days_no_points":                 {20, 28},
	"settings_days_quiet":                     {40, 50},
	"settings_days_row_hint":                  {40, 50},
	"settings_btn_days_delete_day":            {22, 24},
	"settings_btn_days_delete_month":          {24, 26},
	"settings_days_card_day":                  {68, 84},
	"settings_days_card_today":                {98, 128},
	"settings_days_log_point":                 {32, 44},
	"settings_days_log_day":                   {30, 44},
	"settings_days_log_all":                   {24, 32},
}

// settingsAlertKeys are shown as answerCallbackQuery alerts: plain text, no tag, at most
// 200 characters in every language (Telegram's cap).
var settingsAlertKeys = []string{
	"settings_entries_add_unavailable",
	"settings_not_your_menu",
	"settings_hd_need_country",
	"settings_sw_ai_unavailable",
	"settings_as_no_provider",
	"settings_as_abuse_needs",
	"settings_as_no_voice_key",
	"settings_nc_ai_unavailable",
	"settings_as_practice_needs_log",
	"settings_not_admin",
	"settings_no_restrict",
	"settings_check_failed",
	"settings_min_value",
	"settings_max_value",
	"settings_cannot_open_alert",
	"settings_gate_owner_only",
	"settings_access_owner_only",
	"settings_pick_unavailable",
	"settings_copy_unavailable",
	"settings_bkp_pick_one",
	"settings_bkp_unavailable",
	"settings_edit_unavailable",
	"settings_edit_prompt_stale",
	"settings_edit_wait_expired",
	"settings_edit_nothing_to_preview",
	"settings_edit_preview_sent",
	"settings_edit_preview_need_start",
	"settings_edit_preview_failed",
	"settings_no_change_info",
	"settings_mreq_here_nolink",
	"settings_mreq_here_ai",
	// The Staff Group creator's refusal of the Blocked sources page's writes, the command's own text (plain, at most 200).
	"staff_fwdblock_owner_only",
	// Presence AI reactions Owner-lock refusal alert (Phase 32, PRES-04).
	"settings_pr_ai_need_owner",
	// Highlights Archive unlinked enable refusal alert (Phase 33, COMM-03).
	"settings_ph_need_target",
	// Room & Catch-Up Owner-lock refusal alerts (Phase 34, CHAT-02, CHAT-05).
	"settings_pc_need_owner_conv_log",
	"settings_pc_need_owner_log",
	// Speaking up Owner-lock refusal alerts (Phase 37).
	"settings_ps_need_owner",
	"settings_ps_need_log",
	// The Remembers sub-page's Memory refusal alert (Phase 38).
	"settings_pm_need_memories",
	"settings_chat_search_unavailable",
	// Phase 45 mood tag notices.
	"settings_pe_mood_saved",
	"settings_pe_mood_cleared",
	"settings_days_need_provider", "settings_days_need_memories", "settings_days_need_days", "settings_days_need_morning",
}

// settingsAlertMaxRunes is the length Telegram allows an alert.
const settingsAlertMaxRunes = 200

var (
	settingsTagPattern  = regexp.MustCompile(`</?([A-Za-z][A-Za-z0-9]*)[^>]*>`)
	settingsVerbPattern = regexp.MustCompile(`%[a-zA-Z]`)
)

// settingsKeys returns every settings_ key of a locale.
func settingsKeys(data map[string]any) map[string]struct{} {
	keys := make(map[string]struct{})
	for key := range data {
		if strings.HasPrefix(key, settingsKeyPrefix) {
			keys[key] = struct{}{}
		}
	}
	return keys
}

// TestSettingsLocaleKeys guards every settings_ string across all 8 locales. make
// check-translations only sees keys that are literal GetString arguments, so it cannot
// catch a key that is empty, too long for the layout, carrying markup it should not or a
// renamed placeholder.
func TestSettingsLocaleKeys(t *testing.T) {
	english := loadStaffLocale(t, "en")
	englishKeys := settingsKeys(english)
	if len(englishKeys) == 0 {
		t.Fatal("en.yml has no settings_ keys")
	}

	for _, lang := range staffLocales {
		t.Run(lang, func(t *testing.T) {
			data := loadStaffLocale(t, lang)
			keys := settingsKeys(data)

			var failures []string
			for key := range keys {
				if _, ok := settingsLocaleLimits[key]; !ok {
					failures = append(failures, fmt.Sprintf("%s: the limits table has no row for %s", lang, key))
				}
			}
			for key := range settingsLocaleLimits {
				if _, ok := keys[key]; !ok {
					failures = append(failures, fmt.Sprintf("%s: missing key %s", lang, key))
				}
			}

			for key, limit := range settingsLocaleLimits {
				value, ok := data[key]
				if !ok {
					continue
				}
				text, isString := value.(string)
				if !isString || strings.TrimSpace(text) == "" {
					failures = append(failures, fmt.Sprintf("%s: empty or non-string value for %s", lang, key))
					continue
				}

				ceiling := limit.other
				if lang == "en" {
					ceiling = limit.max
				}
				if runes := utf8.RuneCountInString(text); runes > ceiling {
					failures = append(failures, fmt.Sprintf("%s: %s has %d characters, ceiling %d", lang, key, runes, ceiling))
				}

				englishText, _ := english[key].(string)
				want := staffPlaceholders(englishText)
				if got := staffPlaceholders(text); !slices.Equal(got, want) {
					failures = append(failures, fmt.Sprintf("%s: %s has placeholders %v, en.yml has %v", lang, key, got, want))
				}

				if settingsVerbPattern.MatchString(text) {
					failures = append(failures, fmt.Sprintf("%s: %s holds a printf verb", lang, key))
				}

				open := map[string]int{}
				for _, match := range settingsTagPattern.FindAllStringSubmatch(text, -1) {
					tag := strings.ToLower(match[1])
					if tag != "b" && tag != "code" {
						failures = append(failures, fmt.Sprintf("%s: %s uses the tag <%s>, only b and code are allowed", lang, key, tag))
						continue
					}
					if strings.HasPrefix(match[0], "</") {
						open[tag]--
					} else {
						open[tag]++
					}
				}
				for tag, balance := range open {
					if balance != 0 {
						failures = append(failures, fmt.Sprintf("%s: %s has unbalanced <%s> tags", lang, key, tag))
					}
				}
			}

			for _, key := range settingsAlertKeys {
				text, _ := data[key].(string)
				if strings.ContainsAny(text, "<>") {
					failures = append(failures, fmt.Sprintf("%s: alert key %s holds markup", lang, key))
				}
				if runes := utf8.RuneCountInString(text); runes > settingsAlertMaxRunes {
					failures = append(failures, fmt.Sprintf("%s: alert key %s has %d characters, Telegram allows %d", lang, key, runes, settingsAlertMaxRunes))
				}
			}

			failures = append(failures, settingsAIAlertFailures(t, lang, data)...)

			sort.Strings(failures)
			for _, failure := range failures {
				t.Error(failure)
			}
		})
	}
}

// settingsAIAlertFailures renders the AI rule's refused-press alert the way the gate sends it,
// with the longest translated rule name of the language as {rule}, and holds it to Telegram's
// 200 (the template check alone would not count the name).
func settingsAIAlertFailures(t *testing.T, lang string, data map[string]any) []string {
	t.Helper()
	template, ok := data["settings_mreq_here_ai"].(string)
	if !ok {
		// A missing key is already reported by the coverage check.
		return nil
	}
	longest := ""
	for key, value := range data {
		name, _ := value.(string)
		if strings.HasPrefix(key, "settings_mreq_rule_") && utf8.RuneCountInString(name) > utf8.RuneCountInString(longest) {
			longest = name
		}
	}
	rendered := strings.ReplaceAll(template, "{rule}", longest)
	if runes := utf8.RuneCountInString(rendered); runes > settingsAlertMaxRunes {
		return []string{fmt.Sprintf("%s: settings_mreq_here_ai rendered with the longest rule name has %d characters, Telegram allows %d", lang, runes, settingsAlertMaxRunes)}
	}
	return nil
}

// settingsLocaleString reads one string value of a locale and fails the test when it is
// missing or not a string.
func settingsLocaleString(t *testing.T, lang string, data map[string]any, key string) string {
	t.Helper()
	text, ok := data[key].(string)
	if !ok {
		t.Fatalf("%s: %s is missing or not a string", lang, key)
	}
	return text
}

// TestSettingsLabelLengths holds the composite buttons to the UI-SPEC sizing checks, in
// code points. A two-column grid button (the page's icon, a space and its name) is at most
// 20; the Access toggle rendered with its state (a check or cross icon and the language's
// On or Off word, the longer of the two) is at most 40; the Groups button is at most 18; and a
// choice-row button (a check mark and the option) is at most 13 in English and 15 in the
// others. The Phase 9 ceiling for state inside the Main button no longer applies: state
// moved to the status block of the Main page (UI-SPEC "Changes to Phase 9 rules"). The icons
// are the code constants of the modules, written literally here because xenobot/i18n cannot
// import xenobot/modules.
func TestSettingsLabelLengths(t *testing.T) {
	const (
		gridMax        = 20
		accessToggle   = 40
		groupsButton   = 18
		choiceMaxOther = 15
		choiceMaxEn    = 13
		// editorCellMax is the ceiling of a half-width switch cell rendered with its icon alone.
		editorCellMax = 20
	)
	type gridPage struct {
		icon string
		page string
	}
	pages := []gridPage{
		{"🛡", "settings_page_protection"},
		{"👥", "settings_page_staff"},
		{"🔒", "settings_page_lockdown"},
		{"🧩", "settings_page_captcha"},
		{"🌊", "settings_page_antiflood"},
		{"🔑", "settings_page_access"},
		{"🎉", "settings_page_welcome"},
		{"👋", "settings_page_goodbye"},
		{"📜", "settings_page_rules"},
		{"🛂", "settings_page_mreq"},
		{"🎛", "settings_page_advanced"},
		{"📋", "settings_page_copy"},
		{"💾", "settings_page_backup"},
		{"🧹", "settings_page_del"},
		{"🚩", "settings_page_warns"},
		{"⚖️", "settings_page_moddefaults"},
		{"🪜", "settings_page_esc"},
		{"🔘", "settings_page_switches"},
		{"🧠", "settings_page_aispam"},
		{"🌐", "settings_page_lang"},
		{"🧾", "settings_page_log"},
		{"🎭", "settings_page_anon"},
		{"🔐", "settings_page_locks"},
		{"🏷", "settings_page_reasons"},
		{"🔤", "settings_page_blacklist"},
		{"🔁", "settings_page_filters"},
		{"📝", "settings_page_notes"},
		{"🚷", "settings_page_fwdblock"},
		{"👍", "settings_page_reactions"},
		{"📨", "settings_page_msgs"},
		{"🕒", "settings_page_tz"},
		{"🗨", "settings_page_chat"},
		{"✨", "settings_page_presence"},
		// The half-width buttons of the Protection page whose name is not a page's own.
		{"🌱", "settings_prot_repeat"},
		{"🌱", "settings_prot_newcomers"},
		{"🧠", "settings_prot_ai"},
		{"🔤", "settings_prot_disguised"},
	}
	options := []string{
		"settings_opt_math", "settings_opt_text", "settings_opt_turnstile",
		"settings_opt_kick", "settings_opt_ban", "settings_opt_mute",
		// The Member requirements rule screen's Off and Warn choices (Phase 13).
		"settings_state_off_plain", "settings_opt_warn",
		// The Deletion row screens' choices (Phase 16): Keep, Delete now and the six delay labels.
		"settings_del_state_keep", "settings_del_state_now", "settings_del_delay_10s", "settings_del_delay_1m",
		"settings_del_delay_10m", "settings_del_delay_1h", "settings_del_delay_6h", "settings_del_delay_24h",
		// The Member messages row screens' new choices (Phase 17): On and the three new delay labels.
		"settings_del_state_on", "settings_del_delay_30s", "settings_del_delay_5m", "settings_del_delay_15m",
	}
	// The Deletion page's list cells (Phase 16, UI-SPEC check 2): a state icon, one space and the
	// name, so every name is at most 18 code points whichever icon the row shows.
	deletionNames := []string{
		"settings_del_sec_service", "settings_del_sec_bot",
		"settings_del_svc_joined", "settings_del_svc_left", "settings_del_svc_photo", "settings_del_svc_title",
		"settings_del_svc_pinned", "settings_del_svc_video", "settings_del_svc_forum", "settings_del_svc_boost",
		"settings_del_svc_timer", "settings_del_svc_background", "settings_del_svc_gifts", "settings_del_svc_other",
		"settings_del_bot_welcome", "settings_del_bot_goodbye", "settings_del_bot_rules", "settings_del_bot_auto",
		"settings_del_bot_manual",
		// The Member messages section and its three rows (Phase 17, UI-SPEC check 2).
		"settings_del_sec_member", "settings_del_mem_commands", "settings_del_mem_edited", "settings_del_mem_self",
	}
	deletionIcons := []string{"➖", "🗑", "⏳", "💬"}
	// The Locks page's cells (Phase 18, UI-SPEC check C18-2): the lock icon, one space and the
	// name, so every lock name is at most 18 code points; the Log channel's six category names
	// are drawn with the check or the cross.
	lockNames := []string{
		"settings_lock_sticker",
		"settings_lock_gif",
		"settings_lock_photo",
		"settings_lock_video",
		"settings_lock_videonote",
		"settings_lock_voice",
		"settings_lock_audio",
		"settings_lock_document",
		"settings_lock_contact",
		"settings_lock_location",
		"settings_lock_game",
		"settings_lock_url",
		"settings_lock_forward",
		"settings_lock_rtl",
		"settings_lock_anonchannel",
		"settings_lock_bots",
		"settings_lock_messages",
		"settings_lock_comments",
		"settings_lock_media",
		"settings_lock_other",
		"settings_lock_previews",
		"settings_lock_all",
	}
	lockIcons := []string{"🔒", "🔓"}
	logCategoryNames := []string{
		"settings_log_cat_settings", "settings_log_cat_admin", "settings_log_cat_user",
		"settings_log_cat_reports", "settings_log_cat_automated", "settings_log_cat_chat",
		"settings_log_cat_names", "settings_log_cat_messages",
	}
	// The full-width toggles of the Switches, Anonymous admins, Manual defaults, and Presence pages:
	// each is rendered with the check or cross icon and the language's longer On or Off word.
	phase18Toggles := []string{
		"settings_btn_sw_reports", "settings_btn_sw_approve", "settings_btn_sw_aipage", "settings_btn_as_pictures", "settings_btn_as_voice", "settings_btn_as_learn", "settings_btn_as_abuse",
		"settings_btn_anon_toggle", "settings_btn_moddef_reason",
		"settings_btn_pr_consensus", "settings_btn_pr_retract",
		"settings_btn_pr_cat", "settings_btn_ph_enabled",
		"settings_btn_rct_wb", "settings_btn_rct_cap",
		"settings_btn_pc_ambient", "settings_btn_pc_vocative", "settings_btn_pc_pmbrief",
		"settings_btn_pc_referendum", "settings_btn_pc_inspect",
		// The Remembers sub-page's two switches (Phase 38).
		"settings_btn_pm_lore", "settings_btn_pm_followups", "settings_btn_pm_room",
		// The Gestures sub-page's four switches (Phase 39, Phase 45 moved morning/night to pi).
		"settings_btn_pa_translate", "settings_btn_pa_remind", "settings_btn_pa_highlight",
		"settings_btn_pa_media",
		// Phase 45 full-width toggles on pc, ps, pe, and pi.
		"settings_btn_pc_floor", "settings_btn_ps_media", "settings_btn_pe_drop", "settings_btn_pi_digest",
		// Phase 47 full-width toggles on the Community & Birthdays sub-page.
		"settings_btn_cb_milestones", "settings_btn_cb_welcomeback",
		// The Holidays switch.
		"settings_btn_hd_toggle",
	}
	// The full-width toggles that carry the state icon alone in place of {state} (Phase 21, plan 21-07: an event
	// screen's Silent switch).
	iconToggles := []string{
		"settings_btn_msg_silent", "settings_btn_msg_pm", "settings_btn_msg_pm_details", "settings_btn_msg_pm_log",
		// The AI spam notice's Notice switch (Phase 24, plan 24-04).
		"settings_btn_msg_notice",
		// The Messages hub's Plain tone switch (Phase 29, TUNE-08).
		"settings_btn_msg_plain_tone",
	}
	// The full-width buttons whose label is the whole button (Phase 22, plan 22-04: the event screen's row that
	// opens the private copy), at most 40 code points.
	fullWidthLabels := []string{
		"settings_btn_msg_pm_open", "settings_btn_moddef_dur_off", "settings_btn_chat_presence", "settings_btn_chat_authority",
		"settings_btn_ph_unlink",
		// The Gestures sub-page's media row, Rituals & Digest row, media screen's Add, and Rituals topic unlink.
		"settings_btn_pa_media_list", "settings_btn_pa_rituals", "settings_btn_pe_add", "settings_btn_pi_unlink",
		// Phase 47: the Room & catch-up row that opens Community & Birthdays.
		"settings_btn_pc_community",
		// The Rituals & Digest row that opens Holidays.
		"settings_btn_pi_holidays",
		// Phase 48: the Speaking up row that opens Avoided phrases, the list's Add and the entry's Delete.
		"settings_btn_pv_open", "settings_btn_pv_add", "settings_btn_pv_delete",
	}
	// The editor's two-column buttons (UI-SPEC rows 28 to 38): at most 20 code points as
	// written, icon included.
	editorButtons := []string{
		"settings_btn_edit_set_text", "settings_btn_edit_set_media", "settings_btn_edit_set_buttons",
		"settings_btn_edit_remove_text", "settings_btn_edit_remove_media", "settings_btn_edit_remove_buttons",
		"settings_btn_edit_preview_text", "settings_btn_edit_preview_media", "settings_btn_edit_preview_buttons",
		"settings_btn_edit_full_preview", "settings_btn_edit_cancel",
		// Phase 48: the Avoided phrases entry screen's action choices (also drawn with the check mark prefix).
		"settings_pv_action_cut", "settings_pv_action_retry", "settings_pv_action_silent",
		// The Blacklist list page's Action button (Phase 19, UI-SPEC check C19-2).
		"settings_btn_bl_action",
		// The Blacklist list page's Add button (Phase 19, UI-SPEC check C19-2).
		"settings_btn_bl_add",
		// The Filters list page's Add button (Phase 19, UI-SPEC check C19-2).
		"settings_btn_flt_add",
		// The Notes list page's Add button (Phase 19, UI-SPEC check C19-2).
		"settings_btn_notes_add",
		// The Manual defaults page's two-column buttons (Phase 27, plan 27-05).
		"settings_btn_moddef_ban_dur", "settings_btn_moddef_mute_dur",
		"settings_btn_moddef_appeal_set", "settings_btn_moddef_appeal_remove",
		// The Reason shortcuts list page's Add button (Phase 27, plan 27-06).
		"settings_btn_rsn_add",
		// The Lorebook list and entry page two-column buttons (Phase 49, Tasks 10-11).
		"settings_btn_lb_add",
		"settings_btn_lb_keys", "settings_btn_lb_secondary", "settings_btn_lb_delete",
		// The Copy settings confirm card's Yes button (Phase 29, plan 29-05).
		"settings_btn_copy_yes",
		// The Backup page's action and two-tap confirm buttons (Phase 30, plan 30-04).
		"settings_btn_bkp_all", "settings_btn_bkp_none",
		"settings_btn_bkp_export", "settings_btn_bkp_import", "settings_btn_bkp_reset",
		"settings_btn_bkp_import_yes", "settings_btn_bkp_reset_yes",
		// The Reactions page's Options button (Phase 33, COMM-01).
		"settings_btn_rct_opts",
		// The Presence page's shared row (Phase 36): Room & catch-up and Personality, and the Personality
		// sub-page's two-column list buttons.
		"settings_btn_pr_room", "settings_btn_pr_personality",
		"settings_btn_pf_topics", "settings_btn_pf_names", "settings_btn_pf_clear",
		// The Speaking up sub-page's two-column list buttons and the Personality page's new row (Phase 37).
		"settings_btn_ps_topics", "settings_btn_ps_card", "settings_btn_pf_speaking", "settings_btn_pf_days",
		// The Personality page's Lorebook/Remembers row and the Remembers sub-page buttons (Phase 38, Phase 49).
		"settings_btn_pf_lorebook", "settings_btn_pf_remembers", "settings_btn_pm_clear", "settings_btn_pm_view",
		// The Presence page's archive row became two half-width cells (Phase 39): the shortened archive
		// button and the Gestures button.
		"settings_btn_pr_archive", "settings_btn_pr_gestures",
	}
	// The Backup page's 22 exportable module cells (Phase 30, updated Phase 33 with presence and Phase 49 with lorebook): each is drawn with
	// ✅ or ⬜ plus a space and its human-readable backup_module_<name> label (<= 20 code points).
	backupModuleKeys := []string{
		"backup_module_admin", "backup_module_antiflood", "backup_module_antiraid", "backup_module_approvals",
		"backup_module_blacklists", "backup_module_captcha", "backup_module_connections", "backup_module_disabling",
		"backup_module_filters", "backup_module_greetings", "backup_module_locks", "backup_module_notes",
		"backup_module_pins", "backup_module_reactions", "backup_module_reports", "backup_module_rules",
		"backup_module_warns", "backup_module_federations", "backup_module_logchannels", "backup_module_messages",
		"backup_module_presence", "backup_module_lorebook", "backup_module_newcomers",
	}
	// The editor's half-width switch cells (Phase 12, UI-SPEC check 2): the template with
	// {state} replaced by the icon alone is at most 20 code points, so a name is at most 18.
	editorCells := []string{
		"settings_btn_edit_switch_welcome", "settings_btn_edit_switch_goodbye", "settings_btn_edit_switch_clean",
		"settings_btn_edit_switch_below", "settings_btn_edit_switch_once",
		// The Conversations page's memories cell, which shares a row with the Presence shortcut (Phase 36).
		"settings_btn_chat_memory",
		// The Conversations page's Phase 50 pair cells: recall beside the log toggle, pictures beside memory.
		"settings_btn_chat_recall", "settings_btn_chat_captions",
		// The Rituals & Digest sub-page's morning/night toggles (Phase 45, paired with hour buttons).
		"settings_btn_pa_morning", "settings_btn_pa_night",
	}
	// The Member requirements rule cells carry the rule's punishment icon in place of {state}
	// (Phase 13, UI-SPEC check 2); the two switch cells carry the check mark or the cross.
	mreqRuleCells := []string{
		"settings_btn_mreq_lastname", "settings_btn_mreq_username", "settings_btn_mreq_russian",
		"settings_btn_mreq_arabic", "settings_btn_mreq_chinese", "settings_btn_mreq_photo",
		"settings_btn_mreq_channel", "settings_btn_mreq_ai",
	}
	mreqRuleIcons := []string{"❌", "❗", "👢", "⛔", "🔇"}
	mreqSwitchCells := []string{"settings_btn_mreq_switch_join", "settings_btn_mreq_switch_delete"}
	// The Messages page's cells (Phase 21, plan 21-06): the family cell and the seven event cells, each
	// its icon, one space and its name, at most 20 code points.
	messageCells := []struct{ icon, key string }{
		{"🔨", "settings_msg_fam_manual"},
		{"🚫", "settings_msg_ev_ban"}, {"⏳", "settings_msg_ev_tban"}, {"👢", "settings_msg_ev_kick"},
		{"🔇", "settings_msg_ev_mute"}, {"🔕", "settings_msg_ev_tmute"}, {"🔓", "settings_msg_ev_unban"},
		{"🔊", "settings_msg_ev_unmute"},
		// The Automatic family (Phase 23, plan 23-03): its cell and its five event cells.
		{"🤖", "settings_msg_fam_auto"},
		{"🚩", "settings_msg_ev_warn"}, {"⛔", "settings_msg_ev_warnlimit"}, {"🌊", "settings_msg_ev_flood"},
		{"🔤", "settings_msg_ev_blacklist"}, {"🚷", "settings_msg_ev_fwdblock"},
		// Phase 24 (plan 24-04): the failed captcha and the AI spam notice in the Automatic family, then the Member
		// requirements family's cell and its four event cells.
		{"🧩", "settings_msg_ev_captcha"}, {"🧠", "settings_msg_ev_aispam"},
		// The forward blocklist's deletion notice, the Automatic family's eighth cell.
		{"🗑", "settings_msg_ev_fwddelete"},
		{"🛂", "settings_msg_fam_mreq"},
		{"❗", "settings_msg_ev_mreqwarn"}, {"👢", "settings_msg_ev_mreqkick"}, {"⛔", "settings_msg_ev_mreqban"},
		{"🔇", "settings_msg_ev_mreqmute"},
		// Phase 25 (plan 25-03): the Lockdown family's cell and its five event cells.
		{"🚨", "settings_msg_fam_lockdown"},
		{"🔒", "settings_msg_ev_lockdown"}, {"👥", "settings_msg_ev_lockjoin"}, {"💬", "settings_msg_ev_lockflood"},
		{"🧠", "settings_msg_ev_lockai"}, {"🔓", "settings_msg_ev_locklift"},
	}

	for _, lang := range staffLocales {
		t.Run(lang, func(t *testing.T) {
			data := loadStaffLocale(t, lang)
			choiceMax := choiceMaxOther
			if lang == "en" {
				choiceMax = choiceMaxEn
			}

			for _, page := range pages {
				label := page.icon + " " + settingsLocaleString(t, lang, data, page.page)
				if runes := utf8.RuneCountInString(label); runes > gridMax {
					t.Errorf("%s: grid label %q has %d characters, ceiling %d", lang, label, runes, gridMax)
				}
			}

			toggle := settingsLocaleString(t, lang, data, "settings_btn_access_toggle")
			for _, state := range []struct{ icon, key string }{
				{"✅ ", "common_status_on"},
				{"❌ ", "common_status_off"},
			} {
				rendered := strings.ReplaceAll(toggle, "{state}", state.icon+settingsLocaleString(t, lang, data, state.key))
				if runes := utf8.RuneCountInString(rendered); runes > accessToggle {
					t.Errorf("%s: Access toggle %q has %d characters, ceiling %d", lang, rendered, runes, accessToggle)
				}
			}

			groups := settingsLocaleString(t, lang, data, "settings_btn_groups")
			if runes := utf8.RuneCountInString(groups); runes > groupsButton {
				t.Errorf("%s: Groups button %q has %d characters, ceiling %d", lang, groups, runes, groupsButton)
			}

			for _, key := range editorButtons {
				label := settingsLocaleString(t, lang, data, key)
				if runes := utf8.RuneCountInString(label); runes > gridMax {
					t.Errorf("%s: editor button %q (%s) has %d characters, ceiling %d", lang, label, key, runes, gridMax)
				}
			}

			for _, key := range backupModuleKeys {
				name := settingsLocaleString(t, lang, data, key)
				if strings.TrimSpace(name) == "" {
					t.Errorf("%s: backup module label %s is empty", lang, key)
				}
				for _, icon := range []string{"✅", "⬜"} {
					label := icon + " " + name
					if runes := utf8.RuneCountInString(label); runes > gridMax {
						t.Errorf("%s: backup module cell %q (%s) has %d characters, ceiling %d", lang, label, key, runes, gridMax)
					}
				}
			}

			for _, key := range editorCells {
				template := settingsLocaleString(t, lang, data, key)
				for _, icon := range []string{"✅", "❌"} {
					rendered := strings.ReplaceAll(template, "{state}", icon)
					if runes := utf8.RuneCountInString(rendered); runes > editorCellMax {
						t.Errorf("%s: editor cell %q (%s) has %d characters, ceiling %d", lang, rendered, key, runes, editorCellMax)
					}
				}
			}

			for _, group := range []struct {
				keys  []string
				icons []string
			}{
				{mreqRuleCells, mreqRuleIcons},
				{mreqSwitchCells, []string{"✅", "❌"}},
			} {
				for _, key := range group.keys {
					template := settingsLocaleString(t, lang, data, key)
					for _, icon := range group.icons {
						rendered := strings.ReplaceAll(template, "{state}", icon)
						if runes := utf8.RuneCountInString(rendered); runes > editorCellMax {
							t.Errorf("%s: requirements cell %q (%s) has %d characters, ceiling %d", lang, rendered, key, runes, editorCellMax)
						}
					}
				}
			}

			for _, key := range deletionNames {
				for _, icon := range deletionIcons {
					label := icon + " " + settingsLocaleString(t, lang, data, key)
					if runes := utf8.RuneCountInString(label); runes > gridMax {
						t.Errorf("%s: Deletion cell %q (%s) has %d characters, ceiling %d", lang, label, key, runes, gridMax)
					}
				}
			}

			for _, cell := range messageCells {
				label := cell.icon + " " + settingsLocaleString(t, lang, data, cell.key)
				if runes := utf8.RuneCountInString(label); runes > gridMax {
					t.Errorf("%s: Messages cell %q (%s) has %d characters, ceiling %d", lang, label, cell.key, runes, gridMax)
				}
			}

			for _, key := range lockNames {
				for _, icon := range lockIcons {
					label := icon + " " + settingsLocaleString(t, lang, data, key)
					if runes := utf8.RuneCountInString(label); runes > gridMax {
						t.Errorf("%s: Locks cell %q (%s) has %d characters, ceiling %d", lang, label, key, runes, gridMax)
					}
				}
			}

			for _, key := range logCategoryNames {
				for _, icon := range []string{"✅", "❌"} {
					label := icon + " " + settingsLocaleString(t, lang, data, key)
					if runes := utf8.RuneCountInString(label); runes > gridMax {
						t.Errorf("%s: Log channel cell %q (%s) has %d characters, ceiling %d", lang, label, key, runes, gridMax)
					}
				}
			}

			// The Language grid shows every language in its own words, so each file's own flag and
			// name are the cell, plain and marked (UI-SPEC M36).
			cell := settingsLocaleString(t, lang, data, "language_flag") + " " + settingsLocaleString(t, lang, data, "language_name")
			for _, label := range []string{cell, "✅ " + settingsLocaleString(t, lang, data, "language_name")} {
				if runes := utf8.RuneCountInString(label); runes > gridMax {
					t.Errorf("%s: Language cell %q has %d characters, ceiling %d", lang, label, runes, gridMax)
				}
			}

			for _, key := range phase18Toggles {
				template := settingsLocaleString(t, lang, data, key)
				for _, state := range []struct{ icon, key string }{
					{"✅ ", "common_status_on"},
					{"❌ ", "common_status_off"},
				} {
					rendered := strings.ReplaceAll(template, "{state}", state.icon+settingsLocaleString(t, lang, data, state.key))
					if runes := utf8.RuneCountInString(rendered); runes > accessToggle {
						t.Errorf("%s: toggle %q (%s) has %d characters, ceiling %d", lang, rendered, key, runes, accessToggle)
					}
				}
			}

			// The Personality sub-page's frequency buttons (Phase 36): each is drawn with every frequency word
			// in place of {freq}, at most the full-width ceiling, and the four words are distinct plain words.
			freqWords := make([]string, 0, 4)
			for _, key := range []string{"settings_pf_freq_off", "settings_pf_freq_rare", "settings_pf_freq_normal", "settings_pf_freq_often"} {
				word := settingsLocaleString(t, lang, data, key)
				if strings.TrimSpace(word) == "" || slices.Contains(freqWords, word) {
					t.Errorf("%s: frequency word %s is empty or repeats another: %q", lang, key, word)
				}
				freqWords = append(freqWords, word)
			}
			for _, key := range []string{"settings_btn_pf_text", "settings_btn_pf_sticker", "settings_btn_pf_photo"} {
				template := settingsLocaleString(t, lang, data, key)
				for _, word := range freqWords {
					rendered := strings.ReplaceAll(template, "{freq}", word)
					if runes := utf8.RuneCountInString(rendered); runes > accessToggle {
						t.Errorf("%s: frequency button %q (%s) has %d characters, ceiling %d", lang, rendered, key, runes, accessToggle)
					}
				}
			}

			// The Speaking up sub-page's cycle buttons (Phase 37): each is drawn with every word of its cycle in place
			// of its placeholder, at most the full-width ceiling, and the words of a cycle are distinct plain words.
			for _, cycle := range []struct {
				button, param string
				words         []string
			}{
				{"settings_btn_ps_chime", "{mode}", []string{"settings_ps_chime_off", "settings_ps_chime_rare", "settings_ps_chime_sometimes", "settings_ps_chime_often"}},
				{"settings_btn_ps_tone", "{tone}", []string{"settings_ps_tone_deadpan", "settings_ps_tone_warm", "settings_ps_tone_playful", "settings_ps_tone_formal"}},
				{"settings_btn_ps_voice", "{state}", []string{"common_status_on", "common_status_off"}},
			} {
				seen := make([]string, 0, len(cycle.words))
				template := settingsLocaleString(t, lang, data, cycle.button)
				for _, wordKey := range cycle.words {
					word := settingsLocaleString(t, lang, data, wordKey)
					if strings.TrimSpace(word) == "" || slices.Contains(seen, word) {
						t.Errorf("%s: %s is empty or repeats another word of its cycle: %q", lang, wordKey, word)
					}
					seen = append(seen, word)
					rendered := strings.ReplaceAll(template, cycle.param, word)
					if runes := utf8.RuneCountInString(rendered); runes > accessToggle {
						t.Errorf("%s: cycle button %q (%s) has %d characters, ceiling %d", lang, rendered, cycle.button, runes, accessToggle)
					}
				}
			}

			for _, key := range fullWidthLabels {
				if runes := utf8.RuneCountInString(settingsLocaleString(t, lang, data, key)); runes > accessToggle {
					t.Errorf("%s: full-width button %s has %d characters, ceiling %d", lang, key, runes, accessToggle)
				}
			}

			for _, key := range iconToggles {
				template := settingsLocaleString(t, lang, data, key)
				for _, icon := range []string{"✅", "❌"} {
					rendered := strings.ReplaceAll(template, "{state}", icon)
					if runes := utf8.RuneCountInString(rendered); runes > accessToggle {
						t.Errorf("%s: toggle %q (%s) has %d characters, ceiling %d", lang, rendered, key, runes, accessToggle)
					}
				}
			}

			// The two Main state words with their largest count: three switches, 22 locks.
			for _, state := range []struct {
				key, n string
				max    int
			}{
				{"settings_state_sw_on", "3", 15},
				{"settings_state_locks_on", "22", 25},
				// A list page's fixed Main state in a group menu (Phase 19): at most 20 in every language.
				{"settings_state_private_only", "", 20},
			} {
				rendered := strings.ReplaceAll(settingsLocaleString(t, lang, data, state.key), "{n}", state.n)
				if runes := utf8.RuneCountInString(rendered); runes > state.max {
					t.Errorf("%s: state word %q (%s) has %d characters, ceiling %d", lang, rendered, state.key, runes, state.max)
				}
			}

			// The Warnings page's timed row and the duration screen's preset cells (Phase 26, plan 26-03): each a
			// half-width cell, at most 20 code points with the check mark.
			for _, key := range []string{"settings_opt_tmute", "settings_opt_tban"} {
				label := "✅ " + settingsLocaleString(t, lang, data, key)
				if runes := utf8.RuneCountInString(label); runes > gridMax {
					t.Errorf("%s: timed cell %q (%s) has %d characters, ceiling %d", lang, label, key, runes, gridMax)
				}
			}
			for _, preset := range []struct{ key, n string }{
				{"staff_act_duration_minutes", "10"}, {"staff_act_duration_hours", "12"},
				{"staff_act_duration_days", "30"}, {"staff_act_duration_weeks", "1"},
			} {
				label := "✅ " + strings.ReplaceAll(settingsLocaleString(t, lang, data, preset.key), "{n}", preset.n)
				if runes := utf8.RuneCountInString(label); runes > gridMax {
					t.Errorf("%s: duration cell %q (%s) has %d characters, ceiling %d", lang, label, preset.key, runes, gridMax)
				}
			}

			// The warn expiry (Phase 26, plan 26-07): the expiry screen's preset cells are half-width, at most 20 code
			// points with the check mark (Off, the days and the weeks the presets read as); the Warnings page's expiry
			// button is full-width, at most 40 with its longest state.
			expiryStates := []string{settingsLocaleString(t, lang, data, "settings_state_off_plain")}
			for _, preset := range []struct{ key, n string }{
				{"staff_act_duration_days", "90"}, {"staff_act_duration_weeks", "2"},
			} {
				expiryStates = append(expiryStates, strings.ReplaceAll(settingsLocaleString(t, lang, data, preset.key), "{n}", preset.n))
			}
			expiryButton := settingsLocaleString(t, lang, data, "settings_btn_warns_expiry")
			for _, state := range expiryStates {
				if runes := utf8.RuneCountInString("✅ " + state); runes > gridMax {
					t.Errorf("%s: expiry cell %q has %d characters, ceiling %d", lang, "✅ "+state, runes, gridMax)
				}
				rendered := strings.ReplaceAll(expiryButton, "{state}", state)
				if runes := utf8.RuneCountInString(rendered); runes > accessToggle {
					t.Errorf("%s: expiry button %q has %d characters, ceiling %d", lang, rendered, runes, accessToggle)
				}
			}

			// The Blacklist page's choice cell (Phase 19, UI-SPEC check C19-2): the check mark and "Delete only"
			// share a half-width cell, so at most 20 code points.
			for _, key := range []string{"settings_bl_opt_none"} {
				label := "✅ " + settingsLocaleString(t, lang, data, key)
				if runes := utf8.RuneCountInString(label); runes > gridMax {
					t.Errorf("%s: choice button %q (%s) has %d characters, ceiling %d", lang, label, key, runes, gridMax)
				}
			}

			for _, key := range options {
				label := "✅ " + settingsLocaleString(t, lang, data, key)
				if runes := utf8.RuneCountInString(label); runes > choiceMax {
					t.Errorf("%s: choice button %q (%s) has %d characters, ceiling %d", lang, label, key, runes, choiceMax)
				}
			}

			// Presence AI reaction 3-wide segmented row (Phase 32, REACT-01): each mode label
			// with the selected "✓ " prefix must stay <= 16 code points so all 3 buttons fit on one row.
			for _, key := range []string{"settings_btn_pr_ai_off", "settings_btn_pr_ai_low", "settings_btn_pr_ai_medium"} {
				label := "✓ " + settingsLocaleString(t, lang, data, key)
				if runes := utf8.RuneCountInString(label); runes > 16 {
					t.Errorf("%s: presence AI segmented button %q (%s) has %d characters, ceiling 16", lang, label, key, runes)
				}
			}

			// Phase 33 half-width Highlights choice cells (<= 20 code points with "✅ " prefix),
			// help module name (<= 14 code points, plain text), and archive jump button (<= 24 code points).
			for _, key := range []string{
				"settings_btn_ph_filter_pos", "settings_btn_ph_filter_all",
				"settings_btn_ph_del_copy", "settings_btn_ph_del_fwd",
			} {
				label := "✅ " + settingsLocaleString(t, lang, data, key)
				if runes := utf8.RuneCountInString(label); runes > gridMax {
					t.Errorf("%s: archive choice button %q (%s) has %d characters, ceiling %d", lang, label, key, runes, gridMax)
				}
			}
			helpName := settingsLocaleString(t, lang, data, "help_module_name_presence")
			if strings.ContainsAny(helpName, "<>") || strings.TrimSpace(helpName) != helpName || utf8.RuneCountInString(helpName) > 14 {
				t.Errorf("%s: help_module_name_presence %q violates plain-text <= 14 rune rule", lang, helpName)
			}
			jumpBtn := settingsLocaleString(t, lang, data, "archive_jump_button")
			if runes := utf8.RuneCountInString(jumpBtn); runes > 24 {
				t.Errorf("%s: archive_jump_button %q has %d characters, ceiling 24", lang, jumpBtn, runes)
			}

			// Phase 45 Rituals & Digest 2-column hour and weekday buttons (<= 20 code points).
			for _, tc := range []struct{ key, hour string }{
				{"settings_btn_pi_morning_hour", "12"},
				{"settings_btn_pi_night_hour", "23"},
				{"settings_btn_pi_digest_hour", "21"},
			} {
				rendered := strings.ReplaceAll(settingsLocaleString(t, lang, data, tc.key), "{hour}", tc.hour)
				if runes := utf8.RuneCountInString(rendered); runes > gridMax {
					t.Errorf("%s: ritual hour button %q (%s) has %d characters, ceiling %d", lang, rendered, tc.key, runes, gridMax)
				}
			}
			// Phase 47 Community & Birthdays half-width cells (<= 20 code points): the birthday switch with
			// each state icon and the greeting hour button at its widest hour.
			for _, icon := range []string{"✅", "❌"} {
				rendered := strings.ReplaceAll(settingsLocaleString(t, lang, data, "settings_btn_cb_birthdays"), "{state}", icon)
				if runes := utf8.RuneCountInString(rendered); runes > gridMax {
					t.Errorf("%s: birthday cell %q has %d characters, ceiling %d", lang, rendered, runes, gridMax)
				}
			}
			hourButton := strings.ReplaceAll(settingsLocaleString(t, lang, data, "settings_btn_cb_birthday_hour"), "{hour}", "12")
			if runes := utf8.RuneCountInString(hourButton); runes > gridMax {
				t.Errorf("%s: birthday hour button %q has %d characters, ceiling %d", lang, hourButton, runes, gridMax)
			}
			for _, code := range []string{"ua", "pl", "de", "cz", "gb", "us", "ca", "fr", "es", "pt", "br"} {
				label := "✅ " + settingsLocaleString(t, lang, data, "settings_hd_country_"+code)
				if runes := utf8.RuneCountInString(label); runes > gridMax {
					t.Errorf("%s: holiday country cell %q has %d characters, ceiling %d", lang, label, runes, gridMax)
				}
			}
			dayTemplate := settingsLocaleString(t, lang, data, "settings_btn_pi_digest_day")
			seenDays := make([]string, 0, 7)
			for d := range 7 {
				dayKey := fmt.Sprintf("settings_pi_day_%d", d)
				day := settingsLocaleString(t, lang, data, dayKey)
				if strings.TrimSpace(day) == "" || slices.Contains(seenDays, day) {
					t.Errorf("%s: %s is empty or duplicates another weekday: %q", lang, dayKey, day)
				}
				seenDays = append(seenDays, day)
				rendered := strings.ReplaceAll(dayTemplate, "{day}", day)
				if runes := utf8.RuneCountInString(rendered); runes > gridMax {
					t.Errorf("%s: digest weekday button %q has %d characters, ceiling %d", lang, rendered, runes, gridMax)
				}
			}
		})
	}
}

// TestSettingsReusedKeyPlaceholders is the privacy check of D-21: a menu opened in a group
// is readable by every member, so the Staff texts the menu reuses must never carry a
// placeholder that could name the Staff Group. They carry none, or {group} (this group).
// Only settings_staff_linked_to and settings_ph_target_linked may hold {staff} or {id}, and
// both are rendered in a private menu only.
func TestSettingsReusedKeyPlaceholders(t *testing.T) {
	noPlaceholder := []string{
		"staff_link_no_staff_group",
		"staff_link_refuse_not_staff_owner",
		"staff_check_failed",
		"staff_unlink_not_linked",
		"staff_unlink_refuse_not_owner",
	}
	groupOnly := []string{
		"staff_link_refuse_not_supergroup",
		"staff_link_refuse_target_is_staff",
		"staff_link_refuse_not_target_owner",
		"staff_link_refuse_already_linked",
		"staff_link_check_failed_group",
		"staff_unlink_refuse_not_group_owner",
		"staff_unlink_check_failed_group",
		"staff_unlink_confirm_prompt",
		"lockdown_alert_lift_ask",
	}

	for _, lang := range staffLocales {
		t.Run(lang, func(t *testing.T) {
			data := loadStaffLocale(t, lang)

			for _, key := range noPlaceholder {
				text := settingsLocaleString(t, lang, data, key)
				if got := staffPlaceholders(text); len(got) != 0 {
					t.Errorf("%s: %s has placeholders %v, want none", lang, key, got)
				}
			}
			for _, key := range groupOnly {
				text := settingsLocaleString(t, lang, data, key)
				if got := staffPlaceholders(text); !slices.Equal(got, []string{"group"}) {
					t.Errorf("%s: %s has placeholders %v, want only [group]", lang, key, got)
				}
			}

			for key, value := range data {
				if !strings.HasPrefix(key, settingsKeyPrefix) || key == "settings_staff_linked_to" || key == "settings_ph_target_linked" {
					continue
				}
				text, _ := value.(string)
				for _, name := range staffPlaceholders(text) {
					// The editor's text prompt lists the literal {id} placeholder of a welcome
					// text as copyable code; it is never filled in (TestSettingsEditLocaleTokens
					// holds it byte-identical), so it cannot name anyone.
					if name == "id" && (key == settingsEditWaitTextKey || key == settingsMsgWaitTextManualKey || key == settingsMsgWaitTextAutoKey ||
						key == settingsMsgWaitTextMreqKey || key == settingsMsgWaitTextLockdownKey) {
						continue
					}
					if name == "staff" || name == "id" {
						t.Errorf("%s: %s holds {%s}, only settings_staff_linked_to may", lang, key, name)
					}
				}
			}
		})
	}
}

// settingsHelpCommands are the commands settings_help_msg must name: /settings itself and
// the commands every menu change is the same as.
var settingsHelpCommands = []string{
	"/settings", "/linkstaff", "/unlinkstaff", "/unlockdown", "/autolockdown", "/captcha",
	"/captchamode", "/captchatime", "/captchaaction", "/setflood", "/setfloodmode", "/delflood",
	"/setwelcome", "/setgoodbye", "/setrules", "/timezone",
}

// TestSettingsHelpFitsOneMessage holds the /help entry of the settings menu to the UI-SPEC
// ceiling (1500 runes in English, 1820 in the others; raised with /timezone, the Reactions page and Protection), to the b tag only, to naming every
// command it stands for, and, with the module help header, to one Telegram message.
func TestSettingsHelpFitsOneMessage(t *testing.T) {
	var failures []string
	for _, lang := range staffLocales {
		data := loadStaffLocale(t, lang)
		help, _ := data["settings_help_msg"].(string)
		header, _ := data["helpers_module_help_header"].(string)
		if strings.TrimSpace(help) == "" {
			failures = append(failures, fmt.Sprintf("%s: settings_help_msg is missing or empty", lang))
			continue
		}

		ceiling := 1820
		if lang == "en" {
			ceiling = 1500
		}
		if runes := utf8.RuneCountInString(help); runes > ceiling {
			failures = append(failures, fmt.Sprintf("%s: settings_help_msg has %d characters, ceiling %d", lang, runes, ceiling))
		}

		for _, match := range settingsTagPattern.FindAllStringSubmatch(help, -1) {
			if tag := strings.ToLower(match[1]); tag != "b" {
				failures = append(failures, fmt.Sprintf("%s: settings_help_msg uses the tag <%s>, only b is allowed", lang, tag))
			}
		}

		for _, command := range settingsHelpCommands {
			if !strings.Contains(help, command) {
				failures = append(failures, fmt.Sprintf("%s: settings_help_msg does not name %s", lang, command))
			}
		}

		// Member requirements have no command (Phase 13): the help says so in English, and in
		// every other language names the page the way the menu does, which ties the two.
		if lang == "en" {
			for _, phrase := range []string{"member requirements", "have no command"} {
				if !strings.Contains(help, phrase) {
					failures = append(failures, fmt.Sprintf("en: settings_help_msg does not contain %q", phrase))
				}
			}
		} else if page, _ := data["settings_page_mreq"].(string); page == "" || !strings.Contains(strings.ToLower(help), strings.ToLower(page)) {
			failures = append(failures, fmt.Sprintf("%s: settings_help_msg does not name the page %q", lang, page))
		}

		total := lockdownHelpLength(strings.ReplaceAll(header, "%s", "Settings")) + lockdownHelpLength(help)
		t.Logf("%s: help %d of %d UTF-16 units, headroom %d", lang, total, lockdownHelpTelegramLimit, lockdownHelpTelegramLimit-total)
		if total > lockdownHelpTelegramLimit {
			failures = append(failures, fmt.Sprintf("%s: help header and settings_help_msg are %d characters, over Telegram's %d", lang, total, lockdownHelpTelegramLimit))
		}
	}
	sort.Strings(failures)
	for _, failure := range failures {
		t.Error(failure)
	}
}

// settingsEditWaitTextKey is the Welcome and Goodbye text prompt, the one settings_ string
// that carries the literal {id} placeholder.
const settingsEditWaitTextKey = "settings_edit_wait_text"

// settingsMsgWaitTextManualKey is the text prompt of the manual family's event messages, which lists the
// literal {id} placeholder too.
const settingsMsgWaitTextManualKey = "settings_msg_wait_text_manual"

// settingsMsgManualLiteralTokens are the placeholders the manual family's text prompt shows as copyable code:
// the Welcome ones an event fills for the punished member and the group, and the event's own.
var settingsMsgManualLiteralTokens = []string{
	"<code>{first}</code>", "<code>{last}</code>", "<code>{fullname}</code>", "<code>{username}</code>",
	"<code>{mention}</code>", "<code>{id}</code>", "<code>{chatname}</code>", "<code>{admin}</code>",
	"<code>{reason}</code>", "<code>{duration}</code>", "<code>{until}</code>", "<code>{rules}</code>",
}

// settingsMsgWaitTextAutoKey is the text prompt of the Automatic family's event messages (Phase 23).
const settingsMsgWaitTextAutoKey = "settings_msg_wait_text_auto"

// settingsMsgAutoLiteralTokens are the placeholders the Automatic family's text prompt shows as copyable code: the
// Welcome ones an event fills for the punished member and the group, and the automatic events' own.
var settingsMsgAutoLiteralTokens = []string{
	"<code>{first}</code>", "<code>{last}</code>", "<code>{fullname}</code>", "<code>{username}</code>",
	"<code>{mention}</code>", "<code>{id}</code>", "<code>{chatname}</code>", "<code>{admin}</code>",
	"<code>{reason}</code>", "<code>{action}</code>", "<code>{count}</code>", "<code>{limit}</code>", "<code>{rules}</code>",
	// The end of a captcha mute (Phase 24, plan 24-04), and of a timed mute or ban (Phase 26, plan 26-03).
	"<code>{until}</code>",
	// How long a timed mute or ban lasts (Phase 26, plan 26-03).
	"<code>{duration}</code>",
	// The name of the blocked source a forward came from.
	"<code>{bannedsource}</code>",
}

// settingsMsgWaitTextMreqKey is the text prompt of the Member requirements family's event messages (Phase 24).
const settingsMsgWaitTextMreqKey = "settings_msg_wait_text_mreq"

// settingsMsgMreqLiteralTokens are the placeholders the Member requirements family's text prompt shows as copyable code.
var settingsMsgMreqLiteralTokens = []string{
	"<code>{first}</code>", "<code>{last}</code>", "<code>{fullname}</code>", "<code>{username}</code>",
	"<code>{mention}</code>", "<code>{id}</code>", "<code>{chatname}</code>", "<code>{admin}</code>",
	"<code>{reason}</code>", "<code>{action}</code>", "<code>{count}</code>", "<code>{limit}</code>", "<code>{rules}</code>",
}

// settingsMsgWaitTextLockdownKey is the text prompt of the Lockdown family's event messages (Phase 25).
const settingsMsgWaitTextLockdownKey = "settings_msg_wait_text_lockdown"

// settingsMsgLockdownLiteralTokens are the placeholders the Lockdown family's text prompt shows as copyable code (D-30).
var settingsMsgLockdownLiteralTokens = []string{
	"<code>{first}</code>", "<code>{last}</code>", "<code>{fullname}</code>", "<code>{username}</code>",
	"<code>{mention}</code>", "<code>{id}</code>", "<code>{chatname}</code>", "<code>{admin}</code>",
	"<code>{reason}</code>", "<code>{count}</code>", "<code>{window}</code>", "<code>{percent}</code>", "<code>{rules}</code>",
}

// settingsEditLiteralTokens are the welcome-text placeholders and the button syntax the
// editor's prompts show as copyable code. They are never translated, in any language, and
// the translator leaves unknown {name} tokens alone, so each must reach the owner unchanged.
var settingsEditLiteralTokens = []string{
	"<code>{first}</code>", "<code>{last}</code>", "<code>{fullname}</code>", "<code>{username}</code>",
	"<code>{mention}</code>", "<code>{id}</code>", "<code>{count}</code>", "<code>{chatname}</code>",
	"<code>{rules}</code>",
}

const (
	settingsEditButtonExample1 = "<code>[Rules](buttonurl://https://example.com/rules)</code>"
	settingsEditButtonExample2 = "<code>[Chat](buttonurl://https://t.me/example:same)</code>"
	// settingsEditSyntaxExample is the example line of the buttons-syntax refusal (UI-SPEC row 72).
	settingsEditSyntaxExample = "<code>[Name](buttonurl://https://example.com)</code>"
)

// TestSettingsEditLocaleTokens holds the literal tokens of the editor's prompts byte-identical
// in every language, and the real parameters ({max}, {time}, {state}) where the English has
// them. A translated placeholder would ship a prompt that tells the owner to type a token the
// bot never replaces.
func TestSettingsEditLocaleTokens(t *testing.T) {
	type tokenKey struct {
		key    string
		tokens []string
	}
	literal := []tokenKey{
		{"settings_edit_wait_text", settingsEditLiteralTokens},
		{"settings_edit_wait_text_rules", []string{"<code>{first}</code>"}},
		{"settings_edit_wait_buttons", []string{
			settingsEditButtonExample1, settingsEditButtonExample2, "<code>:same</code>",
		}},
		{"settings_edit_hint_rules", []string{"<code>/rules</code>"}},
		{"settings_edit_refuse_buttons_syntax", []string{settingsEditSyntaxExample}},
		{settingsMsgWaitTextManualKey, settingsMsgManualLiteralTokens},
		{settingsMsgWaitTextAutoKey, settingsMsgAutoLiteralTokens},
		{settingsMsgWaitTextMreqKey, settingsMsgMreqLiteralTokens},
		{settingsMsgWaitTextLockdownKey, settingsMsgLockdownLiteralTokens},
	}

	parameters := []tokenKey{
		{"settings_edit_wait_text", []string{"{max}"}},
		{"settings_edit_wait_text_rules", []string{"{max}"}},
		{"settings_edit_wait_footer", []string{"{time}"}},
		{"settings_edit_refuse_too_long_filled", []string{"{n}", "{max}"}},
		{"settings_edit_refuse_media_text_long", []string{"{n}", "{max}"}},
		{"settings_edit_refuse_button_url", []string{"{n}"}},
		{"settings_edit_wait_ended_note", []string{"{part}"}},
		{"settings_edit_state_text_len", []string{"{n}"}},
		{"settings_edit_state_buttons_n", []string{"{n}"}},
		{"settings_edit_line_text", []string{"{state}"}},
		{"settings_edit_line_media", []string{"{state}"}},
		{"settings_edit_line_buttons", []string{"{state}"}},
		{"settings_btn_edit_switch_welcome", []string{"{state}"}},
		{"settings_btn_edit_switch_goodbye", []string{"{state}"}},
		{"settings_btn_edit_switch_clean", []string{"{state}"}},
		{"settings_btn_edit_switch_below", []string{"{state}"}},
		{"settings_btn_edit_switch_once", []string{"{state}"}},
		{"settings_edit_line_below", []string{"{state}"}},
		{"settings_edit_line_once", []string{"{state}"}},
		{"settings_edit_refuse_media_rules_long", []string{"{n}", "{max}"}},
		{"settings_edit_refuse_text_rules_long", []string{"{n}", "{max}"}},
		{"settings_edit_line_welcome", []string{"{state}"}},
		{"settings_edit_line_goodbye", []string{"{state}"}},
		{"settings_edit_line_clean_welcome", []string{"{state}"}},
		{"settings_edit_line_clean_goodbye", []string{"{state}"}},
		{"settings_msg_line_silent", []string{"{state}"}},
		{"settings_btn_msg_silent", []string{"{state}"}},
		{"settings_msg_line_pm", []string{"{state}"}},
		{"settings_btn_msg_pm", []string{"{state}"}},
		{"settings_msg_line_plain_tone", []string{"{state}"}},
		{"settings_btn_msg_plain_tone", []string{"{state}"}},
		{"settings_msg_line_pm_details", []string{"{state}"}},
		{"settings_btn_msg_pm_details", []string{"{state}"}},
		{"settings_msg_line_pm_log", []string{"{state}"}},
		{"settings_btn_msg_pm_log", []string{"{state}"}},
		{settingsMsgWaitTextManualKey, []string{"{max}"}},
		{settingsMsgWaitTextAutoKey, []string{"{max}"}},
		{settingsMsgWaitTextMreqKey, []string{"{max}"}},
		{settingsMsgWaitTextLockdownKey, []string{"{max}"}},
		{"settings_msg_line_notice", []string{"{state}"}},
		{"settings_btn_msg_notice", []string{"{state}"}},
	}

	english := loadStaffLocale(t, "en")
	for _, group := range [][]tokenKey{literal, parameters} {
		for _, entry := range group {
			text := settingsLocaleString(t, "en", english, entry.key)
			for _, token := range entry.tokens {
				if !strings.Contains(text, token) {
					t.Fatalf("en: %s does not carry %q, the test table is out of date", entry.key, token)
				}
			}
		}
	}

	for _, lang := range staffLocales {
		t.Run(lang, func(t *testing.T) {
			data := loadStaffLocale(t, lang)
			for _, group := range [][]tokenKey{literal, parameters} {
				for _, entry := range group {
					text := settingsLocaleString(t, lang, data, entry.key)
					for _, token := range entry.tokens {
						if got, want := strings.Count(text, token), strings.Count(settingsLocaleString(t, "en", english, entry.key), token); got != want {
							t.Errorf("%s: %s carries %q %d times, en.yml %d", lang, entry.key, token, got, want)
						}
					}
				}
			}

			// The prompts for the Welcome and Goodbye text name every placeholder once.
			text := settingsLocaleString(t, lang, data, settingsEditWaitTextKey)
			for _, token := range settingsEditLiteralTokens {
				if strings.Count(text, token) != 1 {
					t.Errorf("%s: %s must carry %q exactly once", lang, settingsEditWaitTextKey, token)
				}
			}
		})
	}
}
