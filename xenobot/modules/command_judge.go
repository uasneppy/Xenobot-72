package modules

import (
	"errors"
	"slices"
	"strings"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

// A command the bot handles ends the update at group 0, before the groups that judge messages (2 to
// 7), so anything written after "/rules" would pass every rule of the group. commandJudgeWatcher
// therefore runs the same judges on such a message before the command does, and ends the update when
// one of them removes it. The judges' own registrations go through unlessCommandJudged, so a command
// whose handler does not end the update, or sits in a later group, is not judged a second time.
//
// A bare command ("/rules") says nothing, so only antiflood and the locks see it. The locks
// "messages" and "all" leave a command of words alone (locksForMessage).

// commandJudgeGroup is the users tracker's group, whose handler is registered first: the chat's and the
// member's rows exist before a judge needs them, and every command handler comes later.
const commandJudgeGroup = -1

// commandJudgedKey is the ctx.Data mark of an update whose judges have run.
const commandJudgedKey = "command.judged"

type commandJudge struct {
	name string
	// always judges a bare command too.
	always bool
	run    handlers.Response
}

// commandJudges are the judges of groups 2 to 7 in their order there.
var commandJudges = []commandJudge{
	{name: "raidAI", run: lockdownModule.raidAIWatcher},
	{name: "aispam", run: aispamModule.checkAISpam},
	{name: "antiflood", always: true, run: antifloodModule.checkFlood},
	{name: "locks", always: true, run: locksModule.permHandler},
	{name: "restrictions", always: true, run: locksModule.restHandler},
	{name: "blacklist", run: blacklistsModule.blacklistWatcher},
	{name: "newcomers", run: blacklistsModule.newcomerWatcher},
	{name: "repeats", run: blacklistsModule.repeatWatcher},
}

// unlessCommandJudged wraps a judge's registration: an update commandJudgeWatcher judged passes.
func unlessCommandJudged(run handlers.Response) handlers.Response {
	return func(b *gotgbot.Bot, ctx *ext.Context) error {
		if judged, _ := ctx.Data[commandJudgedKey].(bool); judged {
			return ext.ContinueGroups
		}
		return run(b, ctx)
	}
}

// ownBotCommand reports a message that runs one of this bot's commands.
func ownBotCommand(b *gotgbot.Bot, msg *gotgbot.Message) bool {
	name, ok := botCommandName(b, msg)
	return ok && helpers.IsBotCommand(name)
}

// commandWordsOnly reports a command message that holds words alone: no forward, link, media or quote
// from another chat.
func commandWordsOnly(msg *gotgbot.Message) bool {
	return msg.Caption == "" && !newcomerIsForward(msg) && !newcomerHasMedia(msg) &&
		!newcomerHasLink(msg, moderationViewOf(msg))
}

// commandIsBare reports a command message with nothing in it beside the command.
func commandIsBare(msg *gotgbot.Message) bool {
	return commandWordsOnly(msg) && len(strings.Fields(moderationViewOf(msg).MatchText())) <= 1
}

type commandJudgeHandler struct{}

func (commandJudgeHandler) Name() string { return "command_judge" }

// CheckUpdate takes a group message that a command handler of this bot would take. A bot's message and
// a linked channel's post run no command, so the judges see those in their own groups.
func (commandJudgeHandler) CheckUpdate(b *gotgbot.Bot, ctx *ext.Context) bool {
	msg := ctx.Message
	return msg != nil && (msg.Chat.Type == gotgbot.ChatTypeGroup || msg.Chat.Type == gotgbot.ChatTypeSupergroup) &&
		ctx.EffectiveSender != nil && !ctx.EffectiveSender.IsBot() &&
		!helpers.IsAutomaticForward(msg) && ownBotCommand(b, msg)
}

func (commandJudgeHandler) HandleUpdate(b *gotgbot.Bot, ctx *ext.Context) error {
	return commandJudgeWatcher(b, ctx)
}

// commandJudgeWatcher returns ext.EndGroups for a message a rule is removing, so its command does not
// run, and ext.ContinueGroups otherwise. The AI filter answers after the update, so it stops no command.
func commandJudgeWatcher(b *gotgbot.Bot, ctx *ext.Context) error {
	bare := commandIsBare(ctx.Message)
	if !bare {
		// The flood watchers of raid detection leave out what a command takes; one that says more is an
		// item like any other. Its key is the message, so the late watcher cannot count it twice.
		_ = lockdownModule.raidFloodLateWatcher(b, ctx)
	}
	ended := false
	for _, judge := range commandJudges {
		if bare && !judge.always {
			continue
		}
		err := runCommandJudge(judge, b, ctx)
		if errors.Is(err, ext.EndGroups) {
			ended = true
			break
		}
		if err != nil && !errors.Is(err, ext.ContinueGroups) {
			log.WithField("chat_id", ctx.Message.Chat.Id).Errorf("[CommandJudge] %s: %v", judge.name, err)
		}
	}
	newcomerMemo(ctx, commandJudgedKey, true)
	if ended || updateRemovedByModeration(ctx) {
		return ext.EndGroups
	}
	return ext.ContinueGroups
}

// runCommandJudge keeps a judge's panic from skipping the ones after it.
func runCommandJudge(judge commandJudge, b *gotgbot.Bot, ctx *ext.Context) (err error) {
	defer error_handling.RecoverFromPanic("commandJudge", judge.name)
	return judge.run(b, ctx)
}

// commandLocks are the locks that would remove every command a member writes.
var commandLocks = []string{"messages", "all"}

// locksForMessage is the chat's locks as they apply to the update's message: a new command of words
// alone is spared by commandLocks, so /report and /rules answer in a group locked for messages.
func locksForMessage(b *gotgbot.Bot, ctx *ext.Context, chatLocks map[string]bool) map[string]bool {
	msg := ctx.Message
	if msg == nil || !slices.ContainsFunc(commandLocks, func(kind string) bool { return chatLocks[kind] }) ||
		!ownBotCommand(b, msg) || !commandWordsOnly(msg) {
		return chatLocks
	}
	spared := make(map[string]bool, len(chatLocks))
	for kind, on := range chatLocks {
		spared[kind] = on && !slices.Contains(commandLocks, kind)
	}
	return spared
}

// LoadCommandJudge loads after Users, whose tracker shares its handler group.
func LoadCommandJudge(dispatcher *ext.Dispatcher) {
	dispatcher.AddHandlerToGroup(commandJudgeHandler{}, commandJudgeGroup)
}

func init() {
	RegisterLegacyModule("CommandJudge", 244, LoadCommandJudge)
}
