package modules

import (
	"fmt"
	"html"
	"slices"
	"strings"

	log "github.com/sirupsen/logrus"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db/disabling"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

var disablingModule = moduleStruct{moduleName: "Disabling"}

type toggleCmdConfig struct {
	emptyArgsMsgKey  string
	noCmdMsgKey      string
	successMsgKey    string
	unknownCmdMsgKey string
	dbOp             func(int64, string) error
	actionName       string
}

// disablingUnknownMax is how many unknown names one answer lists.
const disablingUnknownMax = 20

// disablingUnknownList lists unknown names for one answer: at most disablingUnknownMax, each cut to 64 runes, with
// an ellipsis for the rest.
func disablingUnknownList(cmds []string) string {
	shown := make([]string, 0, disablingUnknownMax+1)
	for _, cmd := range cmds {
		if len(shown) == disablingUnknownMax {
			shown = append(shown, "…")
			break
		}
		shown = append(shown, lockdownCapRunes(cmd, 64))
	}
	return strings.Join(shown, "\n-")
}

func (moduleStruct) toggleCommands(enable bool) func(*gotgbot.Bot, *ext.Context) error {
	return func(b *gotgbot.Bot, ctx *ext.Context) error {
		msg := ctx.EffectiveMessage
		connectedChat := chat_status.IsUserConnected(b, ctx, true, true)
		if connectedChat == nil {
			return ext.EndGroups
		}
		ctx.EffectiveChat = connectedChat
		chat := ctx.EffectiveChat
		user := chat_status.RequireUser(b, ctx)
		if user == nil || !requireChangeInfoRight(b, ctx, chat, user.Id) {
			return ext.EndGroups
		}
		args := ctx.Args()[1:]
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))

		var cfg toggleCmdConfig
		if enable {
			cfg = toggleCmdConfig{
				emptyArgsMsgKey:  "disabling_no_command_reenable",
				noCmdMsgKey:      "disabling_no_command_reenable",
				successMsgKey:    "disabling_enabled_successfully",
				unknownCmdMsgKey: "disabling_unknown_reenable",
				dbOp:             disabling.EnableCMD,
				actionName:       "enable",
			}
		} else {
			cfg = toggleCmdConfig{
				emptyArgsMsgKey:  "disabling_no_command_specified",
				noCmdMsgKey:      "disabling_no_command_specified",
				successMsgKey:    "disabling_disabled_successfully",
				unknownCmdMsgKey: "disabling_unknown_command",
				dbOp:             disabling.DisableCMD,
				actionName:       "disable",
			}
		}

		if len(args) == 0 {
			text, _ := tr.GetString(cfg.emptyArgsMsgKey)
			_, err := msg.Reply(b, text, formatting.Shtml())
			if err != nil {
				log.Error(err)
				return err
			}
			return ext.EndGroups
		}

		toToggle := make([]string, 0, len(args))
		unknownCmds := make([]string, 0, len(args))

		seen := make(map[string]bool, len(args))
		for _, cmd := range args {
			cmd = strings.ToLower(cmd)
			if seen[cmd] {
				continue
			}
			seen[cmd] = true
			if helpers.IsDisableable(cmd) {
				toToggle = append(toToggle, cmd)
			} else {
				unknownCmds = append(unknownCmds, cmd)
			}
		}

		defer commandDisabled(b, ctx, chat)()
		failedCmds := make([]string, 0, len(toToggle))
		for _, cmd := range toToggle {
			if err := cfg.dbOp(chat.Id, cmd); err != nil {
				failedCmds = append(failedCmds, cmd)
				log.Errorf("[Disabling] Failed to %s command '%s' in chat %d: %v", cfg.actionName, cmd, chat.Id, err)
			}
		}

		successCmds := make([]string, 0, len(toToggle))
		for _, cmd := range toToggle {
			if !slices.Contains(failedCmds, cmd) {
				successCmds = append(successCmds, cmd)
			}
		}

		if len(successCmds) > 0 {
			temp, _ := tr.GetString(cfg.successMsgKey)
			text := fmt.Sprintf(temp, disablingCommandList(successCmds))
			_, err := msg.Reply(b, text, formatting.Shtml())
			if err != nil {
				log.Error(err)
				return err
			}
		}

		if len(unknownCmds) > 0 {
			temp, _ := tr.GetString(cfg.unknownCmdMsgKey)
			text := fmt.Sprintf(temp, disablingUnknownList(unknownCmds))
			_, err := msg.Reply(b, text, nil)
			if err != nil {
				log.Error(err)
				return err
			}
		}

		return ext.EndGroups
	}
}

func (m moduleStruct) disable(b *gotgbot.Bot, ctx *ext.Context) error {
	return m.toggleCommands(false)(b, ctx)
}

func (m moduleStruct) enable(b *gotgbot.Bot, ctx *ext.Context) error {
	return m.toggleCommands(true)(b, ctx)
}

func (moduleStruct) disableable(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage

	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
	text, _ := tr.GetString("disabling_disableable_commands")
	text += disablingCommandList(helpers.DisableableCommands())

	_, err := msg.Reply(b, text, formatting.Shtml())
	if err != nil {
		log.Error(err)
		return err
	}

	return ext.EndGroups
}

func (moduleStruct) disabled(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	if chat_status.CheckDisabledCmd(b, msg, "disabled") {
		return ext.EndGroups
	}
	connectedChat := chat_status.IsUserConnected(b, ctx, false, true)
	if connectedChat == nil {
		return ext.EndGroups
	}
	ctx.EffectiveChat = connectedChat
	chat := ctx.EffectiveChat

	var replyMsgId int64

	if reply := msg.ReplyToMessage; reply != nil {
		replyMsgId = reply.MessageId
	} else {
		replyMsgId = msg.MessageId
	}

	disabled := disabling.GetChatDisabledCMDs(chat.Id)

	if len(disabled) == 0 {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("disabling_no_disabled_commands")
		_, err := msg.Reply(b, text,
			&gotgbot.SendMessageOpts{
				ReplyParameters: &gotgbot.ReplyParameters{
					MessageId:                replyMsgId,
					AllowSendingWithoutReply: true,
				},
			},
		)
		if err != nil {
			log.Error(err)
			return err
		}
	} else {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("disabling_disabled_commands")
		slices.Sort(disabled)
		text += disablingCommandList(disabled)
		_, err := msg.Reply(b, text, formatting.Shtml())
		if err != nil {
			log.Error(err)
			return err
		}
	}

	return ext.EndGroups
}

func (moduleStruct) disabledel(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	connectedChat := chat_status.IsUserConnected(b, ctx, true, true)
	if connectedChat == nil {
		return ext.EndGroups
	}
	ctx.EffectiveChat = connectedChat
	chat := ctx.EffectiveChat
	args := ctx.Args()[1:]
	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))

	var text string

	if len(args) >= 1 {
		user := chat_status.RequireUser(b, ctx)
		if user == nil || !requireChangeInfoRight(b, ctx, chat, user.Id) {
			return ext.EndGroups
		}
		param := strings.ToLower(args[0])
		switch param {
		case "on", "true", "yes":
			defer commandSetting(b, chat, actorOfCommand(ctx), "log_w_disabledel", disableDelRead(chat.Id))()
			if err := disabling.ToggleDel(chat.Id, true); err != nil {
				log.Errorf("[Disabling] Failed to enable delete mode for chat %d: %v", chat.Id, err)
				text, _ = tr.GetString("common_settings_save_failed")
			} else {
				text, _ = tr.GetString("disabling_delete_enabled")
			}
		case "off", "false", "no":
			defer commandSetting(b, chat, actorOfCommand(ctx), "log_w_disabledel", disableDelRead(chat.Id))()
			if err := disabling.ToggleDel(chat.Id, false); err != nil {
				log.Errorf("[Disabling] Failed to disable delete mode for chat %d: %v", chat.Id, err)
				text, _ = tr.GetString("common_settings_save_failed")
			} else {
				text, _ = tr.GetString("disabling_delete_disabled")
			}
		default:
			text, _ = tr.GetString("disabling_invalid_option")
		}
	} else {
		currStatus := disabling.ShouldDel(chat.Id)
		if currStatus {
			text, _ = tr.GetString("disabling_delete_current_enabled")
		} else {
			text, _ = tr.GetString("disabling_delete_current_disabled")
		}
	}

	_, err := msg.Reply(b, text, formatting.Shtml())
	if err != nil {
		log.Error(err)
		return err
	}

	return ext.EndGroups
}

func LoadDisabling(dispatcher *ext.Dispatcher) {
	SetModuleEnabled(disablingModule.moduleName, true)

	dispatcher.AddHandler(helpers.NewBotCommand("disable", disablingModule.disable))
	dispatcher.AddHandler(helpers.NewBotCommand("disableable", disablingModule.disableable))
	dispatcher.AddHandler(helpers.NewBotCommand("disabled", disablingModule.disabled))
	helpers.AddCmdToDisableable("disabled")
	dispatcher.AddHandler(helpers.NewBotCommand("disabledel", disablingModule.disabledel))
	dispatcher.AddHandler(helpers.NewBotCommand("enable", disablingModule.enable))
}

func init() {
	RegisterLegacyModule("Disabling", 180, LoadDisabling)
	RegisterAnonymousAdminHandler("disable", disablingModule.disable)
	RegisterAnonymousAdminHandler("enable", disablingModule.enable)
	RegisterAnonymousAdminHandler("disabledel", disablingModule.disabledel)
}

// disablingCommandList is a list of command names, one per line under a bullet, each escaped for HTML.
func disablingCommandList(names []string) string {
	var sb strings.Builder
	for _, name := range names {
		sb.WriteString("\n• <code>")
		sb.WriteString(html.EscapeString(name))
		sb.WriteString("</code>")
	}
	return sb.String()
}
