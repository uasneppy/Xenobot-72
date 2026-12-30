package modules

import (
	"bytes"
	"context"
	"fmt"
	"html"
	"strings"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/admin"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/extraction"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

var adminModule = moduleStruct{moduleName: "Admin"}

func (m moduleStruct) adminlist(c *helpers.CommandContext) error {
	chat := c.Chat
	msg := c.Msg
	cached := true

	tr := c.Tr

	temp, _ := tr.GetString(strings.ToLower(m.moduleName) + "_adminlist")
	text := fmt.Sprintf(temp, formatting.HtmlEscape(chat.Title))

	adminsAvail, admins := cache.GetAdminCacheList(chat.Id)
	if !adminsAvail {
		admins = cache.LoadAdminCache(c.Bot, chat.Id)
		cached = false
	}

	var sb strings.Builder
	for i := range admins.UserInfo {
		admin := &admins.UserInfo[i]
		user := admin.User
		if user.IsBot || admin.IsAnonymous {
			continue
		}
		if user.Username != "" {
			fmt.Fprintf(&sb, "\n- @%s", formatting.HtmlEscape(user.Username))
		} else {
			fmt.Fprintf(&sb, "\n- %s", formatting.MentionHtml(user.Id, user.FirstName))
		}
	}
	if sb.Len() == 0 {
		noVisibleText, _ := tr.GetString("admin_no_visible_admins")
		text += noVisibleText
	} else {
		text += sb.String()
	}
	if !cached {
		noteText, _ := tr.GetString("admin_adminlist_note_fresh")
		text += "\n\n" + strings.TrimLeft(noteText, "\n")
	} else {
		noteText, _ := tr.GetString("admin_adminlist_note_cached")
		text += "\n\n" + strings.TrimLeft(noteText, "\n")
	}
	_, err := msg.Reply(c.Bot, text, formatting.Shtml())
	if err != nil {
		log.Error(err)
		return err
	}

	return ext.EndGroups
}

func (m moduleStruct) loadAdminCacheOrFail(c *helpers.CommandContext) *cache.AdminCache {
	adminsAvail, admins := cache.GetAdminCacheList(c.Chat.Id)
	if !adminsAvail {
		admins = cache.LoadAdminCache(c.Bot, c.Chat.Id)
	}
	if len(admins.UserInfo) == 0 {
		text, _ := c.Tr.GetString(strings.ToLower(m.moduleName) + "_errors_admin_cache_failed")
		_, err := c.Msg.Reply(c.Bot, text, nil)
		if err != nil {
			log.Error(err)
		}
		return nil
	}
	return &admins
}

// requireProvenSender asks an anonymous admin who they are, whatever the chat's AnonAdmin setting:
// that setting lets any anonymous admin pass a right check, and changing who is an admin needs the
// right to promote of one known person.
func requireProvenSender(c *helpers.CommandContext) bool {
	sender := c.Ctx.EffectiveSender
	if sender == nil || !sender.IsAnonymousAdmin() {
		return true
	}
	if err := chat_status.PromptAnonAdminProof(c.Bot, c.Chat, c.Msg); err != nil {
		log.Errorf("[Admin] anonymous admin proof prompt in chat %d: %v", c.Chat.Id, err)
	}
	return false
}

// adminRights lists every administrator right of a member record.
func adminRights(m *gotgbot.MergedChatMember) []bool {
	return []bool{
		m.CanManageChat, m.CanDeleteMessages, m.CanManageVideoChats, m.CanRestrictMembers, m.CanPromoteMembers,
		m.CanChangeInfo, m.CanInviteUsers, m.CanPostStories, m.CanEditStories, m.CanDeleteStories, m.CanPostMessages,
		m.CanEditMessages, m.CanPinMessages, m.CanManageTopics, m.CanManageDirectMessages, m.CanManageTags,
		m.CanSendWelcomeMessages,
	}
}

// requireRightsOfTarget lets the sender demote or retitle an admin only when the sender is the
// creator or holds every right the target holds. Telegram lets an admin edit only the admins they
// appointed, but to Telegram the bot appointed everyone promoted with /promote. Both records are
// read live, a failed read refuses, and a refusal is answered here.
func requireRightsOfTarget(c *helpers.CommandContext, targetID int64) bool {
	refuse := func(key string) bool {
		text, _ := c.Tr.GetString(key)
		if _, err := c.Msg.Reply(c.Bot, text, formatting.Shtml()); err != nil {
			log.Error(err)
		}
		return false
	}
	if chat_status.IsPaused(c.Chat.Id, c.User.Id) {
		return refuse("chat_status_user_admin_cmd_error")
	}
	sender, err := c.Chat.GetMember(c.Bot, c.User.Id, nil)
	if err != nil || sender == nil {
		log.Warnf("[Admin] live check of user %d in chat %d failed: %v", c.User.Id, c.Chat.Id, err)
		return refuse("lockdown_check_failed")
	}
	if sender.GetStatus() == gotgbot.ChatMemberStatusCreator {
		return true
	}
	target, err := c.Chat.GetMember(c.Bot, targetID, nil)
	if err != nil || target == nil {
		log.Warnf("[Admin] live check of user %d in chat %d failed: %v", targetID, c.Chat.Id, err)
		return refuse("lockdown_check_failed")
	}
	has, needs := sender.MergeChatMember(), target.MergeChatMember()
	if has.Status != gotgbot.ChatMemberStatusAdministrator {
		return refuse("chat_status_user_admin_cmd_error")
	}
	held := adminRights(&has)
	for i, needed := range adminRights(&needs) {
		if needed && !held[i] {
			return refuse("admin_errors_target_outranks")
		}
	}
	return true
}

func (m moduleStruct) validateDemotionTarget(c *helpers.CommandContext) (int64, error) {
	userId := extraction.ExtractUser(c.Bot, c.Ctx)
	if userId == -1 {
		return 0, ext.EndGroups
	} else if chat_status.IsChannelId(userId) {
		text, _ := c.Tr.GetString("common_anonymous_user_error")
		_, err := c.Msg.Reply(c.Bot, text, nil)
		if err != nil {
			log.Error(err)
			return 0, err
		}
		return 0, ext.EndGroups
	} else if userId == 0 {
		text, _ := c.Tr.GetString("common_no_user_specified")
		_, err := c.Msg.Reply(c.Bot, text, formatting.Shtml())
		if err != nil {
			log.Error(err)
			return 0, err
		}
		return 0, ext.EndGroups
	}

	if chat_status.RequireUserOwner(c.Bot, c.Ctx, nil, userId) {
		text, _ := c.Tr.GetString(strings.ToLower(m.moduleName) + "_demote_is_owner")
		_, err := c.Msg.Reply(c.Bot, text, formatting.Shtml())
		if err != nil {
			log.Error(err)
			return 0, err
		}
		return 0, ext.EndGroups
	}
	if userId == c.Bot.Id {
		text, _ := c.Tr.GetString(strings.ToLower(m.moduleName) + "_demote_is_bot_itself")
		_, err := c.Msg.Reply(c.Bot, text, formatting.Shtml())
		if err != nil {
			log.Error(err)
			return 0, err
		}
		return 0, ext.EndGroups
	}
	if !chat_status.IsUserAdmin(c.Bot, c.Chat.Id, userId) {
		text, _ := c.Tr.GetString(strings.ToLower(m.moduleName) + "_demote_not_admin")
		_, err := c.Msg.Reply(c.Bot, text, formatting.Shtml())
		if err != nil {
			log.Error(err)
			return 0, err
		}
		return 0, ext.EndGroups
	}

	if !requireRightsOfTarget(c, userId) {
		return 0, ext.EndGroups
	}

	return userId, nil
}

func (m moduleStruct) performDemotion(c *helpers.CommandContext, userId int64) error {
	bb, err := c.Chat.PromoteMember(c.Bot,
		userId,
		&gotgbot.PromoteChatMemberOpts{
			CanPostMessages:     false,
			CanDeleteMessages:   false,
			CanRestrictMembers:  helpers.Ptr(false),
			CanChangeInfo:       false,
			CanInviteUsers:      false,
			CanPinMessages:      false,
			CanManageVideoChats: false,
			CanManageTopics:     false,
		},
	)
	if err != nil || !bb {
		log.Error(err)
		text, _ := c.Tr.GetString(strings.ToLower(m.moduleName) + "_errors_err_cannot_demote")
		_, err = c.Msg.Reply(c.Bot, text, nil)
		if err != nil {
			log.Error(err)
			return err
		}
		return ext.EndGroups
	}

	cache.InvalidateAdminCache(c.Chat.Id)
	logAdminAction(c.Bot, c.Chat, logKnown(logActorOf(c.Ctx, c.User)), "🔻", "log_t_demoted", logSubjectID(userId), nil)

	userMember, err := c.Chat.GetMember(c.Bot, userId, nil)
	if err != nil {
		log.Error(err)
		return err
	}
	if userMember == nil {
		err := fmt.Errorf("GetMember returned nil for userId %d", userId)
		log.Error(err)
		return err
	}

	mem := userMember.MergeChatMember().User
	_, err = c.Msg.Reply(c.Bot,
		func() string {
			temp, _ := c.Tr.GetString(strings.ToLower(m.moduleName) + "_demote_success_demote")
			return fmt.Sprintf(temp, formatting.MentionHtml(mem.Id, mem.FirstName))
		}(),
		formatting.Shtml(),
	)
	if err != nil {
		log.Error(err)
		return err
	}
	return ext.EndGroups
}

func (m moduleStruct) demote(c *helpers.CommandContext) error {
	admins := m.loadAdminCacheOrFail(c)
	if admins == nil {
		return ext.EndGroups
	}

	userId, err := m.validateDemotionTarget(c)
	if err != nil {
		return err
	}

	return m.performDemotion(c, userId)
}

func (m moduleStruct) validatePromotionTarget(c *helpers.CommandContext) (int64, string, error) {
	userId, customTitle := extraction.ExtractUserAndText(c.Bot, c.Ctx)
	if userId == -1 {
		return 0, "", ext.EndGroups
	} else if chat_status.IsChannelId(userId) {
		text, _ := c.Tr.GetString("common_anonymous_user_error")
		_, err := c.Msg.Reply(c.Bot, text, nil)
		if err != nil {
			log.Error(err)
			return 0, "", err
		}
		return 0, "", ext.EndGroups
	} else if userId == 0 {
		text, _ := c.Tr.GetString("common_no_user_specified")
		_, err := c.Msg.Reply(c.Bot, text, formatting.Shtml())
		if err != nil {
			log.Error(err)
			return 0, "", err
		}
		return 0, "", ext.EndGroups
	}
	if userId == c.Bot.Id {
		text, _ := c.Tr.GetString(strings.ToLower(m.moduleName) + "_promote_is_bot_itself")
		_, err := c.Msg.Reply(c.Bot, text, formatting.Shtml())
		if err != nil {
			log.Error(err)
			return 0, "", err
		}
		return 0, "", ext.EndGroups
	}
	if chat_status.RequireUserOwner(c.Bot, c.Ctx, c.Chat, userId) {
		text, _ := c.Tr.GetString(strings.ToLower(m.moduleName) + "_promote_is_owner")
		_, err := c.Msg.Reply(c.Bot, text, formatting.Shtml())
		if err != nil {
			log.Error(err)
			return 0, "", err
		}
		return 0, "", ext.EndGroups
	}
	if !extraction.ConfirmUsername(c.Bot, c.Ctx, userId) {
		return 0, "", ext.EndGroups
	}
	if chat_status.IsUserAdmin(c.Bot, c.Chat.Id, userId) {
		text, _ := c.Tr.GetString(strings.ToLower(m.moduleName) + "_promote_is_admin")
		_, err := c.Msg.Reply(c.Bot, text, formatting.Shtml())
		if err != nil {
			log.Error(err)
			return 0, "", err
		}
		return 0, "", ext.EndGroups
	}
	return userId, customTitle, nil
}

func canGrantPerm(botHas, promoterHas, bypass bool) bool {
	return botHas && (promoterHas || bypass)
}

// buildPromoteOpts gives the rights the bot holds that the promoter holds too. promoterMember is the
// promoter's live record in the command's chat; only that chat's creator passes rights on without
// holding them as flags, so the bot's own team gets no more than any other administrator.
func buildPromoteOpts(botMember, promoterMember gotgbot.ChatMember) *gotgbot.PromoteChatMemberOpts {
	bMem := botMember.MergeChatMember()
	pMem := promoterMember.MergeChatMember()

	checkCommonPerms := pMem.Status == gotgbot.ChatMemberStatusCreator

	return &gotgbot.PromoteChatMemberOpts{
		CanPostMessages:     canGrantPerm(bMem.CanPostMessages, pMem.CanPostMessages, checkCommonPerms),
		CanDeleteMessages:   canGrantPerm(bMem.CanDeleteMessages, pMem.CanDeleteMessages, checkCommonPerms),
		CanRestrictMembers:  helpers.Ptr(canGrantPerm(bMem.CanRestrictMembers, pMem.CanRestrictMembers, checkCommonPerms)),
		CanChangeInfo:       canGrantPerm(bMem.CanChangeInfo, pMem.CanChangeInfo, checkCommonPerms),
		CanInviteUsers:      canGrantPerm(bMem.CanInviteUsers, pMem.CanInviteUsers, checkCommonPerms),
		CanPinMessages:      canGrantPerm(bMem.CanPinMessages, pMem.CanPinMessages, checkCommonPerms),
		CanManageVideoChats: canGrantPerm(bMem.CanManageVideoChats, pMem.CanManageVideoChats, checkCommonPerms),
		CanManageChat:       canGrantPerm(bMem.CanManageChat, pMem.CanManageChat, checkCommonPerms),
		CanManageTopics:     canGrantPerm(bMem.CanManageTopics, pMem.CanManageTopics, checkCommonPerms),
	}
}

func (m moduleStruct) handlePromotionSuccess(
	c *helpers.CommandContext, userId int64, customTitle string, userMember gotgbot.ChatMember, opts *gotgbot.PromoteChatMemberOpts,
) error {
	tr := c.Tr
	msg := c.Msg

	cache.InvalidateAdminCache(c.Chat.Id)

	extraText := ""
	titleRunes := []rune(customTitle)
	if len(titleRunes) > 16 {
		temp, _ := tr.GetString(strings.ToLower(m.moduleName) + "_promote_admin_title_truncated")
		extraText += fmt.Sprintf(temp, len(titleRunes))
		customTitle = string(titleRunes[0:16])
	}

	promoted := userMember.MergeChatMember().User
	if customTitle != "" {
		_, err := c.Chat.SetAdministratorCustomTitle(c.Bot, userId, customTitle, nil)
		if err != nil {
			logPromoted(c.Bot, c.Chat, logActorOf(c.Ctx, c.User), promoted, opts, "")
			text, _ := tr.GetString(strings.ToLower(m.moduleName) + "_errors_err_set_title")
			_, err = msg.Reply(c.Bot, text, nil)
			if err != nil {
				log.Error(err)
			}
			return ext.EndGroups
		}
	}

	logPromoted(c.Bot, c.Chat, logActorOf(c.Ctx, c.User), promoted, opts, customTitle)

	mem := userMember.MergeChatMember().User
	_, err := msg.Reply(c.Bot,
		func() string {
			temp, _ := tr.GetString(strings.ToLower(m.moduleName) + "_promote_success_promote")
			return fmt.Sprintf(temp, formatting.MentionHtml(mem.Id, mem.FirstName))
		}()+extraText,
		formatting.Shtml(),
	)
	if err != nil {
		log.Error(err)
		return err
	}
	return ext.EndGroups
}

func (m moduleStruct) promote(c *helpers.CommandContext) error {
	admins := m.loadAdminCacheOrFail(c)
	if admins == nil {
		return ext.EndGroups
	}

	userId, customTitle, err := m.validatePromotionTarget(c)
	if err != nil {
		return err
	}

	userMember, err := c.Chat.GetMember(c.Bot, userId, nil)
	if err != nil {
		log.Error(err)
		return err
	}
	if userMember == nil {
		err := fmt.Errorf("GetMember returned nil for userId %d", userId)
		log.Error(err)
		return err
	}

	promoterMember, err := c.Chat.GetMember(c.Bot, c.User.Id, nil)
	if err != nil {
		log.Error(err)
		return err
	}
	if promoterMember == nil {
		err := fmt.Errorf("GetMember returned nil for promoterId %d", c.User.Id)
		log.Error(err)
		return err
	}

	botMember, err := c.Chat.GetMember(c.Bot, c.Bot.Id, nil)
	if err != nil {
		log.Error(err)
		return err
	}
	if botMember == nil {
		err := fmt.Errorf("GetMember returned nil for botId %d", c.Bot.Id)
		log.Error(err)
		return err
	}

	opts := buildPromoteOpts(botMember, promoterMember)

	status, err := c.Chat.PromoteMember(c.Bot, userId, opts)
	if err != nil || !status {
		text, _ := c.Tr.GetString(strings.ToLower(m.moduleName) + "_errors_err_cannot_promote")
		_, _ = c.Msg.Reply(c.Bot, text, formatting.Shtml())
		if err == nil {
			err = fmt.Errorf("promote member returned false status")
		}
		return err
	}

	return m.handlePromotionSuccess(c, userId, customTitle, userMember, opts)
}

func (moduleStruct) getinvitelink(c *helpers.CommandContext) error {
	chat := c.Chat
	msg := c.Msg
	tr := c.Tr

	if chat.Username != "" {
		linkText, _ := tr.GetString("admin_invitelink_public")
		_, _ = msg.Reply(c.Bot, fmt.Sprintf(linkText, formatting.HtmlEscape(chat.Username)), nil)
	} else {
		nchat, err := c.Bot.GetChat(chat.Id, nil)
		if err != nil {
			log.Warnf("[Admin] getChat for the invite link of chat %d failed: %v", chat.Id, err)
			text, _ := tr.GetString("admin_invitelink_failed")
			_, _ = msg.Reply(c.Bot, text, nil)
			return ext.EndGroups
		}
		linkText, _ := tr.GetString("admin_invitelink_private")
		_, _ = msg.Reply(c.Bot, fmt.Sprintf(linkText, nchat.InviteLink), nil)
	}
	return ext.EndGroups
}

func (moduleStruct) setGTitle(c *helpers.CommandContext) error {
	msg := c.Msg
	tr := c.Tr
	title := strings.TrimSpace(strings.Join(c.Ctx.Args()[1:], " "))
	if title == "" {
		text, _ := tr.GetString("admin_setgtitle_need_title")
		_, _ = msg.Reply(c.Bot, text, formatting.Shtml())
		return ext.EndGroups
	}
	if _, err := c.Bot.SetChatTitle(c.Chat.Id, title, nil); err != nil {
		log.Error(err)
		text, _ := tr.GetString("admin_setgtitle_failed")
		_, _ = msg.Reply(c.Bot, text, formatting.Shtml())
		return ext.EndGroups
	}
	if was := c.Chat.Title; was != title {
		renamed := *c.Chat
		renamed.Title = title
		logAdminAction(c.Bot, &renamed, logKnown(logActorOf(c.Ctx, c.User)), "🏷️", "log_t_title", nil,
			func(_ logView, p *logPost) {
				p.Lines = append(p.Lines, logLine{"log_l_was", logText(was, 128)}, logLine{"log_l_now", logText(title, 128)})
			})
	}
	text, _ := tr.GetString("admin_setgtitle_ok")
	_, _ = msg.Reply(c.Bot, text, formatting.Shtml())
	return ext.EndGroups
}

func (moduleStruct) setGPic(c *helpers.CommandContext) error {
	msg := c.Msg
	tr := c.Tr
	if msg.ReplyToMessage == nil || len(msg.ReplyToMessage.Photo) == 0 {
		text, _ := tr.GetString("admin_setgpic_need_photo")
		_, _ = msg.Reply(c.Bot, text, formatting.Shtml())
		return ext.EndGroups
	}
	photo := msg.ReplyToMessage.Photo
	fileID := photo[len(photo)-1].FileId
	data, err := downloadTelegramFile(c.Bot, fileID)
	if err != nil || len(data) == 0 {
		log.Error(err)
		text, _ := tr.GetString("admin_setgpic_failed")
		_, _ = msg.Reply(c.Bot, text, formatting.Shtml())
		return ext.EndGroups
	}
	if _, err := c.Bot.SetChatPhoto(c.Chat.Id, gotgbot.InputFileByReader("photo.jpg", bytes.NewReader(data)), nil); err != nil {
		log.Error(err)
		text, _ := tr.GetString("admin_setgpic_failed")
		_, _ = msg.Reply(c.Bot, text, formatting.Shtml())
		return ext.EndGroups
	}
	logGroupProfile(c, "🖼", "log_t_photo", "log_w_photo_changed")
	text, _ := tr.GetString("admin_setgpic_ok")
	_, _ = msg.Reply(c.Bot, text, formatting.Shtml())
	return ext.EndGroups
}

func (moduleStruct) setGDesc(c *helpers.CommandContext) error {
	msg := c.Msg
	tr := c.Tr
	desc := strings.TrimSpace(strings.Join(c.Ctx.Args()[1:], " "))
	if _, err := c.Bot.SetChatDescription(c.Chat.Id, &gotgbot.SetChatDescriptionOpts{Description: desc}); err != nil {
		log.Error(err)
		text, _ := tr.GetString("admin_setgdesc_failed")
		_, _ = msg.Reply(c.Bot, text, formatting.Shtml())
		return ext.EndGroups
	}
	logGroupProfile(c, "📝", "log_t_group_description", "log_w_updated")
	text, _ := tr.GetString("admin_setgdesc_ok")
	_, _ = msg.Reply(c.Bot, text, formatting.Shtml())
	return ext.EndGroups
}

func (m moduleStruct) setTitle(c *helpers.CommandContext) error {
	chat := c.Chat
	msg := c.Msg
	tr := c.Tr

	userId, customTitle := extraction.ExtractUserAndText(c.Bot, c.Ctx)
	if userId == -1 {
		return ext.EndGroups
	} else if chat_status.IsChannelId(userId) {
		text, _ := tr.GetString("common_anonymous_user_error")
		_, err := msg.Reply(c.Bot, text, nil)
		if err != nil {
			log.Error(err)
			return err
		}
		return ext.EndGroups
	} else if userId == 0 {
		text, _ := tr.GetString("common_no_user_specified")
		_, err := msg.Reply(c.Bot, text, formatting.Shtml())
		if err != nil {
			log.Error(err)
			return err
		}
		return ext.EndGroups
	}

	if chat_status.RequireUserOwner(c.Bot, c.Ctx, nil, userId) {
		text, _ := tr.GetString(strings.ToLower(m.moduleName) + "_title_is_owner")
		_, err := msg.Reply(c.Bot, text, formatting.Shtml())
		if err != nil {
			log.Error(err)
			return err
		}
		return ext.EndGroups
	}
	if !chat_status.IsUserAdmin(c.Bot, chat.Id, userId) {
		text, _ := tr.GetString(strings.ToLower(m.moduleName) + "_title_is_admin")
		_, err := msg.Reply(c.Bot, text, formatting.Shtml())
		if err != nil {
			log.Error(err)
			return err
		}
		return ext.EndGroups
	}

	if userId == c.Bot.Id {
		text, _ := tr.GetString(strings.ToLower(m.moduleName) + "_title_is_bot_itself")
		_, err := msg.Reply(c.Bot, text, formatting.Shtml())
		if err != nil {
			log.Error(err)
			return err
		}

		return ext.EndGroups
	}

	var extraText string
	if customTitle == "" {
		text, _ := tr.GetString(strings.ToLower(m.moduleName) + "_errors_title_empty")
		_, err := msg.Reply(c.Bot, text, formatting.Shtml())
		if err != nil {
			log.Error(err)
			return err
		}
		return ext.EndGroups
	} else if len([]rune(customTitle)) > 16 {
		runes := []rune(customTitle)
		temp, _ := tr.GetString(strings.ToLower(m.moduleName) + "_title_truncated")
		extraText = fmt.Sprintf(temp, len(runes))
		customTitle = string(runes[:16])
	}

	if !requireRightsOfTarget(c, userId) {
		return ext.EndGroups
	}

	_, err := chat.SetAdministratorCustomTitle(c.Bot,
		userId,
		customTitle,
		nil,
	)
	if err != nil {
		log.Error(err)
		text, _ := tr.GetString(strings.ToLower(m.moduleName) + "_errors_err_set_title")
		_, _ = msg.Reply(c.Bot, text, formatting.Shtml())
		return err
	}

	title := customTitle
	logAdminAction(c.Bot, chat, logKnown(logActorOf(c.Ctx, c.User)), "🏅", "log_t_admin_title", logSubjectID(userId),
		func(_ logView, p *logPost) {
			p.Lines = append(p.Lines, logLine{"log_l_now", logText(title, logTitleRunes)})
		})

	userMember, err := chat.GetMember(c.Bot, userId, nil)
	if err != nil {
		log.Error(err)
		return err
	}
	if userMember == nil {
		err := fmt.Errorf("GetMember returned nil for userId %d", userId)
		log.Error(err)
		return err
	}

	mem := userMember.MergeChatMember()

	_, err = msg.Reply(c.Bot,
		func() string {
			temp, _ := tr.GetString(strings.ToLower(m.moduleName) + "_title_success_set")
			return fmt.Sprintf(temp, html.EscapeString(mem.User.FirstName), html.EscapeString(mem.CustomTitle))
		}()+extraText,
		formatting.Shtml(),
	)
	if err != nil {
		log.Error(err)
		return err
	}

	return ext.EndGroups
}

// anonAdminWrites holds the repository write applyAnonAdmin calls. It is a variable only so a test
// can make the write fail.
var anonAdminWrites = struct {
	SetMode func(chatID int64, on bool) error
}{SetMode: admin.SetAnonAdminMode}

// anonAdminApplyOutcome is the result of applyAnonAdmin. The zero value is a stored write.
type anonAdminApplyOutcome int

const (
	anonAdminApplied anonAdminApplyOutcome = iota
	anonAdminAlready
	anonAdminSaveFailed
)

// anonAdminApplyResult is what applyAnonAdmin returns: the outcome, the locale key
// /anonadmin replies with, the mode to draw (the stored
// one read back, the requested one when the read-back failed because the write succeeded, the
// current one for "already" and for a failed save) and the repository error.
type anonAdminApplyResult struct {
	Outcome anonAdminApplyOutcome
	Key     string
	On      bool
	Err     error
}

// applyAnonAdmin switches anonymous-admin mode to want for a chat whose mode was current when the
// caller read it. A value equal to the current one writes nothing and is anonAdminAlready; a
// changed one is written through admin.SetAnonAdminMode (the admin table is not cached, so there
// is no key to drop) and read back. It judges no person's rights: /anonadmin has checked the
// owner and the menu its press before the call. It is the one write path of /anonadmin on|off and
// the Anonymous admins page.
func applyAnonAdmin(ctx context.Context, chatID int64, current, want bool) anonAdminApplyResult {
	already := "admin_anon_admin_already_disabled"
	now := "admin_anon_admin_disabled_now"
	if want {
		already = "admin_anon_admin_already_enabled"
		now = "admin_anon_admin_enabled_now"
	}
	if current == want {
		return anonAdminApplyResult{Outcome: anonAdminAlready, Key: already, On: current}
	}
	if err := anonAdminWrites.SetMode(chatID, want); err != nil {
		log.Errorf("[Admin] Failed to set anon admin mode for chat %d: %v", chatID, err)
		return anonAdminApplyResult{Outcome: anonAdminSaveFailed, Key: "admin_anon_admin_db_error", On: current, Err: err}
	}
	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), greetingApplyTimeout)
	defer cancel()
	stored, err := admin.LoadAnonAdminContext(readCtx, chatID)
	if err != nil {
		log.Warnf("[Admin] read back the anon admin mode of chat %d: %v", chatID, err)
		stored = want
	}
	return anonAdminApplyResult{Outcome: anonAdminApplied, Key: now, On: stored}
}

// anonAdminChange applies the mode an owner asked for through applyAnonAdmin and returns the text
// /anonadmin replies with. A failed save is answered here, as the command always did, with the
// plain error text, and reported as failed so the caller sends nothing more.
func anonAdminChange(c *helpers.CommandContext, current, want bool) (string, bool) {
	ctx, cancel := greetingApplyContext()
	defer cancel()
	result := applyAnonAdmin(ctx, c.Chat.Id, current, want)
	text, _ := c.Tr.GetString(result.Key)
	if result.Outcome == anonAdminSaveFailed {
		_, _ = c.Msg.Reply(c.Bot, text, formatting.Shtml())
		return "", true
	}
	return fmt.Sprintf(text, formatting.HtmlEscape(c.Chat.Title)), false
}

func (m moduleStruct) anonAdmin(c *helpers.CommandContext) error {
	chat := c.Chat
	msg := c.Msg
	user := c.User
	args := c.Ctx.Args()

	tr := c.Tr
	var text string

	adminSettings := admin.GetAdminSettings(chat.Id)

	if len(args) == 1 {
		if adminSettings.AnonAdmin {
			temp, _ := tr.GetString(strings.ToLower(m.moduleName) + "_anon_admin_enabled")
			text = fmt.Sprintf(temp, formatting.HtmlEscape(chat.Title))
		} else {
			temp, _ := tr.GetString(strings.ToLower(m.moduleName) + "_anon_admin_disabled")
			text = fmt.Sprintf(temp, formatting.HtmlEscape(chat.Title))
		}
	} else {
		if !chat_status.RequireUserOwner(c.Bot, c.Ctx, nil, user.Id) {
			chat_status.NewPermissionResponder(c.Bot).Respond(c.Ctx, "chat_status_owner_cmd_error", "chat_status_owner_button_error", chat_status.WithReply())
			return ext.EndGroups
		}
		defer commandAudit(c.Bot, c.Ctx, c.Chat, settingsPageAnon).done()
		switch args[1] {
		case "on", "true", "yes":
			var failed bool
			if text, failed = anonAdminChange(c, adminSettings.AnonAdmin, true); failed {
				return ext.EndGroups
			}
		case "off", "no", "false":
			var failed bool
			if text, failed = anonAdminChange(c, adminSettings.AnonAdmin, false); failed {
				return ext.EndGroups
			}
		default:
			text, _ = tr.GetString(strings.ToLower(m.moduleName) + "_anon_admin_invalid_arg")
		}
	}

	_, err := msg.Reply(c.Bot, text, formatting.Shtml())
	if err != nil {
		log.Error(err)
		return err
	}

	return ext.EndGroups
}

func (moduleStruct) adminCache(c *helpers.CommandContext) error {
	b := c.Bot
	chat := c.Chat
	msg := c.Msg
	user := c.User
	if user == nil {
		return ext.EndGroups
	}

	var err error

	// Only an administrator or the creator may reload the list. The sender's status is read live and
	// not from the admin cache, because a stale cache is what this command repairs. An anonymous admin
	// posts as the group itself, which only an administrator can do, so that sender needs no lookup.
	anonymousAdmin := c.Ctx != nil && c.Ctx.EffectiveSender != nil && c.Ctx.EffectiveSender.IsAnonymousAdmin()
	if !anonymousAdmin {
		userMember, memberErr := chat.GetMember(b, user.Id, nil)
		if memberErr != nil {
			log.Errorf("[Admin] Failed to get member %d: %v", user.Id, memberErr)
			errorText, _ := c.Tr.GetString("admin_check_status_failed")
			_, _ = msg.Reply(b, errorText, formatting.Shtml())
			return ext.EndGroups
		}
		mem := userMember.MergeChatMember()
		if mem.Status != "administrator" && mem.Status != "creator" {
			errorText, _ := c.Tr.GetString("admin_need_admin")
			_, err = msg.Reply(b, errorText, nil)
			if err != nil {
				log.Error(err)
			}
			return ext.EndGroups
		}
	}
	if !chat_status.RequireBotAdmin(b, c.Ctx, nil) {
		chat_status.NewPermissionResponder(b).Respond(c.Ctx, "chat_status_bot_not_admin", "", chat_status.WithReply())
		return ext.EndGroups
	}
	if !chat_status.RequireGroup(b, c.Ctx, nil) {
		chat_status.NewPermissionResponder(b).Respond(c.Ctx, "chat_status_group_only_error", "", chat_status.WithReply())
		return ext.EndGroups
	}

	cache.LoadAdminCache(b, chat.Id)

	k, _ := c.Tr.GetString("commonstrings_admin_cache_cache_reloaded")
	_, err = msg.Reply(b, k, formatting.Shtml())
	if err != nil {
		log.Error(err)
		return err
	}

	return ext.EndGroups
}

var (
	adminlistDesc = helpers.CommandDescriptor{
		Name:        "adminlist",
		Disableable: true,
		RequiredChecks: []helpers.CheckFunc{
			helpers.CheckDisabled("adminlist"),
			helpers.RequireBotAdmin(),
			helpers.RequireGroup(),
		},
	}
	promoteDesc = helpers.CommandDescriptor{
		Name: "promote",
		RequiredChecks: []helpers.CheckFunc{
			helpers.RequireGroup(),
			helpers.RequireBotAdmin(),
			helpers.RequireUserAdmin(),
			requireProvenSender,
			helpers.CanUserPromote(),
			helpers.CanBotPromote(),
		},
	}
	demoteDesc = helpers.CommandDescriptor{
		Name: "demote",
		RequiredChecks: []helpers.CheckFunc{
			helpers.RequireGroup(),
			helpers.RequireBotAdmin(),
			helpers.RequireUserAdmin(),
			requireProvenSender,
			helpers.CanUserPromote(),
			helpers.CanBotPromote(),
		},
	}
	setTitleDesc = helpers.CommandDescriptor{
		Name: "title",
		RequiredChecks: []helpers.CheckFunc{
			helpers.RequireGroup(),
			helpers.RequireUserAdmin(),
			helpers.RequireBotAdmin(),
			requireProvenSender,
			helpers.CanUserPromote(),
			helpers.CanBotPromote(),
		},
	}
	getinvitelinkDesc = helpers.CommandDescriptor{
		Name: "invitelink",
		RequiredChecks: []helpers.CheckFunc{
			helpers.RequireGroup(),
			helpers.RequireBotAdmin(),
			helpers.CanInvite(),
		},
	}
	clearAdminCacheDesc = helpers.CommandDescriptor{
		Name: "clearadmincache",
		RequiredChecks: []helpers.CheckFunc{
			helpers.RequireGroup(),
			helpers.RequireBotAdmin(),
			helpers.RequireUserAdmin(),
		},
	}
	anonAdminDesc = helpers.CommandDescriptor{
		Name: "anonadmin",
		RequiredChecks: []helpers.CheckFunc{
			helpers.RequireGroup(),
			helpers.RequireBotAdmin(),
		},
	}
	setGTitleDesc = helpers.CommandDescriptor{
		Name:    "setgtitle",
		Aliases: []string{"setgrouptitle"},
		RequiredChecks: []helpers.CheckFunc{
			helpers.RequireGroup(),
			helpers.RequireBotAdmin(),
			helpers.RequireUserAdmin(),
			helpers.CanUserChangeInfo(),
			helpers.CanBotChangeInfo(),
		},
	}
	setGPicDesc = helpers.CommandDescriptor{
		Name:    "setgpic",
		Aliases: []string{"setgrouppic"},
		RequiredChecks: []helpers.CheckFunc{
			helpers.RequireGroup(),
			helpers.RequireBotAdmin(),
			helpers.RequireUserAdmin(),
			helpers.CanUserChangeInfo(),
			helpers.CanBotChangeInfo(),
		},
	}
	setGDescDesc = helpers.CommandDescriptor{
		Name:    "setgdesc",
		Aliases: []string{"setgroupdesc", "setdescription"},
		RequiredChecks: []helpers.CheckFunc{
			helpers.RequireGroup(),
			helpers.RequireBotAdmin(),
			helpers.RequireUserAdmin(),
			helpers.CanUserChangeInfo(),
			helpers.CanBotChangeInfo(),
		},
	}
)

func LoadAdmin(dispatcher *ext.Dispatcher) {
	SetModuleEnabled("Admin", true)

	helpers.WrapCommand(dispatcher, adminlistDesc, adminModule.adminlist)
	helpers.WrapCommand(dispatcher, promoteDesc, adminModule.promote)
	helpers.WrapCommand(dispatcher, demoteDesc, adminModule.demote)
	helpers.WrapCommand(dispatcher, setTitleDesc, adminModule.setTitle)
	helpers.WrapCommand(dispatcher, getinvitelinkDesc, adminModule.getinvitelink)
	helpers.WrapCommand(dispatcher, clearAdminCacheDesc, adminModule.clearAdminCache)
	helpers.WrapCommand(dispatcher, anonAdminDesc, adminModule.anonAdmin)
	helpers.WrapCommand(dispatcher, setGTitleDesc, adminModule.setGTitle)
	helpers.WrapCommand(dispatcher, setGPicDesc, adminModule.setGPic)
	helpers.WrapCommand(dispatcher, setGDescDesc, adminModule.setGDesc)

	dispatcher.AddHandler(helpers.NewBotCommand("admincache", func(b *gotgbot.Bot, ctx *ext.Context) error {
		defer error_handling.RecoverFromPanic("admincache", "admin")
		c, err := helpers.BuildCommandContext(b, ctx)
		if err != nil {
			return ext.EndGroups
		}
		return adminModule.adminCache(c)
	}))
}

func (moduleStruct) clearAdminCache(c *helpers.CommandContext) error {
	chat := c.Chat
	msg := c.Msg

	m := cache.GetMarshal()
	if m == nil {
		return ext.EndGroups
	}
	err := cache.ClearAdminCache(chat.Id)
	if err != nil {
		log.Error(err)
		return err
	}
	log.Infof("[Admin] Cleared admin cache for %d", chat.Id)

	text, _ := c.Tr.GetString("admin_cache_cleared")
	_, err = msg.Reply(c.Bot, text, formatting.Shtml())
	if err != nil {
		log.Error(err)
		return err
	}

	return ext.EndGroups
}

func (m moduleStruct) promoteAnonAdmin(b *gotgbot.Bot, ctx *ext.Context) error {
	c, err := helpers.BuildCommandContext(b, ctx)
	if err != nil {
		return ext.EndGroups
	}
	if !chat_status.CanUserPromote(b, ctx, nil, ctx.EffectiveUser.Id) {
		return ext.EndGroups
	}
	if !chat_status.CanBotPromote(b, ctx, nil) {
		return ext.EndGroups
	}
	return m.promote(c)
}

func (m moduleStruct) demoteAnonAdmin(b *gotgbot.Bot, ctx *ext.Context) error {
	c, err := helpers.BuildCommandContext(b, ctx)
	if err != nil {
		return ext.EndGroups
	}
	if !chat_status.CanUserPromote(b, ctx, nil, ctx.EffectiveUser.Id) {
		return ext.EndGroups
	}
	if !chat_status.CanBotPromote(b, ctx, nil) {
		return ext.EndGroups
	}
	return m.demote(c)
}

func (m moduleStruct) setTitleAnonAdmin(b *gotgbot.Bot, ctx *ext.Context) error {
	c, err := helpers.BuildCommandContext(b, ctx)
	if err != nil {
		return ext.EndGroups
	}
	if !chat_status.CanUserPromote(b, ctx, nil, ctx.EffectiveUser.Id) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_promote_cmd_error", "chat_status_promote_button_error")
		return ext.EndGroups
	}
	if !chat_status.CanBotPromote(b, ctx, nil) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_bot_promote_error", "")
		return ext.EndGroups
	}
	return m.setTitle(c)
}

func init() {
	RegisterLegacyModule("Admin", 30, LoadAdmin)
	RegisterAnonymousAdminHandler("promote", adminModule.promoteAnonAdmin)
	RegisterAnonymousAdminHandler("demote", adminModule.demoteAnonAdmin)
	RegisterAnonymousAdminHandler("title", adminModule.setTitleAnonAdmin)
}
