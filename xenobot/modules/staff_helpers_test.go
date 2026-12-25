//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"gopkg.in/yaml.v3"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

// Bot roles accepted by staffBotClient.botRole.
const (
	staffRoleAdmin           = "admin"
	staffRoleAdminNoRestrict = "admin_norestrict"
	staffRoleMember          = "member"
	staffRoleLeft            = "left"
	staffRoleKicked          = "kicked"
	staffRoleAbsent          = "absent"
)

const staffTestBotID int64 = 999

// staffBotClient is a hand-written gotgbot.BotClient fake that answers
// getChatAdministrators and getChatMember per chat, so Staff Group tests can
// script creators, bot roles, member statuses and Telegram errors. Every other
// method falls through to the embedded moduleBotClient.
type staffBotClient struct {
	*moduleBotClient

	smu sync.Mutex
	// creators maps a chat to its creator's user ID; absent means the admin
	// list has no creator.
	creators map[int64]int64
	// botRole maps a chat to the bot's role (staffRole*); the default is admin.
	botRole map[int64]string
	// members maps (chat, user) to a getChatMember status.
	members map[[2]int64]string
	// failures maps "method:chatID" to a scripted error.
	failures map[string]error
	// listed maps a chat to the administrators getChatAdministrators names besides the
	// creator and the bot, in the order they were added. A chat absent here lists none.
	listed map[int64][]int64
	// deletedCreator marks a chat whose creator entry is a deleted account.
	deletedCreator map[int64]bool
	// anonymousListed marks a user the admin list shows as an anonymous administrator.
	anonymousListed map[int64]bool
	// listedRights overrides the rights of a listed (chat, user) entry of the admin list.
	listedRights map[[2]int64]staffListedRights
}

// staffListedRights are the two rights the setting commands ask for.
type staffListedRights struct{ Restrict, ChangeInfo bool }

func newStaffBotClient() *staffBotClient {
	return &staffBotClient{
		moduleBotClient: newModuleBotClient(),
		creators:        make(map[int64]int64),
		botRole:         make(map[int64]string),
		members:         make(map[[2]int64]string),
		failures:        make(map[string]error),
		listed:          make(map[int64][]int64),
		deletedCreator:  make(map[int64]bool),
		anonymousListed: make(map[int64]bool),
		listedRights:    make(map[[2]int64]staffListedRights),
	}
}

func (c *staffBotClient) setCreator(chatID, userID int64) {
	c.smu.Lock()
	defer c.smu.Unlock()
	c.creators[chatID] = userID
}

// listAdministrator opts userID in as an administrator entry (can_restrict_members true)
// of the chat's getChatAdministrators answer. A chat that never calls it lists none.
func (c *staffBotClient) listAdministrator(chatID, userID int64) {
	c.smu.Lock()
	defer c.smu.Unlock()
	for _, existing := range c.listed[chatID] {
		if existing == userID {
			return
		}
	}
	c.listed[chatID] = append(c.listed[chatID], userID)
}

// setAnonymous makes the admin list show userID as anonymous, or not.
func (c *staffBotClient) setAnonymous(userID int64, anonymous bool) {
	c.smu.Lock()
	defer c.smu.Unlock()
	c.anonymousListed[userID] = anonymous
}

// setDeletedCreator renders the chat's creator entry as a deleted account: first name
// "Deleted Account", no last name and no username.
func (c *staffBotClient) setDeletedCreator(chatID int64) {
	c.smu.Lock()
	defer c.smu.Unlock()
	c.deletedCreator[chatID] = true
}

func (c *staffBotClient) setFailure(method string, chatID int64, err error) {
	c.smu.Lock()
	defer c.smu.Unlock()
	c.failures[fmt.Sprintf("%s:%d", method, chatID)] = err
}

func (c *staffBotClient) record(method string, params map[string]any) {
	copied := make(map[string]any, len(params))
	for key, value := range params {
		copied[key] = value
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, moduleBotCall{Method: method, Params: copied})
}

func staffMemberJSON(userID int64, isBot bool, status string, canRestrict bool) json.RawMessage {
	user := fmt.Sprintf(`{"id":%d,"is_bot":%t,"first_name":"User%d"}`, userID, isBot, userID)
	switch status {
	case "creator":
		return json.RawMessage(fmt.Sprintf(`{"status":"creator","user":%s}`, user))
	case "administrator":
		return json.RawMessage(fmt.Sprintf(
			`{"status":"administrator","user":%s,"can_restrict_members":%t,"can_delete_messages":true,"can_invite_users":true,"can_manage_chat":true}`,
			user, canRestrict))
	case "restricted":
		return json.RawMessage(fmt.Sprintf(`{"status":"restricted","user":%s,"is_member":true}`, user))
	default:
		return json.RawMessage(fmt.Sprintf(`{"status":%q,"user":%s}`, status, user))
	}
}

func (c *staffBotClient) botMemberStatus(chatID int64) (status string, canRestrict bool, present bool) {
	role, ok := c.botRole[chatID]
	if !ok {
		role = staffRoleAdmin
	}
	switch role {
	case staffRoleAdmin:
		return "administrator", true, true
	case staffRoleAdminNoRestrict:
		return "administrator", false, true
	case staffRoleMember:
		return "member", false, true
	case staffRoleLeft:
		return "left", false, true
	case staffRoleKicked:
		return "kicked", false, true
	default:
		return "", false, false
	}
}

func (c *staffBotClient) adminList(chatID int64) json.RawMessage {
	entries := make([]string, 0, 2)
	if creator, ok := c.creators[chatID]; ok {
		if c.deletedCreator[chatID] {
			entries = append(entries, fmt.Sprintf(
				`{"status":"creator","user":{"id":%d,"is_bot":false,"first_name":"Deleted Account"}}`, creator))
		} else {
			entries = append(entries, string(staffMemberJSON(creator, false, "creator", false)))
		}
	}
	for _, listed := range c.listed[chatID] {
		rights, ok := c.listedRights[[2]int64{chatID, listed}]
		if !ok {
			entries = append(entries, string(staffMemberJSON(listed, false, "administrator", true)))
			continue
		}
		entry := string(staffMemberJSON(listed, false, "administrator", rights.Restrict))
		entries = append(entries, strings.Replace(entry, `"can_invite_users":true`,
			fmt.Sprintf(`"can_invite_users":true,"can_change_info":%t`, rights.ChangeInfo), 1))
	}
	if status, canRestrict, present := c.botMemberStatus(chatID); present && status == "administrator" {
		entries = append(entries, string(staffMemberJSON(staffTestBotID, true, "administrator", canRestrict)))
	}
	list := "[" + strings.Join(entries, ",") + "]"
	for id, anonymous := range c.anonymousListed {
		if anonymous {
			user := fmt.Sprintf(`"user":{"id":%d,`, id)
			list = strings.Replace(list, user, `"is_anonymous":true,`+user, 1)
		}
	}
	return json.RawMessage(list)
}

func (c *staffBotClient) chatMember(chatID, userID int64) (json.RawMessage, error) {
	if userID == staffTestBotID {
		status, canRestrict, present := c.botMemberStatus(chatID)
		if !present {
			return nil, &gotgbot.TelegramError{
				Method:      "getChatMember",
				Code:        403,
				Description: "Forbidden: bot is not a member of the supergroup chat",
			}
		}
		return staffMemberJSON(userID, true, status, canRestrict), nil
	}
	if status, ok := c.members[[2]int64{chatID, userID}]; ok {
		return staffMemberJSON(userID, false, status, true), nil
	}
	if creator, ok := c.creators[chatID]; ok && creator == userID {
		return staffMemberJSON(userID, false, "creator", false), nil
	}
	return staffMemberJSON(userID, false, "member", false), nil
}

// RequestWithContext implements gotgbot.BotClient. Scripted failures win, then
// the per-chat administrator and member answers; every call is recorded exactly
// once so callsFor keeps working.
func (c *staffBotClient) RequestWithContext(
	ctx context.Context,
	token, method string,
	params map[string]any,
	opts *gotgbot.RequestOpts,
) (json.RawMessage, error) {
	if method != "getChatAdministrators" && method != "getChatMember" {
		c.smu.Lock()
		failure := c.failures[fmt.Sprintf("%s:%v", method, params["chat_id"])]
		c.smu.Unlock()
		if failure != nil {
			c.record(method, params)
			return nil, failure
		}
		return c.moduleBotClient.RequestWithContext(ctx, token, method, params, opts)
	}

	c.record(method, params)

	c.smu.Lock()
	defer c.smu.Unlock()
	if failure := c.failures[fmt.Sprintf("%s:%v", method, params["chat_id"])]; failure != nil {
		return nil, failure
	}
	var chatID int64
	if _, err := fmt.Sscan(fmt.Sprint(params["chat_id"]), &chatID); err != nil {
		return nil, fmt.Errorf("staffBotClient: bad chat_id %v: %w", params["chat_id"], err)
	}
	if method == "getChatAdministrators" {
		return c.adminList(chatID), nil
	}
	var userID int64
	if _, err := fmt.Sscan(fmt.Sprint(params["user_id"]), &userID); err != nil {
		return nil, fmt.Errorf("staffBotClient: bad user_id %v: %w", params["user_id"], err)
	}
	return c.chatMember(chatID, userID)
}

// staffMarker returns a string that survives markdown-to-HTML conversion and
// identifies a locale key in sent text.
func staffMarker(key string) string {
	return "@@" + strings.ReplaceAll(key, "_", "-") + "@@"
}

var staffPlaceholderRe = regexp.MustCompile(`\{\w+\}`)

// withStaffLocale replaces the translator's locale data with every en.yml string
// swapped for its staffMarker plus the placeholders it carried, so tests can
// assert which key a reply used and that its params were interpolated.
func withStaffLocale(t *testing.T) {
	t.Helper()

	staffLocaleOnce.Do(func() { staffLocaleYAML, staffLocaleErr = buildStaffLocale() })
	if staffLocaleErr != nil {
		t.Fatalf("build the marker locale: %v", staffLocaleErr)
	}
	restore, err := i18n.OverrideManagerForTest(staffLocaleYAML)
	if err != nil {
		t.Fatalf("override locale manager: %v", err)
	}
	t.Cleanup(restore)
}

// The marker locale depends only on en.yml, which no test changes, so it is built once per
// test binary (parsing and re-encoding en.yml costs most of a second under -race).
var (
	staffLocaleOnce sync.Once
	staffLocaleYAML string
	staffLocaleErr  error
)

// buildStaffLocale turns en.yml into the marker locale: every string becomes its key's marker
// followed by the placeholders of the English text.
func buildStaffLocale() (string, error) {
	raw, err := os.ReadFile("../../locales/en.yml")
	if err != nil {
		return "", fmt.Errorf("read en.yml: %w", err)
	}
	var data map[string]any
	if err := yaml.Unmarshal(raw, &data); err != nil {
		return "", fmt.Errorf("parse en.yml: %w", err)
	}
	marked := make(map[string]any, len(data))
	for key, value := range data {
		text, ok := value.(string)
		if !ok {
			marked[key] = value
			continue
		}
		parts := append([]string{staffMarker(key)}, staffPlaceholderRe.FindAllString(text, -1)...)
		marked[key] = strings.Join(parts, " ")
	}
	out, err := yaml.Marshal(marked)
	if err != nil {
		return "", fmt.Errorf("marshal marker locale: %w", err)
	}
	return string(out), nil
}

// runStaffCommand mirrors helpers.WrapCommand without a dispatcher: it builds the
// command context, runs the descriptor's checks, then the handler.
func runStaffCommand(
	t *testing.T,
	bot *gotgbot.Bot,
	ctx *ext.Context,
	desc helpers.CommandDescriptor,
	h func(*helpers.CommandContext) error,
) error {
	t.Helper()

	c, err := helpers.BuildCommandContext(bot, ctx)
	if err != nil {
		return err
	}
	if !helpers.RunChecks(c, desc.RequiredChecks) {
		return ext.EndGroups
	}
	return h(c)
}

// staffCleanup deletes staff rows touching the given chat IDs when the test ends.
func staffCleanup(t *testing.T, chatIDs ...int64) {
	t.Helper()
	t.Cleanup(func() {
		if len(chatIDs) == 0 {
			return
		}
		// The audit rows of the test's actions go first: the group rows belong to a
		// staff_actions row, which is found by its Staff Group or its summary chat.
		db.DB.Where("action_id IN (?)",
			db.DB.Model(&models.StaffAction{}).Select("id").
				Where("staff_chat_id IN ? OR summary_chat_id IN ?", chatIDs, chatIDs)).
			Delete(&models.StaffActionGroup{})
		db.DB.Where("staff_chat_id IN ? OR summary_chat_id IN ?", chatIDs, chatIDs).Delete(&models.StaffAction{})
		db.DB.Where("chat_id IN ?", chatIDs).Delete(&models.StaffGroup{})
		db.DB.Where("group_chat_id IN ? OR staff_chat_id IN ?", chatIDs, chatIDs).Delete(&models.StaffGroupLink{})
		db.DB.Where("staff_chat_id IN ?", chatIDs).Delete(&models.StaffForwardBlock{})
		db.DB.Where("staff_chat_id IN ?", chatIDs).Delete(&models.StaffForwardBlockSettings{})
		for _, id := range chatIDs {
			cache.DeleteCache(cache.CacheKey("staff_forward_block", id))
		}
	})
}
