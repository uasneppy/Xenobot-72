package modules

import (
	"context"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// The Access & trust sub-page (Phase 43, AUTH-04) of the Conversations page: who may use the AI
// features of a group (chat_conversations.audience) and whose instructions the bot follows
// (chat_conversations.trust_level). It is a page action of p, so it is the owner's alone and exists
// only in the bot's private chat, like the page. A Staff Group gets it too, because conversations run
// there like in any group.

const (
	// settingsActChatAuthority opens the sub-page (a page action of p, no field but the owner's c).
	settingsActChatAuthority = "pt"
	// settingsChatControlTrust is the directive trust choice (st only, v a or o).
	settingsChatControlTrust = "tr"
	// settingsChatControlSearch is the Web search toggle (tg only, v 0 or 1). Turning it on draws a card.
	settingsChatControlSearch = "ws"
	// settingsActChatSearchYes is that card's Yes (fields: e).
	settingsActChatSearchYes = "qw"
)

// settingsChatAudienceCodes maps a button's v to the stored audience.
var settingsChatAudienceCodes = map[string]int{
	"e": chatconv.AudienceEveryone, "a": chatconv.AudienceAdminsApproved,
	"d": chatconv.AudienceAdminsOnly, "o": chatconv.AudienceOwnerOnly,
}

// settingsChatTrustCodes maps a button's v to the stored directive trust level.
var settingsChatTrustCodes = map[string]int{"a": chatconv.TrustAdminsOwner, "o": chatconv.TrustOwnerOnly}

// settingsChatAudienceKey is the name key of a stored audience. A value outside the stored ones lets
// nobody in, so it reads as the narrowest.
func settingsChatAudienceKey(audience int) string {
	switch audience {
	case chatconv.AudienceEveryone:
		return "settings_chat_audience_everyone"
	case chatconv.AudienceAdminsApproved:
		return "settings_chat_audience_admins"
	case chatconv.AudienceAdminsOnly:
		return "settings_chat_audience_admins_only"
	default:
		return "settings_chat_audience_owner_only"
	}
}

// settingsChatTrustKey is the name key of a stored directive trust level.
func settingsChatTrustKey(level int) string {
	if level == chatconv.TrustOwnerOnly {
		return "settings_chat_trust_owner"
	}
	return "settings_chat_trust_admins"
}

// settingsChatAuthorityLines are the two state lines the Conversations page and the sub-page share.
func settingsChatAuthorityLines(tr *i18n.Translator, stored chatconv.Settings) []string {
	return []string{
		settingsText(tr, "settings_chat_audience_line",
			i18n.TranslationParams{"audience": settingsText(tr, settingsChatAudienceKey(stored.Audience))}),
		settingsText(tr, "settings_chat_trust_line",
			i18n.TranslationParams{"trust": settingsText(tr, settingsChatTrustKey(stored.TrustLevel))}),
	}
}

// settingsChatChoiceRow adds one row of choices of a control, the stored one marked. Each choice is
// its button's v and its label key.
func settingsChatChoiceRow(k *settingsKeyboard, control string, stored int, codes map[string]int, choices ...[2]string) {
	var row []gotgbot.InlineKeyboardButton
	for _, choice := range choices {
		code, label := choice[0], settingsText(k.view.Tr, choice[1])
		if codes[code] == stored {
			label = settingsSelectedPrefix + label
		}
		if button, ok := k.button(label, map[string]string{"a": settingsActSet, "p": settingsPageChat, "t": control, "v": code}); ok {
			row = append(row, button)
		}
	}
	k.row(row...)
}

// renderSettingsChatAuthority draws the sub-page. It is pure and names no Staff Group, no member and
// no count.
func renderSettingsChatAuthority(v settingsView, stored chatconv.Settings, notice string) settingsScreen {
	body := []string{settingsText(v.Tr, "settings_chat_auth_intro"), ""}
	body = append(body, settingsChatAuthorityLines(v.Tr, stored)...)
	offered := chatSearchAvailable(v.GroupID, stored.Provider)
	body = append(body, settingsText(v.Tr, "settings_chat_search_line",
		i18n.TranslationParams{"state": settingsStateWord(v.Tr, stored.WebSearchEnabled)}))
	if !offered {
		body = append(body, "🚫 "+settingsText(v.Tr, "settings_chat_search_unavailable",
			i18n.TranslationParams{"provider": chatProviderName(stored.Provider)}))
	}
	body = append(body, "", settingsText(v.Tr, "settings_chat_auth_hint"), "", settingsText(v.Tr, "settings_chat_search_notice"))

	k := newSettingsKeyboard(v)
	settingsChatChoiceRow(k, settingsChatControlAudience, stored.Audience, settingsChatAudienceCodes,
		[2]string{"e", "settings_btn_chat_everyone"}, [2]string{"a", "settings_btn_chat_admins"})
	settingsChatChoiceRow(k, settingsChatControlAudience, stored.Audience, settingsChatAudienceCodes,
		[2]string{"d", "settings_btn_chat_admins_only"}, [2]string{"o", "settings_btn_chat_owner_only"})
	settingsChatChoiceRow(k, settingsChatControlTrust, stored.TrustLevel, settingsChatTrustCodes,
		[2]string{"a", "settings_btn_chat_trust_admins"}, [2]string{"o", "settings_btn_chat_trust_owner"})

	// A provider without the tool shows it as unavailable; a switch left on can still be turned off.
	if offered || stored.WebSearchEnabled {
		label := settingsText(v.Tr, "settings_btn_chat_search", i18n.TranslationParams{"state": settingsStateIcon(stored.WebSearchEnabled)})
		k.row(settingsToggleButton(k, settingsPageChat, settingsChatControlSearch, label, stored.WebSearchEnabled)...)
	} else if button, ok := k.button(settingsText(v.Tr, "settings_btn_chat_search_na"),
		map[string]string{"a": settingsActToggle, "p": settingsPageChat, "t": settingsChatControlSearch, "v": "1"}); ok {
		k.row(button)
	}
	if button, ok := k.button(settingsText(v.Tr, "settings_btn_chat_usage"), map[string]string{"a": settingsActChatUsage, "v": "7"}); ok {
		k.row(button)
	}
	var nav []gotgbot.InlineKeyboardButton
	if back, ok := k.button(settingsText(v.Tr, "settings_btn_back"), map[string]string{
		"a": settingsActOpen, "p": settingsPageChat,
	}); ok {
		nav = append(nav, back)
	}
	if closeButton, ok := k.button(settingsText(v.Tr, "settings_btn_close"), map[string]string{"a": settingsActClose}); ok {
		nav = append(nav, closeButton)
	}
	k.row(nav...)
	return k.screen(settingsCompose(v, "settings_page_chat_authority", body, notice, false))
}

// settingsChatAuthorityRedraw reads the setting and draws the sub-page; a read error is the
// cannot-open edit.
func settingsChatAuthorityRedraw(p *settingsPress, notice string) *settingsScreen {
	stored, err := settingsChatReadSettings(p.group.Id)
	if err != nil {
		log.Warnf("[Settings] the conversation setting of chat %d could not be read: %v", p.group.Id, err)
		p.cannotOpen()
		return nil
	}
	screen := renderSettingsChatAuthority(p.view(), stored, notice)
	return &screen
}

// settingsChatRunAuthority serves the row of the Conversations page that opens the sub-page.
func settingsChatRunAuthority(p *settingsPress) *settingsScreen {
	if settingsChatGroupRefused(p) {
		return nil
	}
	return settingsChatAuthorityRedraw(p, "")
}

// settingsChatAuthorityStore is the body of both choices: a press of the stored value writes nothing,
// anything else is written through apply, and the sub-page is redrawn from a fresh read.
func settingsChatAuthorityStore(p *settingsPress, same func(chatconv.Settings) bool, apply func(context.Context) chatApplyResult) *settingsScreen {
	if settingsChatGroupRefused(p) {
		return nil
	}
	stored, err := settingsChatReadSettings(p.group.Id)
	if err != nil {
		p.cannotOpen()
		return nil
	}
	notice := ""
	if !same(stored) {
		ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
		defer cancel()
		if apply(ctx).Outcome != chatApplied {
			notice = settingsNoticeWarn(settingsText(p.tr, "common_settings_save_failed"))
		}
	}
	return settingsChatAuthorityRedraw(p, notice)
}

// settingsChatSetAudience stores who may use the AI features.
func settingsChatSetAudience(p *settingsPress, value string) *settingsScreen {
	audience := settingsChatAudienceCodes[value]
	return settingsChatAuthorityStore(p, func(stored chatconv.Settings) bool { return stored.Audience == audience },
		func(ctx context.Context) chatApplyResult {
			return applyChatAudience(ctx, p.group.Id, audience, p.query.From.Id)
		})
}

// settingsChatSetTrust stores whose instructions the bot follows.
func settingsChatSetTrust(p *settingsPress, value string) *settingsScreen {
	level := settingsChatTrustCodes[value]
	return settingsChatAuthorityStore(p, func(stored chatconv.Settings) bool { return stored.TrustLevel == level },
		func(ctx context.Context) chatApplyResult {
			return applyChatTrustLevel(ctx, p.group.Id, level, p.query.From.Id)
		})
}

// chatSearchAvailable reports whether the group's stored provider can search the web on this server.
func chatSearchAvailable(chatID int64, provider string) bool {
	return chatSearchOffered(provider) && chatProviderConfigured(provider) && chatGroupAllowed(chatID)
}

// renderSettingsChatSearchCard draws the card of turning web search on: what it does, and [Yes | No].
func renderSettingsChatSearchCard(v settingsView) settingsScreen {
	k := newSettingsKeyboard(v)
	settingsCardRowsTo(k, map[string]string{"a": settingsActChatSearchYes}, map[string]string{"a": settingsActChatAuthority})
	body := []string{settingsText(v.Tr, "settings_chat_search_confirm"), "", settingsText(v.Tr, "settings_chat_search_notice")}
	return k.screen(settingsCompose(v, "settings_page_chat_authority", body, "", false))
}

// settingsChatSearchRefused answers a press to turn web search on that the provider cannot serve, and
// repairs the stale screen.
func settingsChatSearchRefused(p *settingsPress, provider string) *settingsScreen {
	p.answer(settingsText(p.tr, "settings_chat_search_unavailable", i18n.TranslationParams{"provider": chatProviderName(provider)}), true)
	if screen := settingsChatAuthorityRedraw(p, ""); screen != nil {
		p.edit(*screen)
	}
	return nil
}

// settingsChatSetSearch serves the toggle: 0 turns web search off at once; 1 draws the card, and writes
// nothing.
func settingsChatSetSearch(p *settingsPress, value string) *settingsScreen {
	if value == "0" {
		return settingsChatAuthorityStore(p, func(stored chatconv.Settings) bool { return !stored.WebSearchEnabled },
			func(ctx context.Context) chatApplyResult {
				return applyChatWebSearch(ctx, p.group.Id, false, p.query.From.Id)
			})
	}
	if settingsChatGroupRefused(p) {
		return nil
	}
	stored, err := settingsChatReadSettings(p.group.Id)
	if err != nil {
		p.cannotOpen()
		return nil
	}
	if !chatSearchAvailable(p.group.Id, stored.Provider) {
		return settingsChatSearchRefused(p, stored.Provider)
	}
	if stored.WebSearchEnabled {
		return settingsChatAuthorityRedraw(p, "")
	}
	screen := renderSettingsChatSearchCard(p.view())
	return &screen
}

// settingsChatSearchYes turns web search on after the card's expiry and the provider check again.
func settingsChatSearchYes(p *settingsPress) *settingsScreen {
	if settingsChatGroupRefused(p) {
		return nil
	}
	expired, ok := settingsCardExpired(p.fields)
	if !ok {
		p.answer(settingsText(p.tr, "common_callback_invalid_request"), true)
		return nil
	}
	if expired {
		return settingsChatAuthorityRedraw(p, settingsNoticeWarn(settingsText(p.tr, "settings_card_expired")))
	}
	stored, err := settingsChatReadSettings(p.group.Id)
	if err != nil {
		p.cannotOpen()
		return nil
	}
	if !chatSearchAvailable(p.group.Id, stored.Provider) {
		return settingsChatSearchRefused(p, stored.Provider)
	}
	return settingsChatAuthorityStore(p, func(stored chatconv.Settings) bool { return stored.WebSearchEnabled },
		func(ctx context.Context) chatApplyResult {
			return applyChatWebSearch(ctx, p.group.Id, true, p.query.From.Id)
		})
}
