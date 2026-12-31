# Holiday Greetings Implementation Plan

**Goal:** AI-written holiday greetings per group country, at 00:00 for New Year and 09:00 for the rest.
**Spec:** docs/superpowers/specs/2026-12-31-holiday-greetings-design.md
**Architecture:** leaf table package -> presence settings -> prompt -> two job kinds on the existing ritual lane -> a
settings sub-page. No new goroutine pool, drain, handler group or dependency; `main.go` untouched.

## Global constraints
- Follow AGENTS.md. Module `github.com/uasneppy/Xenobot-72`. Tests: `go test -tags testtools -count=1 -run '^X$' ./pkg`.
- Logs carry chat/user IDs and an error class only. No member text, name or greeting in a log line.
- `gocyclo` over 20 and `dupl` fail CI. All 8 locales (en es fr hi id pt ru uk) get every key. HTML in locale texts.
- Every number is a package variable or constant. Comments are short and say why.

## Review focus
- Prepared text, then `/forgetme` before midnight: the greeting is written again without that member.
- Process restarted at 23:59: the first tick after 00:00 still greets, once, over all replicas.
- Country or switch changed between writing and sending: the stored text is not used.
- A holiday slot near a DST change and on 31 December in a zone behind UTC.
- Conversations on but Message log and Daily memory off: a plain greeting, no invented facts.

## Task 1: holiday table (`xenobot/utils/holidays/`, standard library only)
```go
type Holiday struct { Name string; NewYear bool }      // Name is English, for the prompt and tests
var Countries = []string{"ua","pl","de","cz","gb","us","ca","fr","es","pt","br"} // order of the settings page
func Valid(code string) bool
func Name(code string) string                           // English country name for the prompt, "" when unknown
func On(code string, year int, month time.Month, day int) []Holiday  // nil on an ordinary day
```
Easter western = Gregorian computus, UA = Julian computus + 13 days (1900-2099). Festive days:
- all: 1 Jan New Year (NewYear true).
- ua: 8 Mar International Women's Day; Easter; 1 May Labour Day; 3rd Thu May Vyshyvanka Day; Easter+49 Trinity Sunday;
  28 Jun Constitution Day; 15 Jul Ukrainian Statehood Day; 24 Aug Independence Day; 1 Oct Defenders of Ukraine Day;
  6 Dec Saint Nicholas Day; 25 Dec Christmas. (Not 7 Jan, 8/9 May, 14 Oct, Holodomor day.)
- pl: 6 Jan Epiphany (Three Kings); Easter; 1 May Labour Day; 3 May Constitution Day; 15 Aug Polish Armed Forces Day and
  Assumption; 11 Nov Independence Day; 24 Dec Christmas Eve (Wigilia). (Not 1 Nov.)
- de: Easter; 1 May Labour Day; 3 Oct German Unity Day; 6 Dec Saint Nicholas Day; 24 Dec Christmas Eve.
- cz: Easter Monday; 1 May Labour Day; 8 May Liberation Day; 5 Jul Saints Cyril and Methodius Day; 28 Sep Czech Statehood
  Day; 28 Oct Independent Czechoslovak State Day; 17 Nov Struggle for Freedom and Democracy Day; 24 Dec Christmas Eve.
- gb: Easter; 1st Mon May Early May bank holiday; last Mon May Spring bank holiday; 25 Dec Christmas; 26 Dec Boxing Day.
- us: 3rd Mon Jan Martin Luther King Jr. Day; Easter; 19 Jun Juneteenth; 4 Jul Independence Day; 1st Mon Sep Labor Day;
  11 Nov Veterans Day; 4th Thu Nov Thanksgiving; 25 Dec Christmas. (Not Memorial Day.)
- ca: Easter; Monday before 25 May Victoria Day; 1 Jul Canada Day; 1st Mon Sep Labour Day; 2nd Mon Oct Thanksgiving; 25 Dec.
- fr: Easter; 1 May Labour Day; 14 Jul Bastille Day; 15 Aug Assumption; 25 Dec.
- es: 6 Jan Three Kings Day; Easter; 1 May; 12 Oct National Day; 6 Dec Constitution Day; 25 Dec.
- pt: Easter; 25 Apr Freedom Day; 1 May; 10 Jun Portugal Day; 5 Oct Republic Day; 1 Dec Restoration of Independence; 25 Dec.
- br: Easter-47 Carnival; Easter; 1 May; 7 Sep Independence Day; 12 Oct Our Lady of Aparecida and Children's Day;
  15 Nov Republic Day; 20 Nov Black Awareness Day; 25 Dec.
Tests: western Easter 2026-04-05, 2027-03-28, 2028-04-16; Orthodox 2026-04-12, 2027-05-02, 2028-04-16; one dated
assertion per rule kind; the excluded mourning days are nil; two on one day return both; leaf import check.

## Task 2: settings (`migrations/20270103120000_add_holidays.sql`, `xenobot/db/presence/holidays.go`, models, backup)
`chat_presence.holidays_enabled BOOLEAN NOT NULL DEFAULT false`, `holiday_country VARCHAR(2) NOT NULL DEFAULT ''` with a
named inline CHECK `chk_chat_presence_holiday_country` (`holiday_country IN ('', 'ua', ...)` the 11 codes), partial index
`idx_chat_presence_holidays (chat_id) WHERE holidays_enabled`. `presence.Settings.HolidaysEnabled bool`,
`HolidayCountry string` (an unknown stored code reads ""), free msgpack tags, no gorm `default:` on the boolean.
```go
type HolidayChat struct { ChatID int64; Country string; ThreadID int64 }
func SetHolidaysEnabled(ctx context.Context, chatID int64, on bool, by int64) error
func SetHolidayCountry(ctx context.Context, chatID int64, code string, by int64) error // ErrInvalidValue unless holidays.Valid
func ListHolidayChats(ctx context.Context, afterID int64, limit int) ([]HolidayChat, error) // enabled and a country set
```
Portable backup `holidays_enabled`, `holiday_country`, both omitempty, unknown code dropped on import. Migration tests as
the neighbours', the PostgreSQL one listed in the Makefile's integrity target; extend the round-trip tests.

## Task 3: prompt (`xenobot/utils/chatprompt/holiday.go`)
```go
const ( HolidayMaxTokens = 3000; HolidayMaxRunes = 1000 )
type Holiday struct {
    Names []string; Country string; NewYear bool; Year int   // Year is the year that begins
    People []string            // first names to greet, most active first
    Points, Lines, Lore []string // untrusted
}
func HolidayUser(h Holiday) string
```
Code-owned English instruction, then framed untrusted sections (`- `/`| ` lines, `Clean`, `defangAuthority`, as
`DigestUser`), then `ReplyNote`. It says: it is this holiday in this country (New Year: it is 00:00 and year N has just
begun); write one greeting of 600 to 900 characters in the group's language, in character, really warm, dry humour allowed
but never at anybody's cost; greet each listed person by first name with one specific true thing from the material, a
person with nothing specific simply by name in a shared sentence; then everybody else; end with a wish. Never invent;
never mention illness, death, loss, money, breakups, quarrels, politics, anything embarrassing or said in confidence;
if times are hard for the country, at most half a sentence of care, no slogans; no @, links, hashtags, lists or headings;
at most 3 emoji; never say where you know it from. With no People and no material: 200 to 400 characters, no personal detail.

## Task 4: runtime (`xenobot/modules/showsup_holiday.go`)
- `runShowsUpHolidayCycle(ctx, b)` in `showsUpTickOnce` after the birthday cycle; paging through `showsUpNextPage`.
- `holidayDue(now, loc, country) (hs []holidays.Holiday, slot time.Time, ok bool)`: looks at today and tomorrow; slot is
  00:00 when any is NewYear, else 09:00 local; ok while `slot-10m <= now < slot+30m`.
- Kinds `holiday-prep` (before the slot) and `holiday` (from the slot on), `task.day` the holiday's yyyymmdd, dispatched in
  `chatRitualRun`; each takes its own `showsUpRitualClaimKey`, tries through `chatRitualPreflight`.
- Prep writes the text and stores JSON `{country, text, users, messages, made}` under `presenceChatTag+"hol:"+day`, 2 h.
- A tick at most 65 s before the slot arms one `time.AfterFunc` (deduped in memory) that offers the send at the slot;
  the tick after the slot is the fallback after a restart.
- Send: claim; not Staff Group/quiet/lockdown; Conversations on, provider configured, switch on, country unchanged and
  still due (all fresh); stored text only when country matches and `dayJob.takenBack` of its users and messages since
  `made` says nothing was taken back; otherwise write now; `chatRitualSend`; keep it as an own line with About/From.
- Material: log (only `LogEnabled`) last 7 days without anybody forgotten or opted out; People: the 6 with most
  messages who a live `communityMemberLookup` says are in the group, name through `chatprompt.Name` and `lexguard`;
  Lines: newest 60, 6,000 characters (Featherless 30, 3,000) through `showsUpDigestFormatEntry`; Points: fit, not own, not
  taken back, `lexguard`-clean, 30 days or a year, at most 3 about each of People and 8 more, newest first (Featherless
  8 in all), none while messages self-destruct or Daily memory is off; Lore through `showsUpRitualLore`.
- Request built as `chatRitualRequest` (static persona, dynamic block with the holiday's date, tone and card).
Tests use the ritual test toolkit; cover every Review focus line, one winner on two replicas, exact send time by the
timer seam, no private note in any request, logs with IDs only, shutdown.

## Task 5: settings page (`xenobot/modules/settings_presence_holidays.go`), texts, docs
- Page action `yo` (open) from a full-width row of Rituals & Digest above its navigation; controls `yh` (`tg`) and `yc`
  (`st`, a code of `holidays.Countries`); pick other codes if taken. Rows: toggle, countries two to a row, Back and Close.
- On needs Conversations (`settings_ps_need_owner`) and a country (alert `settings_hd_need_country`); Off always works.
- `applyPresenceHolidaysEnabled`, `applyPresenceHolidayCountry` in `presence.go`; the settings audit; `/features` line;
  code guard tests (`TestPhase33Codes` and neighbours), page tests like the Community page's (forged, authority, Staff
  Group, bytes, every locale).
- The page's notice says what goes to the AI provider and that private notes are never used.
- `presence_help_msg`, fact sheet, features.md (en, uk), decisions.md, `make generate-docs`, AGENTS.md.
