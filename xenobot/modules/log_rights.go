package modules

import (
	"strings"

	"github.com/PaulSonOfLars/gotgbot/v2"
)

// logRight is one right of an administrator or a restricted member. Field is its name in gotgbot's
// struct; the test holds the tables against those structs, so a new right cannot be missed.
type logRight struct {
	Field string
	Key   string
	Get   func(gotgbot.MergedChatMember) bool
}

type logMemberRecord = gotgbot.MergedChatMember

var logAdminRights = []logRight{
	{"CanManageChat", "log_w_right_manage_chat", func(m logMemberRecord) bool { return m.CanManageChat }},
	{"CanDeleteMessages", "log_w_right_delete_messages", func(m logMemberRecord) bool { return m.CanDeleteMessages }},
	{"CanManageVideoChats", "log_w_right_video_chats", func(m logMemberRecord) bool { return m.CanManageVideoChats }},
	{"CanRestrictMembers", "log_w_right_restrict_members", func(m logMemberRecord) bool { return m.CanRestrictMembers }},
	{"CanPromoteMembers", "log_w_right_add_admins", func(m logMemberRecord) bool { return m.CanPromoteMembers }},
	{"CanChangeInfo", "log_w_right_change_info", func(m logMemberRecord) bool { return m.CanChangeInfo }},
	{"CanInviteUsers", "log_w_right_invite_users", func(m logMemberRecord) bool { return m.CanInviteUsers }},
	{"CanPostStories", "log_w_right_post_stories", func(m logMemberRecord) bool { return m.CanPostStories }},
	{"CanEditStories", "log_w_right_edit_stories", func(m logMemberRecord) bool { return m.CanEditStories }},
	{"CanDeleteStories", "log_w_right_delete_stories", func(m logMemberRecord) bool { return m.CanDeleteStories }},
	{"CanPostMessages", "log_w_right_post_messages", func(m logMemberRecord) bool { return m.CanPostMessages }},
	{"CanEditMessages", "log_w_right_edit_messages", func(m logMemberRecord) bool { return m.CanEditMessages }},
	{"CanPinMessages", "log_w_right_pin_messages", func(m logMemberRecord) bool { return m.CanPinMessages }},
	{"CanManageTopics", "log_w_right_manage_topics", func(m logMemberRecord) bool { return m.CanManageTopics }},
	{"CanManageDirectMessages", "log_w_right_direct_messages", func(m logMemberRecord) bool { return m.CanManageDirectMessages }},
	{"CanManageTags", "log_w_right_manage_tags", func(m logMemberRecord) bool { return m.CanManageTags }},
	{"CanSendWelcomeMessages", "log_w_right_welcome_messages", func(m logMemberRecord) bool { return m.CanSendWelcomeMessages }},
}

var logMemberRights = []logRight{
	{"CanSendMessages", "log_w_right_send_messages", func(m logMemberRecord) bool { return m.CanSendMessages }},
	{"CanSendAudios", "log_w_right_send_audios", func(m logMemberRecord) bool { return m.CanSendAudios }},
	{"CanSendDocuments", "log_w_right_send_documents", func(m logMemberRecord) bool { return m.CanSendDocuments }},
	{"CanSendPhotos", "log_w_right_send_photos", func(m logMemberRecord) bool { return m.CanSendPhotos }},
	{"CanSendVideos", "log_w_right_send_videos", func(m logMemberRecord) bool { return m.CanSendVideos }},
	{"CanSendVideoNotes", "log_w_right_send_video_notes", func(m logMemberRecord) bool { return m.CanSendVideoNotes }},
	{"CanSendVoiceNotes", "log_w_right_send_voice_notes", func(m logMemberRecord) bool { return m.CanSendVoiceNotes }},
	{"CanSendPolls", "log_w_right_send_polls", func(m logMemberRecord) bool { return m.CanSendPolls }},
	{"CanSendOtherMessages", "log_w_right_send_other", func(m logMemberRecord) bool { return m.CanSendOtherMessages }},
	{"CanAddWebPagePreviews", "log_w_right_link_previews", func(m logMemberRecord) bool { return m.CanAddWebPagePreviews }},
	{"CanReactToMessages", "log_w_right_reactions", func(m logMemberRecord) bool { return m.CanReactToMessages }},
	{"CanEditTag", "log_w_right_edit_tag", func(m logMemberRecord) bool { return m.CanEditTag }},
	{"CanChangeInfo", "log_w_right_change_info", func(m logMemberRecord) bool { return m.CanChangeInfo }},
	{"CanInviteUsers", "log_w_right_invite_users", func(m logMemberRecord) bool { return m.CanInviteUsers }},
	{"CanPinMessages", "log_w_right_pin_messages", func(m logMemberRecord) bool { return m.CanPinMessages }},
	{"CanManageTopics", "log_w_right_manage_topics", func(m logMemberRecord) bool { return m.CanManageTopics }},
}

// logRightsDiff is the rights of table that now has and old had not, and the other way round.
func logRightsDiff(table []logRight, old, now func(logRight) bool) (granted, taken []string) {
	for _, r := range table {
		switch had, has := old(r), now(r); {
		case !had && has:
			granted = append(granted, r.Key)
		case had && !has:
			taken = append(taken, r.Key)
		}
	}
	return granted, taken
}

// logRightsList is the names of rights, separated by commas, as HTML text.
func logRightsList(v logView, keys []string) string {
	names := make([]string, len(keys))
	for i, key := range keys {
		names[i] = logText(logWord(v.Tr, key, nil), 64)
	}
	return strings.Join(names, ", ")
}
