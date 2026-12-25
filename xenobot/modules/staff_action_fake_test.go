//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/staff"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/ratelimit"
)

// staffFakeMember is the stored state of one member of one fake chat.
type staffFakeMember struct {
	Status             string
	IsMember           bool
	CanSendMessages    bool
	CanRestrictMembers bool
	CanChangeInfo      bool
	Anonymous          bool // an anonymous administrator
	UntilDate          int64
	// Perms is the full permission set of a restricted member. When it is set,
	// getChatMember reports every can_* flag from it (can_send_messages included)
	// and restrictChatMember stores the permission set it was sent. A record
	// without Perms reports exactly the fields it always did.
	Perms *gotgbot.ChatPermissions
}

// staffFakeProfile is the name fields the fake reports for a user in every getChatMember
// answer built from a member record. The zero value keeps the fake's old "User<id>" first
// name and no last name or username, so a test that never calls setProfile sees what it
// always saw.
type staffFakeProfile struct {
	First, Last, Username string
}

// staffSentMessage is one sendMessage the fake answered.
type staffSentMessage struct {
	ChatID    int64
	MessageID int64
	Params    map[string]any
}

// staffActionFake is a stateful gotgbot.BotClient. Unlike staffBotClient, whose
// getChatMember answers are static, it applies banChatMember, restrictChatMember
// and unbanChatMember to its member records with the Bot API server's semantics:
// restrictChatMember REPLACES the stored status (so it would silently lift a ban),
// and unbanChatMember with only_if_banned=false removes a current member. That is
// what lets tests prove a staff action never lifts a ban by accident.
type staffActionFake struct {
	*staffBotClient

	fmu       sync.Mutex
	records   map[[2]int64]*staffFakeMember
	profiles  map[int64]staffFakeProfile
	scripted  map[string][]error
	chatPerms map[int64]gotgbot.ChatPermissions
	usernames map[int64]string
	nextMsgID int64
	sentLog   []staffSentMessage
	// sendDate, when set, supplies the unix date of every message the fake answers a sendMessage
	// or an edit with; nil means 1, which is what every test written before the deletion queue
	// expects. The deletion environment sets it from deletionNow(), so no queued row lands in 1970.
	sendDate func() int64

	// gmu guards the delay, panic and in-flight bookkeeping. It is never held
	// while a request sleeps or panics.
	gmu         sync.Mutex
	delays      map[string]time.Duration
	panics      map[string]bool
	stamps      map[string][]time.Time
	inFlight    int
	maxInFlight int
}

func newStaffActionFake() *staffActionFake {
	return &staffActionFake{
		staffBotClient: newStaffBotClient(),
		records:        make(map[[2]int64]*staffFakeMember),
		profiles:       make(map[int64]staffFakeProfile),
		scripted:       make(map[string][]error),
		chatPerms:      make(map[int64]gotgbot.ChatPermissions),
		nextMsgID:      5000,
		delays:         make(map[string]time.Duration),
		panics:         make(map[string]bool),
		stamps:         make(map[string][]time.Time),
	}
}

// setDelay makes every "method" request addressed to chatID sleep for d before it
// is answered. The sleep happens outside every lock of the fake.
func (f *staffActionFake) setDelay(method string, chatID int64, d time.Duration) {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	f.delays[fmt.Sprintf("%s:%d", method, chatID)] = d
}

// setPanic makes every "method" request addressed to chatID panic.
func (f *staffActionFake) setPanic(method string, chatID int64) {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	f.panics[fmt.Sprintf("%s:%d", method, chatID)] = true
}

// setBotRole sets the bot's role (staffRole*) in chatID.
func (f *staffActionFake) setBotRole(chatID int64, role string) {
	f.smu.Lock()
	defer f.smu.Unlock()
	f.botRole[chatID] = role
}

// maxConcurrent is the most requests the fake ever had in flight at once.
func (f *staffActionFake) maxConcurrent() int {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	return f.maxInFlight
}

// enter counts a request as in flight and returns what the request must do
// before it is answered.
func (f *staffActionFake) enter(method string, chatID int64) (delay time.Duration, shouldPanic bool) {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	f.inFlight++
	if f.inFlight > f.maxInFlight {
		f.maxInFlight = f.inFlight
	}
	key := fmt.Sprintf("%s:%d", method, chatID)
	f.stamps[key] = append(f.stamps[key], time.Now())
	return f.delays[key], f.panics[key]
}

// requestTimes returns when each "method" request addressed to chatID arrived, in
// order. A request counts when it arrives, before any scripted delay or answer.
func (f *staffActionFake) requestTimes(method string, chatID int64) []time.Time {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	return append([]time.Time(nil), f.stamps[fmt.Sprintf("%s:%d", method, chatID)]...)
}

func (f *staffActionFake) leave() {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	f.inFlight--
}

// setMember stores the member record of userID in chatID.
func (f *staffActionFake) setMember(chatID, userID int64, m staffFakeMember) {
	f.fmu.Lock()
	defer f.fmu.Unlock()
	f.records[[2]int64{chatID, userID}] = &m
}

// grantAdmin makes userID an administrator of chatID holding exactly these rights, both in its own
// getChatMember record and in the admin list the cached checks read.
func (f *staffActionFake) grantAdmin(chatID, userID int64, restrict, changeInfo bool) {
	f.setMember(chatID, userID, staffFakeMember{
		Status:             gotgbot.ChatMemberStatusAdministrator,
		CanRestrictMembers: restrict,
		CanChangeInfo:      changeInfo,
	})
	f.listAdministrator(chatID, userID)
	f.smu.Lock()
	defer f.smu.Unlock()
	f.listedRights[[2]int64{chatID, userID}] = staffListedRights{Restrict: restrict, ChangeInfo: changeInfo}
}

// setProfile sets the first name, last name and username the fake reports for userID in
// every getChatMember answer built from a member record, so a restrict that replaces the
// record keeps the names. An empty first name keeps "User<id>".
func (f *staffActionFake) setProfile(userID int64, first, last, username string) {
	f.fmu.Lock()
	defer f.fmu.Unlock()
	f.profiles[userID] = staffFakeProfile{First: first, Last: last, Username: username}
}

// profile returns the profile set for userID, or the zero value.
func (f *staffActionFake) profile(userID int64) staffFakeProfile {
	f.fmu.Lock()
	defer f.fmu.Unlock()
	return f.profiles[userID]
}

// member returns a copy of the record of userID in chatID, or nil.
func (f *staffActionFake) member(chatID, userID int64) *staffFakeMember {
	f.fmu.Lock()
	defer f.fmu.Unlock()
	if m, ok := f.records[[2]int64{chatID, userID}]; ok {
		copied := *m
		return &copied
	}
	return nil
}

// script queues errors for "method" calls to chatID, popped first-in first-out.
// A nil entry lets that one call through.
func (f *staffActionFake) script(method string, chatID int64, errs ...error) {
	f.fmu.Lock()
	defer f.fmu.Unlock()
	key := fmt.Sprintf("%s:%d", method, chatID)
	f.scripted[key] = append(f.scripted[key], errs...)
}

// staffFake429 is Telegram's flood-control answer.
func staffFake429(retryAfter int64) error {
	return &gotgbot.TelegramError{
		Code:           429,
		Description:    fmt.Sprintf("Too Many Requests: retry after %d", retryAfter),
		ResponseParams: &gotgbot.ResponseParameters{RetryAfter: retryAfter},
	}
}

func staffFakeError(code int, description string) error {
	return &gotgbot.TelegramError{Code: code, Description: description}
}

func (f *staffActionFake) popScripted(method string, chatID int64) error {
	f.fmu.Lock()
	defer f.fmu.Unlock()
	key := fmt.Sprintf("%s:%d", method, chatID)
	queue := f.scripted[key]
	if len(queue) == 0 {
		return nil
	}
	f.scripted[key] = queue[1:]
	return queue[0]
}

// sentTo returns the sendMessage calls the fake answered for chatID, in order.
func (f *staffActionFake) sentTo(chatID int64) []staffSentMessage {
	// An automatic lockdown's notice and warning are sent from goroutines; read what
	// they sent only once they are done. Raid AI jobs can start that lockdown, so they
	// are waited for first, then the lockdown starts their verdicts asked for, then the posts.
	raidAIJobs.wait()
	raidAIFires.wait()
	raidPosts.wait()
	f.fmu.Lock()
	defer f.fmu.Unlock()
	var matched []staffSentMessage
	for _, sent := range f.sentLog {
		if sent.ChatID == chatID {
			matched = append(matched, sent)
		}
	}
	return matched
}

func staffParamInt(params map[string]any, key string) int64 {
	var n int64
	if value, ok := params[key]; ok {
		_, _ = fmt.Sscan(fmt.Sprint(value), &n)
	}
	return n
}

func staffParamBool(params map[string]any, key string) bool {
	value, ok := params[key].(bool)
	return ok && value
}

// staffImpliedPermissions applies the Bot API's implied-permission rule that
// restrictChatMember uses when use_independent_chat_permissions is false:
// can_send_other_messages or can_add_web_page_previews imply the seven send
// permissions, and can_send_polls implies can_send_messages (gotgbot's
// RestrictChatMemberOpts doc). It returns a copy; the input is not changed.
func staffImpliedPermissions(p gotgbot.ChatPermissions) gotgbot.ChatPermissions {
	if p.CanSendOtherMessages || p.CanAddWebPagePreviews {
		p.CanSendMessages = true
		p.CanSendAudios = true
		p.CanSendDocuments = true
		p.CanSendPhotos = true
		p.CanSendVideos = true
		p.CanSendVideoNotes = true
		p.CanSendVoiceNotes = true
	}
	if p.CanSendPolls {
		p.CanSendMessages = true
	}
	return p
}

func staffIsAdminStatus(status string) bool {
	return status == gotgbot.ChatMemberStatusCreator || status == gotgbot.ChatMemberStatusAdministrator
}

// staffFakeUserJSON is the user object of an answer: the profile's names, or "User<id>" and
// no other name field when none was set.
func staffFakeUserJSON(userID int64, profile staffFakeProfile) string {
	first := profile.First
	if first == "" {
		first = fmt.Sprintf("User%d", userID)
	}
	user := map[string]any{"id": userID, "is_bot": false, "first_name": first}
	if profile.Last != "" {
		user["last_name"] = profile.Last
	}
	if profile.Username != "" {
		user["username"] = profile.Username
	}
	raw, err := json.Marshal(user)
	if err != nil {
		panic(fmt.Sprintf("staffActionFake: marshal user: %v", err))
	}
	return string(raw)
}

func staffFakeMemberJSON(userID int64, m *staffFakeMember, profile staffFakeProfile) json.RawMessage {
	user := staffFakeUserJSON(userID, profile)
	switch m.Status {
	case gotgbot.ChatMemberStatusCreator:
		return json.RawMessage(fmt.Sprintf(`{"status":"creator","user":%s,"is_anonymous":false}`, user))
	case gotgbot.ChatMemberStatusAdministrator:
		return json.RawMessage(fmt.Sprintf(
			`{"status":"administrator","user":%s,"can_be_edited":false,"can_manage_chat":true,`+
				`"can_delete_messages":true,"can_manage_video_chats":false,"can_restrict_members":%t,"is_anonymous":%t,`+
				`"can_promote_members":false,"can_change_info":%t,"can_invite_users":true}`,
			user, m.CanRestrictMembers, m.Anonymous, m.CanChangeInfo))
	case gotgbot.ChatMemberStatusRestricted:
		if m.Perms != nil {
			return staffFakeRestrictedWithPerms(userID, m, profile)
		}
		return json.RawMessage(fmt.Sprintf(
			`{"status":"restricted","user":%s,"is_member":%t,"can_send_messages":%t,"until_date":%d}`,
			user, m.IsMember, m.CanSendMessages, m.UntilDate))
	case gotgbot.ChatMemberStatusKicked:
		return json.RawMessage(fmt.Sprintf(`{"status":"kicked","user":%s,"until_date":%d}`, user, m.UntilDate))
	default:
		return json.RawMessage(fmt.Sprintf(`{"status":%q,"user":%s}`, m.Status, user))
	}
}

// staffFakeRestrictedWithPerms is the getChatMember answer for a restricted member
// that carries a full permission set: every can_* flag comes from Perms.
func staffFakeRestrictedWithPerms(userID int64, m *staffFakeMember, profile staffFakeProfile) json.RawMessage {
	raw, err := json.Marshal(m.Perms)
	if err != nil {
		panic(fmt.Sprintf("staffActionFake: marshal permissions: %v", err))
	}
	out := map[string]any{}
	if err := json.Unmarshal(raw, &out); err != nil {
		panic(fmt.Sprintf("staffActionFake: unmarshal permissions: %v", err))
	}
	out["status"] = gotgbot.ChatMemberStatusRestricted
	out["user"] = json.RawMessage(staffFakeUserJSON(userID, profile))
	out["is_member"] = m.IsMember
	out["until_date"] = m.UntilDate
	answer, err := json.Marshal(out)
	if err != nil {
		panic(fmt.Sprintf("staffActionFake: marshal member: %v", err))
	}
	return answer
}

func staffFakeChatJSON(chatID int64) string {
	return fmt.Sprintf(`{"id":%d,"type":"supergroup","title":"Test Chat"}`, chatID)
}

// answerDate is the date of an answered message: sendDate's value, or 1 when it is not set.
func (f *staffActionFake) answerDate() int64 {
	if f.sendDate == nil {
		return 1
	}
	return f.sendDate()
}

// RequestWithContext implements gotgbot.BotClient. Scripted errors win. The
// methods that change or read a member are answered from the member records; any
// other method goes to the embedded staffBotClient, which records it. Every call
// is recorded exactly once.
func (f *staffActionFake) RequestWithContext(
	ctx context.Context,
	token, method string,
	params map[string]any,
	opts *gotgbot.RequestOpts,
) (json.RawMessage, error) {
	chatID := staffParamInt(params, "chat_id")
	delay, shouldPanic := f.enter(method, chatID)
	defer f.leave()
	if delay > 0 {
		time.Sleep(delay)
	}
	if shouldPanic {
		panic(fmt.Sprintf("staffActionFake: scripted panic in %s for chat %d", method, chatID))
	}
	if err := f.popScripted(method, chatID); err != nil {
		f.record(method, params)
		return nil, err
	}

	userID := staffParamInt(params, "user_id")
	key := [2]int64{chatID, userID}

	switch method {
	case "getChatMember":
		if userID == staffTestBotID {
			break
		}
		if rec := f.member(chatID, userID); rec != nil {
			f.record(method, params)
			return staffFakeMemberJSON(userID, rec, f.profile(userID)), nil
		}
	case "banChatMember":
		f.record(method, params)
		f.fmu.Lock()
		defer f.fmu.Unlock()
		if cur := f.records[key]; cur != nil && staffIsAdminStatus(cur.Status) {
			return nil, staffFakeError(400, "Bad Request: user is an administrator of the chat")
		}
		f.records[key] = &staffFakeMember{
			Status:    gotgbot.ChatMemberStatusKicked,
			UntilDate: staffParamInt(params, "until_date"),
		}
		return json.RawMessage(`true`), nil
	case "restrictChatMember":
		f.record(method, params)
		f.fmu.Lock()
		defer f.fmu.Unlock()
		cur := f.records[key]
		if cur != nil && staffIsAdminStatus(cur.Status) {
			return nil, staffFakeError(400, "Bad Request: user is an administrator of the chat")
		}
		wasMember := cur == nil ||
			cur.Status == gotgbot.ChatMemberStatusMember ||
			(cur.Status == gotgbot.ChatMemberStatusRestricted && cur.IsMember)
		var perms gotgbot.ChatPermissions
		if p, ok := params["permissions"].(gotgbot.ChatPermissions); ok {
			perms = p
		}
		stored := perms
		if !staffParamBool(params, "use_independent_chat_permissions") {
			stored = staffImpliedPermissions(perms)
		}
		f.records[key] = &staffFakeMember{
			Status:          gotgbot.ChatMemberStatusRestricted,
			IsMember:        wasMember,
			CanSendMessages: stored.CanSendMessages,
			UntilDate:       staffParamInt(params, "until_date"),
			Perms:           &stored,
		}
		return json.RawMessage(`true`), nil
	case "unbanChatMember":
		f.record(method, params)
		f.fmu.Lock()
		defer f.fmu.Unlock()
		cur := f.records[key]
		if staffParamBool(params, "only_if_banned") {
			if cur != nil && cur.Status == gotgbot.ChatMemberStatusKicked {
				f.records[key] = &staffFakeMember{Status: gotgbot.ChatMemberStatusLeft}
			}
			return json.RawMessage(`true`), nil
		}
		if cur != nil && staffIsAdminStatus(cur.Status) {
			return json.RawMessage(`true`), nil
		}
		f.records[key] = &staffFakeMember{Status: gotgbot.ChatMemberStatusLeft}
		return json.RawMessage(`true`), nil
	case "getChat":
		f.record(method, params)
		f.fmu.Lock()
		defer f.fmu.Unlock()
		out := map[string]any{"id": chatID, "type": "supergroup", "title": "Test Chat"}
		if perms, ok := f.chatPerms[chatID]; ok {
			out["permissions"] = perms
		}
		if name, ok := f.usernames[chatID]; ok {
			out["username"] = name // a user's chat, as Telegram names them now
		}
		raw, err := json.Marshal(out)
		if err != nil {
			return nil, err
		}
		return raw, nil
	case "sendMessage":
		f.record(method, params)
		f.fmu.Lock()
		defer f.fmu.Unlock()
		f.nextMsgID++
		copied := make(map[string]any, len(params))
		for k, v := range params {
			copied[k] = v
		}
		f.sentLog = append(f.sentLog, staffSentMessage{ChatID: chatID, MessageID: f.nextMsgID, Params: copied})
		return json.RawMessage(fmt.Sprintf(`{"message_id":%d,"date":%d,"chat":%s}`, f.nextMsgID, f.answerDate(), staffFakeChatJSON(chatID))), nil
	case "editMessageText":
		f.record(method, params)
		return json.RawMessage(fmt.Sprintf(
			`{"message_id":%d,"date":%d,"chat":%s,"text":"edited"}`,
			staffParamInt(params, "message_id"), f.answerDate(), staffFakeChatJSON(chatID))), nil
	}
	return f.staffBotClient.RequestWithContext(ctx, token, method, params, opts)
}

// staffKeyboardOf reads the inline keyboard out of a recorded reply_markup
// parameter, which is a struct value, not JSON text.
func staffKeyboardOf(value any) [][]gotgbot.InlineKeyboardButton {
	switch markup := value.(type) {
	case gotgbot.InlineKeyboardMarkup:
		return markup.InlineKeyboard
	case *gotgbot.InlineKeyboardMarkup:
		if markup != nil {
			return markup.InlineKeyboard
		}
	}
	return nil
}

// staffActionEnv is a Staff Group with linked groups, a creator who made them
// all, an issuer who is an administrator with the restrict right in every linked
// group, a real dispatcher with the StaffActions and Staff modules loaded, and
// miniredis behind the card.
type staffActionEnv struct {
	t          *testing.T
	fake       *staffActionFake
	bot        *gotgbot.Bot
	dispatcher *ext.Dispatcher
	staffChat  int64
	groups     []int64
	owner      int64
	issuer     gotgbot.User

	mu         sync.Mutex
	nextUpdate int64
}

// withFastStaffPacer installs a pacer with a 1 ms interval and a 5 ms retry_after
// unit as staffActionPacer for the test, so a 429 costs milliseconds and not
// seconds and the production pacer's 100 ms spacing does not slow the suite.
func withFastStaffPacer(t *testing.T) {
	t.Helper()
	previous := staffActionPacer
	staffActionPacer = ratelimit.NewTelegramPacer(ratelimit.TelegramPacerOptions{
		NextKey:        "xenobot:staff:pace:next",
		BlockKey:       "xenobot:staff:pace:block",
		Interval:       time.Millisecond,
		MaxRetries:     3,
		MaxWait:        60 * time.Second,
		RetryAfterUnit: 5 * time.Millisecond,
	})
	t.Cleanup(func() { staffActionPacer = previous })
}

func newStaffActionEnv(t *testing.T, groupCount int) *staffActionEnv {
	t.Helper()
	withMiniredis(t)
	withStaffLocale(t)
	withFastStaffPacer(t)

	fake := newStaffActionFake()
	bot := newModuleTestBot(fake.moduleBotClient)
	bot.BotClient = fake

	env := &staffActionEnv{
		t:          t,
		fake:       fake,
		bot:        bot,
		staffChat:  uniqueModuleChatID(),
		owner:      uniqueLinkOwnerID(),
		issuer:     gotgbot.User{Id: uniqueLinkOwnerID() + 7, FirstName: "Iss<i>uer"},
		nextUpdate: 100,
	}
	ids := []int64{env.staffChat}
	for i := 0; i < groupCount; i++ {
		env.groups = append(env.groups, uniqueModuleChatID())
	}
	ids = append(ids, env.groups...)
	staffCleanup(t, ids...)

	for _, id := range ids {
		fake.setCreator(id, env.owner)
	}
	if _, err := staff.CreateStaffGroup(env.staffChat, env.owner, "Staff HQ"); err != nil {
		t.Fatalf("create Staff Group: %v", err)
	}
	for i, group := range env.groups {
		link := &models.StaffGroupLink{
			GroupChatID: group,
			StaffChatID: env.staffChat,
			OwnerUserID: env.owner,
			GroupTitle:  fmt.Sprintf("Group %c", 'A'+i),
		}
		if err := staff.CreateLink(link); err != nil {
			t.Fatalf("create link: %v", err)
		}
		fake.setMember(group, env.issuer.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusAdministrator, CanRestrictMembers: true})
	}

	env.dispatcher = ext.NewDispatcher(&ext.DispatcherOpts{MaxRoutines: -1})
	LoadStaffActions(env.dispatcher)
	LoadStaff(env.dispatcher)
	return env
}

func (e *staffActionEnv) staffChatObj() gotgbot.Chat {
	return gotgbot.Chat{Id: e.staffChat, Type: "supergroup", Title: "Staff HQ"}
}

func (e *staffActionEnv) updateID() int64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.nextUpdate++
	return e.nextUpdate
}

// process runs one update through the real dispatcher.
func (e *staffActionEnv) process(update *gotgbot.Update) {
	e.t.Helper()
	if err := e.dispatcher.ProcessUpdate(e.bot, update, nil); err != nil {
		e.t.Fatalf("ProcessUpdate(%d) error = %v", update.UpdateId, err)
	}
}

// messageUpdate builds a plain text message update in chat from from.
func (e *staffActionEnv) messageUpdate(chat gotgbot.Chat, from *gotgbot.User, text string) *gotgbot.Update {
	id := e.updateID()
	return &gotgbot.Update{
		UpdateId: id,
		Message: &gotgbot.Message{
			MessageId: id,
			Date:      1,
			Chat:      chat,
			From:      from,
			Text:      text,
		},
	}
}

// send runs a message in the Staff Group as from.
func (e *staffActionEnv) send(from gotgbot.User, text string) {
	e.t.Helper()
	e.process(e.messageUpdate(e.staffChatObj(), &from, text))
}

// card returns the token and message ID of the last confirm card sent to the
// Staff Group.
func (e *staffActionEnv) card() (token string, msgID int64) {
	e.t.Helper()
	sent := e.fake.sentTo(e.staffChat)
	for i := len(sent) - 1; i >= 0; i-- {
		for _, row := range staffKeyboardOf(sent[i].Params["reply_markup"]) {
			for _, button := range row {
				decoded, ok := decodeCallbackData(button.CallbackData, staffCallbackNamespace)
				if ok && decoded.Fields["a"] == staffActRunConfirm {
					return decoded.Fields["t"], sent[i].MessageID
				}
			}
		}
	}
	e.t.Fatalf("no confirm card was sent to the Staff Group")
	return "", 0
}

// tapData runs a callback query with raw data on message msgID of chat.
func (e *staffActionEnv) tapData(from gotgbot.User, chat gotgbot.Chat, msgID int64, data string) {
	e.t.Helper()
	id := e.updateID()
	e.process(&gotgbot.Update{
		UpdateId: id,
		CallbackQuery: &gotgbot.CallbackQuery{
			Id:           fmt.Sprintf("cb-%d", id),
			From:         from,
			Message:      gotgbot.Message{MessageId: msgID, Date: 1, Chat: chat},
			Data:         data,
			ChatInstance: "staff-action-test",
		},
	})
}

// tap presses a card button in the Staff Group.
func (e *staffActionEnv) tap(from gotgbot.User, action, token string, msgID int64) {
	e.t.Helper()
	data := encodeCallbackData(staffCallbackNamespace, map[string]string{"a": action, "t": token})
	if data == "" {
		e.t.Fatalf("callback data for %s did not encode", action)
	}
	e.tapData(from, e.staffChatObj(), msgID, data)
}

// waitRuns waits for every fan-out started so far.
func (e *staffActionEnv) waitRuns() {
	e.t.Helper()
	done := make(chan struct{})
	go func() {
		staffActionRunsWG.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		e.t.Fatal("staff action runs did not finish within 10s")
	}
}

// callsTo returns the recorded calls of method addressed to chatID.
func (e *staffActionEnv) callsTo(method string, chatID int64) []moduleBotCall {
	return callsToChat(e.fake.staffBotClient, method, chatID)
}

// writes returns the ban, restrict and unban calls addressed to chatID.
func (e *staffActionEnv) writes(chatID int64) []moduleBotCall {
	var all []moduleBotCall
	for _, method := range []string{"banChatMember", "restrictChatMember", "unbanChatMember"} {
		all = append(all, e.callsTo(method, chatID)...)
	}
	return all
}

// memberLookups counts getChatMember calls about userID in chatID.
func (e *staffActionEnv) memberLookups(chatID, userID int64) int {
	count := 0
	for _, call := range e.callsTo("getChatMember", chatID) {
		if staffParamInt(call.Params, "user_id") == userID {
			count++
		}
	}
	return count
}

// edits returns the editMessageText calls on message msgID of chatID, in order.
func (e *staffActionEnv) edits(chatID, msgID int64) []moduleBotCall {
	var matched []moduleBotCall
	for _, call := range e.callsTo("editMessageText", chatID) {
		if staffParamInt(call.Params, "message_id") == msgID {
			matched = append(matched, call)
		}
	}
	return matched
}

// lastEditText is the text of the last edit of message msgID of chatID.
func (e *staffActionEnv) lastEditText(chatID, msgID int64) string {
	e.t.Helper()
	edits := e.edits(chatID, msgID)
	if len(edits) == 0 {
		e.t.Fatalf("message %d of chat %d was never edited", msgID, chatID)
	}
	return fmt.Sprint(edits[len(edits)-1].Params["text"])
}

// wantNoKeyboard fails when a recorded call still carries inline buttons.
func wantNoKeyboard(t *testing.T, call moduleBotCall) {
	t.Helper()
	if keyboard := staffKeyboardOf(call.Params["reply_markup"]); len(keyboard) != 0 {
		t.Fatalf("%s kept the keyboard %+v, want none", call.Method, keyboard)
	}
}

// lastAnswer returns the text and alert flag of the last answerCallbackQuery.
func (e *staffActionEnv) lastAnswer() (text string, alert bool) {
	e.t.Helper()
	calls := e.fake.callsFor("answerCallbackQuery")
	if len(calls) == 0 {
		e.t.Fatal("no callback query was answered")
	}
	last := calls[len(calls)-1]
	if value, ok := last.Params["text"]; ok {
		text = fmt.Sprint(value)
	}
	return text, staffParamBool(last.Params, "show_alert")
}

// answerCount counts answerCallbackQuery calls.
func (e *staffActionEnv) answerCount() int {
	return len(e.fake.callsFor("answerCallbackQuery"))
}
