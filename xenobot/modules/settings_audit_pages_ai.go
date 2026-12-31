package modules

import (
	"context"
	"strconv"
	"strings"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/eventmsg"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// The audit functions of the Presence, Conversations and AI spam pages. Lists an admin typed are
// counted and marked, never shown; the archive and ritual topics are linked or not, never numbered.

func init() {
	settingsAudits[settingsPagePresence] = settingsAuditPresence
	settingsAudits[settingsPageChat] = settingsAuditChat
	settingsAudits[settingsPageAISpam] = settingsAuditAISpam
	settingsAudits[settingsPageDays] = settingsAuditDays
}

// settingsAuditCounted is a list the post counts: its size, and its change even at the same size.
func settingsAuditCounted(v logView, id, textKey, param string, list []string) settingsAuditLine {
	line := settingsAuditRow(v, id, textKey, param, strconv.Itoa(len(list)))
	line.Mark = settingsAuditMark(list)
	return line
}

// settingsAuditHour is a switch with its time, such as "On (09:00)".
func settingsAuditHour(v logView, id, textKey string, on bool, params i18n.TranslationParams) settingsAuditLine {
	return settingsAuditRow(v, id, textKey, "state", v.onOff(on), params)
}

func settingsAuditPresence(ctx context.Context, v logView, chat *gotgbot.Chat) ([]settingsAuditLine, error) {
	s, err := settingsPresenceRead(ctx, chat.Id)
	if err != nil {
		return nil, err
	}
	media, err := settingsGesturesMediaList(ctx, chat.Id)
	if err != nil {
		return nil, err
	}
	lore, err := settingsRemembersLoreRead(ctx, chat.Id)
	if err != nil {
		return nil, err
	}
	word := func(key string) string { return settingsText(v.Tr, key) }
	sw := func(id, key string, on bool) settingsAuditLine { return settingsAuditSwitch(v, id, key, on) }
	row := func(id, key, param, value string) settingsAuditLine {
		return settingsAuditRow(v, id, key, param, value)
	}
	n := strconv.Itoa

	morning, night := showsUpRitualNormalizeHours(s.RitualMorningHour, s.RitualNightHour)
	day := s.DigestWeekday
	if !presence.ValidDigestWeekday(day) {
		day = presence.DefaultDigestWeekday
	}
	digestHour := s.DigestHour
	if !presence.IsValidDigestHour(digestHour) {
		digestHour = presence.DefaultDigestHour
	}
	birthdayHour := s.BirthdayHour
	if !presence.ValidBirthdayHour(birthdayHour) {
		birthdayHour = presence.DefaultBirthdayHour
	}
	hh := func(hour int) string { return strings.TrimPrefix(n(100+hour), "1") }

	target := row("archiveTarget", "settings_ph_target_linked", "id", settingsAuditSet(v, s.ArchiveChatID != 0))
	target.Mark = settingsAuditMark(s.ArchiveChatID, s.ArchiveThreadID)
	topic := settingsAuditNamed(v, "ritualTopic", "log_w_ritual_topic", settingsAuditText(v, "settings_pi_topic_general"))
	if s.RitualThreadID > 0 {
		topic.Value = settingsAuditText(v, "log_w_topic")
	}
	topic.Mark = settingsAuditMark(s.RitualThreadID)
	card := row("card", "settings_ps_card_line", "card", settingsAuditSet(v, s.CharacterCard != ""))
	card.Mark = settingsAuditMark(s.CharacterCard)
	avoided := settingsAuditNamed(v, "avoid", "log_w_avoided", n(len(s.AvoidPhraseList())))
	avoided.Mark = settingsAuditMark(s.AvoidPhrases)
	mediaLine := settingsAuditNamed(v, "media", "log_w_media", n(len(media)))
	mediaLine.Mark = settingsAuditMark(media)

	return []settingsAuditLine{
		sw("consensus", "settings_pr_consensus_line", s.ConsensusEnabled),
		row("threshold", "settings_pr_threshold_line", "count", n(s.ConsensusThreshold)),
		sw("retract", "settings_pr_retract_line", s.RetractEnabled),
		row("ai", "settings_pr_ai_line", "mode", word(settingsPresenceAIReactKey(settingsPresenceNormalizeAIReactMode(s.AIReactMode)))),
		sw("cat", "settings_pr_cat_line", s.CatStickerEnabled),
		sw("archive", "settings_pr_archive_line", s.ArchiveEnabled),
		target,
		row("archiveThreshold", "settings_ph_threshold_line", "count",
			n(settingsPresenceNormalizeArchiveThreshold(s.ArchiveThreshold))),
		row("archiveEmoji", "settings_ph_filter_line", "mode",
			word(settingsPresenceArchiveEmojiKey(settingsPresenceNormalizeArchiveEmojiMode(s.ArchiveEmojiMode)))),
		row("archiveDelivery", "settings_ph_delivery_line", "mode",
			word(settingsPresenceArchiveDeliveryKey(settingsPresenceNormalizeArchiveDelivery(s.ArchiveDelivery)))),
		sw("ambient", "settings_pc_ambient_line", s.AmbientContext),
		sw("floor", "settings_pc_floor_line", s.ActiveFloor),
		sw("vocative", "settings_pc_vocative_line", s.VocativeEnabled),
		sw("pmbrief", "settings_pc_pmbrief_line", s.PMBriefReact),
		sw("referendum", "settings_pc_referendum_line", s.ReferendumEnabled),
		sw("inspect", "settings_pc_inspect_line", s.InspectEnabled),
		row("freqText", "settings_pf_text_line", "freq", settingsPresenceFreqWord(v.Tr, s.ReactFreqOf(presence.KindText))),
		row("freqSticker", "settings_pf_sticker_line", "freq", settingsPresenceFreqWord(v.Tr, s.ReactFreqOf(presence.KindSticker))),
		row("freqPhoto", "settings_pf_photo_line", "freq", settingsPresenceFreqWord(v.Tr, s.ReactFreqOf(presence.KindPhoto))),
		settingsAuditCounted(v, "topics", "settings_pf_topics_line", "topics", s.TopicList()),
		settingsAuditCounted(v, "names", "settings_pf_names_line", "names", s.BotNameList()),
		row("chime", "settings_ps_chime_line", "mode", word(settingsPresenceChimeKeys[s.ChimeMode])),
		sw("chimeMedia", "settings_ps_media_line", s.ChimeMedia),
		row("tone", "settings_ps_tone_line", "tone", word(settingsPresenceToneKeys[s.Tone])),
		sw("voice", "settings_ps_voice_line", s.VoiceMatch),
		settingsAuditCounted(v, "chimeTopics", "settings_ps_topics_line", "topics", s.ChimeTopicList()),
		card, avoided,
		sw("lore", "settings_pm_lore_line", s.LoreEnabled),
		settingsAuditNamed(v, "loreItems", "log_w_lore_items", n(len(lore.Items))),
		sw("summaries", "settings_pm_line_summaries", s.SummariesEnabled),
		sw("followups", "settings_pm_followups_line", s.FollowupsEnabled),
		sw("roomMemory", "settings_pm_room_line", s.RoomMemoryEnabled),
		sw("slang", "settings_pm_line_slang", s.SlangEnabled),
		sw("translate", "settings_pa_translate_line", s.ReactTranslate),
		sw("remind", "settings_pa_remind_line", s.ReactRemind),
		sw("highlight", "settings_pa_highlight_line", s.ReactHighlight),
		settingsAuditHour(v, "banter", "settings_pa_media_line", s.MediaBanter, i18n.TranslationParams{"count": ""}).trimValue(" ("),
		settingsAuditHour(v, "morning", "settings_pi_morning_line", s.RitualMorning, i18n.TranslationParams{"hour": hh(morning)}),
		settingsAuditHour(v, "night", "settings_pi_night_line", s.RitualNight, i18n.TranslationParams{"hour": hh(night)}),
		settingsAuditHour(v, "digest", "settings_pi_digest_line", s.WeeklyDigest,
			i18n.TranslationParams{"day": word(settingsPresenceDigestDayKey(day)), "hour": hh(digestHour)}),
		topic,
		sw("holidays", "settings_hd_state_line", s.HolidaysEnabled),
		settingsAuditRow(v, "holidayCountry", "settings_hd_country_line", "country",
			settingsAuditPlain(settingsHolidayCountryName(v.Tr, s.HolidayCountry))),
		settingsAuditHour(v, "birthdays", "settings_cb_birthdays_line", s.BirthdaysEnabled,
			i18n.TranslationParams{"hour": hh(birthdayHour)}),
		sw("milestones", "settings_cb_milestones_line", s.MilestonesEnabled),
		sw("welcomeback", "settings_cb_welcomeback_line", s.WelcomeBackEnabled),
		sw("mediaDrop", "settings_pe_drop_line", s.ChimeMediaDrop),
		mediaLine,
	}, nil
}

// settingsAuditChat is the Conversations page's switches and choices.
func settingsAuditChat(ctx context.Context, v logView, chat *gotgbot.Chat) ([]settingsAuditLine, error) {
	s, err := settingsChatRead(ctx, chat.Id)
	if err != nil {
		return nil, err
	}
	sw := func(id, key string, on bool) settingsAuditLine {
		return settingsAuditSwitch(v, id, key, on)
	}
	judge := chatconv.JudgeToGroup
	if _, ok := settingsChatJudgeKeys[s.JudgeTo]; ok {
		judge = s.JudgeTo
	}
	return []settingsAuditLine{
		sw("on", "settings_chat_status", s.Enabled),
		settingsAuditRow(v, "provider", "settings_chat_provider_line", "provider", chatProviderName(s.Provider)),
		settingsAuditRow(v, "audience", "settings_chat_audience_line", "audience",
			settingsText(v.Tr, settingsChatAudienceKey(s.Audience))),
		settingsAuditRow(v, "trust", "settings_chat_trust_line", "trust",
			settingsText(v.Tr, settingsChatTrustKey(s.TrustLevel))),
		sw("websearch", "settings_chat_search_line", s.WebSearchEnabled),
		sw("log", "settings_chat_log_status", s.LogEnabled),
		sw("memories", "settings_chat_memory_status", s.MemoriesEnabled),
		sw("days", "settings_days_status_memory", s.DaysEnabled),
		settingsAuditNamed(v, "recall", "settings_btn_chat_recall", v.onOff(s.RecallEnabled), i18n.TranslationParams{"state": ""}),
		settingsAuditNamed(v, "captions", "settings_btn_chat_captions", v.onOff(s.CaptionsEnabled), i18n.TranslationParams{"state": ""}),
		settingsAuditRow(v, "judge", "settings_chat_judge_line", "target", settingsText(v.Tr, settingsChatJudgeKeys[judge])),
	}, nil
}

// settingsAuditAISpam is the filter's mode, switches and notice; never its weekly figures.
func settingsAuditAISpam(ctx context.Context, v logView, chat *gotgbot.Chat) ([]settingsAuditLine, error) {
	switches, err := aispamSettingsRead(ctx, chat.Id)
	if err != nil {
		return nil, err
	}
	msgs, err := settingsMsgRead(ctx, chat.Id)
	if err != nil {
		return nil, err
	}
	return []settingsAuditLine{
		settingsAuditRow(v, "mode", "settings_as_line_mode", "state",
			settingsText(v.Tr, settingsSwAIModes[switches.Mode()].word)),
		settingsAuditSwitch(v, "pictures", "settings_as_line_pictures", switches.DeleteImages),
		settingsAuditSwitch(v, "voice", "settings_as_line_voice", switches.VoiceChecks),
		settingsAuditSwitch(v, "notice", "settings_msg_line_notice", !msgs.Resolve(eventmsg.EventAISpam, eventmsg.DestGroup).Silent),
		settingsAuditSwitch(v, "improve", "settings_as_line_improve", switches.Improve),
		settingsAuditSwitch(v, "learn", "settings_as_line_learn", switches.LearnCorrections),
		settingsAuditSwitch(v, "abuse", "settings_as_line_abuse", switches.AbuseAlerts),
	}, nil
}

// settingsAuditDays is the Days page's switches. A deletion posts an entry of its own, with a date or a
// count and never a point, a mood or a name.
func settingsAuditDays(ctx context.Context, v logView, chat *gotgbot.Chat) ([]settingsAuditLine, error) {
	conv, err := settingsChatRead(ctx, chat.Id)
	if err != nil {
		return nil, err
	}
	pres, err := settingsPresenceRead(ctx, chat.Id)
	if err != nil {
		return nil, err
	}
	return []settingsAuditLine{
		settingsAuditSwitch(v, "days", "settings_days_status_memory", conv.DaysEnabled),
		settingsAuditSwitch(v, "plans", "settings_days_status_plans", pres.PlansEnabled),
		settingsAuditSwitch(v, "morning", "settings_days_status_morning", pres.RitualMemory),
		// Daily memory switches Room context on.
		settingsAuditSwitch(v, "room", "settings_pc_ambient_line", pres.AmbientContext),
	}, nil
}
