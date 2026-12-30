//go:build testtools

package modules

import (
	"encoding/json"
	"fmt"
	"html"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/eventmsg"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/staff"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/media"
)

// The safeguards of the private copies (plan 22-08): every text a private copy job can send is measured against
// Telegram's limits in all 8 languages, the job never makes the handler wait, and no copy, Details view or log line names
// the Staff Group or another group.

// eventPMWorstTitle is a 64-rune group title full of characters the escaper changes, so the escaped title is as long as a
// title can make a text.
var eventPMWorstTitle = strings.Repeat("<&Ж>", 16)

// eventPMWorstReason is a 200-character reason full of characters the escaper changes.
var eventPMWorstReason = strings.Repeat("&<b>", 50)

// eventPMWorstName is a 64-rune member name full of markup, the worst name a log line can mention.
var eventPMWorstName = strings.Repeat("<&Ы>", 16)

// eventPMSpecEvents is every event with a private copy spec, in a fixed order.
func eventPMSpecEvents() []string {
	events := make([]string, 0, len(eventPMSpecs))
	for event := range eventPMSpecs {
		events = append(events, event)
	}
	slices.Sort(events)
	return events
}

// eventPMWantFilled fails when text is empty, longer than limit UTF-16 units, or keeps an unfilled placeholder, a broken
// printf verb or an empty bold pair.
func eventPMWantFilled(t *testing.T, label, text string, limit int) {
	t.Helper()
	if units := panelUTF16Len(text); units == 0 || units > limit {
		t.Errorf("%s is %d UTF-16 units, want 1..%d: %q", label, units, limit, text)
	}
	for _, bad := range []string{"{", "%!", "<b></b>"} {
		if strings.Contains(text, bad) {
			t.Errorf("%s keeps %q: %q", label, bad, text)
		}
	}
}

func TestEventPMTextsFitEveryLocale(t *testing.T) {
	defer raidPosts.wait()
	withRealLocales(t)
	chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: eventPMWorstTitle}
	events := eventPMSpecEvents()
	if len(events) == 0 {
		t.Fatal("no event has a private copy spec, so the sweep proves nothing")
	}
	// Every event with a private copy spec is drawn by a family of the Messages page, which is where its copy is switched
	// on and where the #PM_COPY log line takes the event's name from (restored in plan 24-04, once the Phase 24 events
	// joined the page).
	for _, event := range events {
		if !slices.ContainsFunc(settingsMsgFamilies, func(fam settingsMsgFamily) bool {
			return slices.ContainsFunc(fam.Events, func(ev settingsMsgEvent) bool { return ev.Key == event })
		}) {
			t.Errorf("no family of the Messages page lists the %s event, which has a private copy spec", event)
		}
	}
	until := time.Now().Add(2 * time.Hour)
	escapedName := html.EscapeString(eventPMWorstName)
	mention := logNamed(eventPMMember, eventPMWorstName, "")

	for _, code := range memberReqScreenLanguages {
		t.Run(code, func(t *testing.T) {
			defer raidPosts.wait()
			tr := i18n.MustNewTranslator(code)
			note, _ := tr.GetString("eventmsg_pm_unmute_lockdown")
			if strings.TrimSpace(note) == "" {
				t.Fatal("the unmute lockdown note is empty")
			}
			longestAction := ""
			// The AI spam notice's action is the delete word (Phase 24), so it joins the sweep for the longest word.
			for _, mode := range []string{"warn", "mute", "kick", "ban", "delete"} {
				if word := eventActionWord(tr, mode); len([]rune(word)) > len([]rune(longestAction)) {
					longestAction = word
				}
			}
			for _, event := range events {
				spec, _ := eventPMSpecFor(event)
				// The Automatic family's texts (Phase 23) also fill the count, the limit and the longest action word. The end is
				// filled for every event, not only those the Messages page draws as timed: a text without {until} ignores it and a
				// timed text is at its longest with it, so this is the worst case of each (and it holds for an event whose spec
				// exists before its page cell, as the six Phase 24 events did between plans 24-03 and 24-04).
				values := eventValues{Reason: eventPMWorstReason, Duration: "366 days", Count: 100, Limit: 100, Action: longestAction, Until: until}
				// The default private text with every placeholder filled, then the same text with the lockdown note, which only
				// /unmute adds, measured for every event because a note only adds its own length.
				text := eventPMDefaultText(tr, spec, &chat, values, "", false)
				eventPMWantFilled(t, event+" default", text, 4096)
				// The events whose action can be a timed mute or ban (Phase 26, D-17: the warn limit, the flood, the blacklist
				// and the forward blocklist) end their text with the Until line before the reason when an end is set, and
				// no other event has it.
				untilLine, _ := tr.GetString("eventmsg_pm_until", i18n.TranslationParams{"until": formatChatTime(until, chatClockOf(chat.Id), "02.01.2006 15:04")})
				if spec.UntilLine {
					reasonLine, _ := tr.GetString("eventmsg_pm_reason", i18n.TranslationParams{"reason": html.EscapeString(values.Reason)})
					if !strings.HasSuffix(text, "\n"+untilLine+"\n"+reasonLine) {
						t.Errorf("%s default %q does not end with the Until line and the reason line", event, text)
					}
				} else if strings.Contains(text, untilLine) {
					t.Errorf("%s default %q has an Until line, but its spec has none", event, text)
				}
				if !strings.Contains(text, staffDisplayTitle(eventPMWorstTitle)) {
					t.Errorf("%s default %q does not name the group", event, text)
				}
				// A requirement event's reason is the phrases of the broken rules (Phase 24, D-14): its worst real reason is
				// all eight, measured beside the 200-character one.
				if slices.ContainsFunc(settingsMsgReqEvents, func(ev settingsMsgEvent) bool { return ev.Key == event }) {
					rules := values
					rules.Reason = memberReqRulesText(tr, mreqAllRulesMask())
					text := eventPMDefaultText(tr, spec, &chat, rules, "", false)
					eventPMWantFilled(t, event+" default with every rule", text, 4096)
					if !strings.Contains(text, html.EscapeString(rules.Reason)) {
						t.Errorf("%s default %q does not list every broken rule", event, text)
					}
				}
				withNote := eventPMDefaultText(tr, spec, &chat, values, note, false)
				eventPMWantFilled(t, event+" default with the lockdown note", withNote, 4096)
				if !strings.HasSuffix(withNote, "\n"+note) {
					t.Errorf("%s default with the note %q does not end with the note", event, withNote)
				}

				for _, outcome := range []pmCopyOutcome{pmCopyBlocked, pmCopyRefused, pmCopyBusy, pmCopyUnknown} {
					offer := eventPMOffer{Chat: chat, Event: event, UserID: eventPMMember, TargetName: eventPMWorstName}
					line := pmCopyLogText(logView{Tr: tr, Loc: time.UTC}, offer, outcome)
					label := fmt.Sprintf("%s log line (%s)", event, outcome)
					eventPMWantFilled(t, label, line, 1000)
					if !strings.HasPrefix(line, pmCopyLogTag) {
						t.Errorf("%s does not open with %s: %q", label, pmCopyLogTag, line)
					}
					// The member's name appears once, escaped, and only inside the mention.
					if strings.Count(line, escapedName) != 1 || !strings.Contains(line, mention) || strings.Contains(line, eventPMWorstName) {
						t.Errorf("%s names the member outside the mention or unescaped: %q", label, line)
					}
					// The group is named by the post's own group line and nowhere else.
					groupLabel, _ := tr.GetString("log_l_group")
					rest := strings.ReplaceAll(line, "\n<b>• "+groupLabel+":</b> "+logChatName(chat.Id, chat.Title, ""), "")
					if rest == line || strings.Contains(rest, html.EscapeString(eventPMWorstTitle)) {
						t.Errorf("%s names the group outside its group line: %q", label, line)
					}
				}
			}

			label, _ := tr.GetString("eventmsg_btn_details")
			if n := len([]rune(label)); strings.TrimSpace(label) == "" || n > 20 {
				t.Errorf("the Details label %q has %d code points, want 1..20", label, n)
			}
			none, _ := tr.GetString("eventmsg_pm_details_none")
			if n := len([]rune(none)); strings.TrimSpace(none) == "" || n > 120 {
				t.Errorf("the neutral Details reply %q has %d code points, want 1..120", none, n)
			}
			for _, text := range []string{label, none} {
				eventPMWantFilled(t, "a Details string", text, 4096)
			}

			// The Details record of the worst default copy is what the deep link shows: its record and its URL button fit.
			rec := pmCopyDetailsRecordOf(eventPMOffer{Chat: chat, Event: events[0], UserID: eventPMMember},
				media.GreetingMessage{Text: eventPMDefaultText(tr, eventPMSpecs[events[0]], &chat, eventValues{Reason: eventPMWorstReason}, note, false), MsgType: db.TEXT})
			eventPMWantFilled(t, "the Details record's text", rec.Text, 4096)
			if url := "https://t.me/" + strings.Repeat("b", 32) + "?start=" + pmCopyDetailsPrefix + strings.Repeat("A", pmCopyTokenLen); len(url) > 200 {
				t.Errorf("the Details URL is %d bytes", len(url))
			}
			if payload := pmCopyDetailsPrefix + strings.Repeat("A", pmCopyTokenLen); len(payload) > 64 {
				t.Errorf("the Details start payload is %d characters, over Telegram's 64", len(payload))
			}
		})
	}
}

// eventPMRequestList is every request a site recorded as method and chat, with the site's own group ID written <chat>, so
// the lists of two sites compare.
func eventPMRequestList(s *botSite) []string {
	group := strconv.FormatInt(s.chat.Id, 10)
	var list []string
	for _, call := range eventPMAllCalls(s) {
		chat := fmt.Sprint(call.Params["chat_id"])
		if chat == group {
			chat = "<chat>"
		}
		list = append(list, call.Method+" "+chat)
	}
	return list
}

func TestEventPMCost(t *testing.T) {
	withModerationGoldenLocales(t)

	// The golden case's site: no private copy engine wrapper, no Redis of its own. Its requests are the list a /ban makes.
	golden := newModerationGoldenSite(t)
	eventPMBanCommand(t, golden, "spam")
	want := eventPMRequestList(golden)
	if !slices.Contains(want, "banChatMember <chat>") || !slices.Contains(want, "sendMessage <chat>") {
		t.Fatalf("the golden /ban made %v, want the ban and the group reply, or the comparison proves nothing", want)
	}

	t.Run("copy off adds no request", func(t *testing.T) {
		s := newEventPMSite(t)
		eventPMBanCommand(t, s, "spam")
		waitEventPM(t)
		if got := eventPMRequestList(s); !slices.Equal(got, want) {
			t.Fatalf("/ban with the copy off made %v, want the golden case's %v", got, want)
		}
		eventPMNone(t, s)
		if edits := eventPMDetailsEdits(t, s); len(edits) != 0 {
			t.Fatalf("/ban with the copy off made %d Details edits", len(edits))
		}
	})

	t.Run("copy on never makes the handler wait", func(t *testing.T) {
		s := newEventPMSite(t)
		storeEventPM(t, s.chat.Id, eventmsg.EventBan, "", true)
		release := eventPMHold(t, s)
		started := time.Now()
		eventPMBanCommand(t, s, "spam")
		if took := time.Since(started); took > 5*time.Second {
			t.Fatalf("/ban took %s while the copy was held, want it at once", took)
		}
		// The handler returned with the ban and the group reply done, and made no request of the copy's: the held send is not
		// recorded yet, so the list is exactly the golden case's.
		if got := eventPMRequestList(s); !slices.Equal(got, want) {
			t.Fatalf("/ban with the copy on made %v before the copy was released, want the golden case's %v", got, want)
		}
		select {
		case <-pmCopyJobs.idleChan():
			t.Fatal("no private copy job is in flight, so the copy was not held and the test proves nothing")
		default:
		}
		release()
		eventPMOnly(t, s, "sendMessage")
		var toMember int
		for _, call := range eventPMAllCalls(s) {
			if fmt.Sprint(call.Params["chat_id"]) == strconv.FormatInt(eventPMMember, 10) && call.Method != "getChat" {
				toMember++
			}
		}
		if toMember != 1 {
			t.Fatalf("requests to the member's private chat after the release = %d, want the one copy", toMember)
		}
	})
}

// The sentinels of the privacy sweep: the linked Staff Group's title, another group of the same owner (linked to the same
// Staff Group) and an anonymous admin who tapped the proof button. They carry no digit, so a search for one is unambiguous;
// the Staff Group's chat ID is searched by its digits.
const (
	eventPMPrivacyStaffTitle = "ZZ PM Staff & <Marker>"
	eventPMPrivacyOtherTitle = "ZZ PM Other Group Marker"
	eventPMPrivacyTapper     = "ZZ PM Tapper Marker"
)

// eventPMPrivacyCustom is a private copy text with every Welcome and every event placeholder.
const eventPMPrivacyCustom = "{first} {last} {fullname} {username} {mention} {id} {chatname} {rules} " +
	"{reason} {admin} {duration} {until} {action} {count} {limit} {window}"

func TestEventPMPrivacy(t *testing.T) {
	withModerationGoldenLocales(t)
	s := newEventPMSite(t)
	staffChatID, otherChatID := uniqueModuleChatID(), uniqueModuleChatID()
	staffCleanup(t, staffChatID, s.chat.Id, otherChatID)
	if _, err := staff.CreateStaffGroup(staffChatID, botSiteAdmin.Id, eventPMPrivacyStaffTitle); err != nil {
		t.Fatalf("create the Staff Group: %v", err)
	}
	for chatID, title := range map[int64]string{s.chat.Id: s.chat.Title, otherChatID: eventPMPrivacyOtherTitle} {
		if err := staff.CreateLink(&models.StaffGroupLink{GroupChatID: chatID, StaffChatID: staffChatID, OwnerUserID: botSiteAdmin.Id, GroupTitle: title}); err != nil {
			t.Fatalf("link chat %d: %v", chatID, err)
		}
	}
	leaks := []string{
		eventPMPrivacyStaffTitle, html.EscapeString(eventPMPrivacyStaffTitle), "ZZ PM Staff",
		strings.TrimPrefix(strconv.FormatInt(staffChatID, 10), "-"), eventPMPrivacyOtherTitle,
		strings.TrimPrefix(strconv.FormatInt(otherChatID, 10), "-"),
	}
	wantClean := func(t *testing.T, label, text string) {
		t.Helper()
		for _, leak := range leaks {
			if strings.Contains(text, leak) {
				t.Errorf("%s names the Staff Group or another group (%q): %q", label, leak, text)
			}
		}
	}

	t.Run("every text in every language", func(t *testing.T) {
		target := gotgbot.User{Id: eventPMMember, FirstName: "Ann", LastName: "Lee", Username: "ann_lee"}
		tapper := eventActor{User: &gotgbot.User{Id: 77, FirstName: eventPMPrivacyTapper}, Anonymous: true}
		values := eventValues{Reason: "spam", Duration: "2 hours", Until: time.Now().Add(2 * time.Hour)}
		for _, code := range memberReqScreenLanguages {
			tr := i18n.MustNewTranslator(code)
			anon, _ := tr.GetString("eventmsg_admin_anon")
			note, _ := tr.GetString("eventmsg_pm_unmute_lockdown")
			for _, event := range eventPMSpecEvents() {
				spec, _ := eventPMSpecFor(event)
				label := code + " " + event
				r := eventReply{Event: event, Target: target, Values: values, PMNote: note}
				def := composeEventPM(s.bot, &s.chat, tr, spec, r, eventmsg.Message{}, tapper, false)
				custom := composeEventPM(s.bot, &s.chat, tr, spec, r, eventmsg.Message{
					Text: eventPMPrivacyCustom, Buttons: models.ButtonArray{{Name: "Site", Url: "https://example.com"}},
				}, tapper, false)
				wantClean(t, label+" default copy", def.Text)
				wantClean(t, label+" custom copy", custom.Text)
				if strings.Contains(custom.Text, eventPMPrivacyTapper) || !strings.Contains(custom.Text, anon) {
					t.Errorf("%s custom copy %q names the anonymous admin's tapper or lacks %q", label, custom.Text, anon)
				}
				if strings.Contains(def.Text, eventPMPrivacyTapper) {
					t.Errorf("%s default copy %q names the admin", label, def.Text)
				}
				offer := eventPMOffer{Chat: s.chat, Event: event, UserID: eventPMMember, TargetName: target.FirstName}
				for _, msg := range []media.GreetingMessage{def, custom} {
					record, err := json.Marshal(pmCopyDetailsRecordOf(offer, msg))
					if err != nil {
						t.Fatalf("encode the Details record: %v", err)
					}
					wantClean(t, label+" Details record", string(record))
				}
				for _, outcome := range []pmCopyOutcome{pmCopyBlocked, pmCopyUnknown} {
					wantClean(t, label+" log line", pmCopyLogText(logView{Tr: tr, Loc: time.UTC}, offer, outcome))
				}
			}
			for _, key := range []string{"eventmsg_btn_details", "eventmsg_pm_details_none", "settings_msg_preview_header_pm"} {
				text, _ := tr.GetString(key)
				wantClean(t, code+" "+key, text)
			}
		}
	})

	t.Run("a blocked ban with both options on", func(t *testing.T) {
		channel := eventPMLogLink(t, s)
		storeEventPM(t, s.chat.Id, eventmsg.EventBan, eventPMPrivacyCustom, true)
		eventPMDetailsOn(t, s.chat.Id)
		eventPMLogOn(t, s.chat.Id)
		eventPMRefuse(t, s, eventPMTelegramError(403, "Forbidden: bot was blocked by the user", 0))
		eventPMBanCommand(t, s, "spam")
		eventPMWantBan(t, s)
		waitEventPM(t)
		if edits := eventPMDetailsEdits(t, s); len(edits) != 1 {
			t.Fatalf("Details edits = %d, want one", len(edits))
		}
		if posts := eventPMLogPosts(t, s, channel); len(posts) != 1 {
			t.Fatalf("#PM_COPY posts = %d, want one", len(posts))
		}
		// The person opens the Details record.
		tokens := eventPMDetailsTokens(t)
		if len(tokens) != 1 {
			t.Fatalf("Details records = %d, want one", len(tokens))
		}
		from := gotgbot.User{Id: eventPMMember, FirstName: "Ann"}
		ctx := newModuleMessageContext(s.bot, gotgbot.Chat{Id: eventPMMember, Type: "private", FirstName: "Ann"}, from, "/start "+pmCopyDetailsPrefix+tokens[0])
		if err := HandleDeepLink(s.bot, ctx, &from, pmCopyDetailsPrefix+tokens[0]); err == nil {
			t.Fatal("the Details deep link returned nil, want EndGroups")
		}
		toMember := 0
		for _, call := range eventPMAllCalls(s) {
			raw, err := json.Marshal(call.Params)
			if err != nil {
				t.Fatalf("encode a request: %v", err)
			}
			wantClean(t, call.Method, string(raw))
			if fmt.Sprint(call.Params["chat_id"]) == strconv.FormatInt(eventPMMember, 10) && strings.HasPrefix(call.Method, "send") {
				toMember++
			}
		}
		if toMember != 2 {
			t.Fatalf("sends to the member's private chat = %d, want the blocked copy and the Details view", toMember)
		}
	})
}
