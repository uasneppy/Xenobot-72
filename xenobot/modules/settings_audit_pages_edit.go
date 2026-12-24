package modules

import (
	"context"
	"fmt"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/eventmsg"
	"github.com/uasneppy/Xenobot-72/xenobot/db/memberreq"
)

// The audit functions of the message pages (Welcome, Goodbye, Rules, Messages), Member requirements
// and Deletion. A stored message is a state word per part, with its content marked.

func init() {
	for _, def := range settingsEditPages {
		settingsAudits[def.Key] = settingsAuditEditor(def)
	}
	settingsAudits[settingsPageMessages] = settingsAuditMessages
	settingsAudits[settingsPageMreq] = settingsAuditMreq
	settingsAudits[settingsPageDeletion] = settingsAuditDeletion
}

// settingsAuditParts are the lines of one stored message: a state word per part, so a text, a caption,
// a file or a button is never shown, and its change is still seen.
func settingsAuditParts(v logView, id, prefix string, st settingsEditState, parts []settingsEditPart) []settingsAuditLine {
	lines := make([]settingsAuditLine, 0, len(parts))
	for _, part := range parts {
		line := settingsAuditRow(v, id+part.Code, part.LineKey, "state", settingsEditStateWord(v.Tr, st, part.Code))
		line.Name = prefix + line.Name
		switch part.Code {
		case settingsEditPartText:
			line.Mark = settingsAuditMark(st.Text)
		case settingsEditPartMedia:
			line.Mark = settingsAuditMark(st.MediaType, st.FileID)
		case settingsEditPartButtons:
			// A new row holds an empty list where there was no row: neither is a button.
			if len(st.Buttons) > 0 {
				line.Mark = settingsAuditMark(st.Buttons)
			}
		}
		lines = append(lines, line)
	}
	return lines
}

// settingsAuditEditor is a Welcome, Goodbye or Rules page: its parts and its switches.
func settingsAuditEditor(def settingsEditPageDef) settingsAuditFunc {
	return func(ctx context.Context, v logView, chat *gotgbot.Chat) ([]settingsAuditLine, error) {
		st, err := settingsEditLoad(ctx, def, chat.Id)
		if err != nil {
			return nil, err
		}
		lines := settingsAuditParts(v, "", "", st, def.Parts)
		for _, sw := range def.Switches {
			lines = append(lines, settingsAuditSwitch(v, "s"+sw.Control, sw.LineKey, sw.Value(st)))
		}
		return lines, nil
	}
}

// settingsAuditMessages is every event's group message and private copy, and the hub's options.
func settingsAuditMessages(ctx context.Context, v logView, chat *gotgbot.Chat) ([]settingsAuditLine, error) {
	msgs, err := settingsMsgRead(ctx, chat.Id)
	if err != nil {
		return nil, err
	}
	var lines []settingsAuditLine
	for _, fam := range settingsMsgFamilies {
		for _, ev := range fam.Events {
			name := fmt.Sprintf("%s · %s", settingsAuditText(v, fam.NameKey), settingsAuditText(v, ev.NameKey))
			lines = append(lines, settingsAuditEvent(v, msgs, fam, ev, name, eventmsg.DestGroup)...)
			if _, ok := eventPMSpecFor(ev.Key); ok {
				lines = append(lines, settingsAuditEvent(v, msgs, fam, ev, name, eventmsg.DestPM)...)
			}
		}
	}
	for _, opt := range settingsMsgPMOptions {
		lines = append(lines, settingsAuditSwitch(v, "o"+opt.Code, opt.LineKey, opt.Value(msgs.Options)))
	}
	return append(lines, settingsAuditSwitch(v, "plain", "settings_msg_line_plain_tone", msgs.Options.PlainTone)), nil
}

// settingsAuditEvent is one destination of one event. A private copy's switch is "Private copy"; an
// event that is off by default has a "Notice" switch in place of "Silent".
func settingsAuditEvent(
	v logView, msgs *eventmsg.Messages, fam settingsMsgFamily, ev settingsMsgEvent, name, dest string,
) []settingsAuditLine {
	msg := msgs.Resolve(ev.Key, dest)
	id := ev.Code + dest
	st := settingsEditState{
		Kind: settingsEditEvent, Text: msg.Text, TextIsDefault: msg.Text == "",
		FileID: msg.FileID, MediaType: msg.MediaType, Buttons: msg.Buttons,
	}
	parts := settingsMsgPartsOf(fam)
	var lines []settingsAuditLine
	switchLine := func(key string, on bool) {
		line := settingsAuditSwitch(v, id+"s", key, on)
		line.Name = name + " · " + line.Name
		lines = append(lines, line)
	}
	switch {
	case dest == eventmsg.DestPM:
		switchLine("settings_msg_line_pm", !msg.Silent)
		name += " · " + settingsAuditSwitch(v, "", "settings_msg_line_pm", false).Name
		parts = []settingsEditPart{settingsEditTextPart, settingsEditMediaPart, settingsEditButtonsPart}
	case eventmsg.OffByDefault(ev.Key):
		switchLine("settings_msg_line_notice", !msg.Silent)
	case !ev.NoSilent:
		switchLine("settings_msg_line_silent", msg.Silent)
	}
	return append(lines, settingsAuditParts(v, id, name+" · ", st, parts)...)
}

// settingsAuditMreq is each rule's punishment and the two switches. The channel rule is named by its
// rule, never by the linked channel.
func settingsAuditMreq(_ context.Context, v logView, chat *gotgbot.Chat) ([]settingsAuditLine, error) {
	row, err := settingsMreqRead(chat.Id)
	if err != nil {
		return nil, err
	}
	lines := make([]settingsAuditLine, 0, len(memberReqRules)+2)
	for _, rule := range memberReqRules {
		lines = append(lines, settingsAuditNamed(v, rule.Code, rule.LineKey,
			settingsMreqActionWord(v.Tr, memberreq.ActionOf(row, rule.Store))))
	}
	return append(lines,
		settingsAuditSwitch(v, "join", "settings_mreq_line_join", row.CheckOnJoin),
		settingsAuditSwitch(v, "delete", "settings_mreq_line_delete", row.DeleteMessages),
	), nil
}

func settingsAuditDeletion(_ context.Context, v logView, chat *gotgbot.Chat) ([]settingsAuditLine, error) {
	var lines []settingsAuditLine
	for _, section := range settingsDelSections {
		data, err := settingsDelRead(chat.Id, section.Rows)
		if err != nil {
			return nil, err
		}
		prefix := settingsAuditText(v, section.NameKey) + " · "
		for _, row := range section.Rows {
			line := settingsAuditNamed(v, row.Kind, row.NameKey, settingsDelRowState(v.Tr, section, row, data).Word)
			line.Name = prefix + line.Name
			lines = append(lines, line)
		}
	}
	return lines, nil
}
