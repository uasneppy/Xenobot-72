package modules

import (
	"context"
	"errors"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/aiusage"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/claude"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/lexguard"
)

// Web search in conversations: the provider's own server-side tool inside the one conversation request,
// offered only to a reply the member asked for, when the owner's Web search switch is on. The bot fetches
// no page itself. Only Anthropic offers it here: Featherless has no such tool, and Google's terms require
// its Search Suggestions widget beside every grounded answer, which a Telegram message cannot show.

const (
	// chatSearchMaxUses is the most searches one answer makes.
	chatSearchMaxUses = 2
	// chatSearchMaxSources is the most sites the sources line names.
	chatSearchMaxSources = 3
	// chatSearchMaxURL bounds a cited address that becomes a link.
	chatSearchMaxURL = 1000
)

var (
	// The budgets count answers that searched, an hour: per member and group, per group and in all.
	chatSearchUserBudget   int64 = 3
	chatSearchChatBudget   int64 = 15
	chatSearchGlobalBudget int64 = 100
	// chatSearchFallbackTime is what a search leaves of the job's deadline, beyond the send's own
	// reserve, for the plain request made when it fails.
	chatSearchFallbackTime = 20 * time.Second
	// chatSearchMinTime is the least a search is started with.
	chatSearchMinTime = 10 * time.Second
)

// chatSource is one page an answer cites.
type chatSource = claude.Source

// chatSearchOffered reports whether a provider's conversation request can carry a web search here.
func chatSearchOffered(provider string) bool { return provider == chatconv.ProviderAnthropic }

// chatSearchAnswer makes the conversation's provider call, with the web search tool when this turn may
// search. A request with the tool that fails, or whose searches all fail, is made once more without it;
// neither counts against the provider's breaker. The request is not changed, so no later call of the job
// carries the tool.
func chatSearchAnswer(ctx, root context.Context, client *redis.Client, job *chatJob, req chatRequest) (chatAnswer, error) {
	call := chatCall{Lane: aiusage.LaneConversation, ChatID: job.chatID}
	plain := func() (chatAnswer, error) { return chatConverse(ctx, root, call, job.provider, req) }
	if job.activeFloor || !chatSearchOffered(job.provider) {
		return plain()
	}
	settings, err := chatConvGet(ctx, job.chatID)
	if err != nil || !settings.WebSearchEnabled {
		return plain()
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		return plain()
	}
	deadline = deadline.Add(-chatSendReserve - chatSearchFallbackTime)
	if time.Until(deadline) < chatSearchMinTime {
		return plain()
	}
	taken, ok := chatSearchReserve(client, job.chatID, job.userID)
	if !ok {
		return plain()
	}
	search := req
	search.WebSearches = chatSearchMaxUses
	search.Dynamic += "\n\n" + chatprompt.WebSearchNote
	searchCtx, cancel := context.WithDeadline(ctx, deadline)
	answer, err := chatConverse(searchCtx, root, call, job.provider, search)
	cancel()
	aiCountSearches(job.chatID, job.provider, answer.Searches)
	var refused *claude.HTTPError
	if (err == nil && answer.Searches == 0) || errors.As(err, &refused) {
		// Nothing was searched, so the answer is not one of the hour's.
		aiBudgetRefund(client, taken)
	}
	if (err == nil && !answer.SearchFailed) || root.Err() != nil {
		return answer, err
	}
	log.WithFields(log.Fields{"chat_id": job.chatID, "lane": call.Lane}).Debugf("[Chat] web search failed (%s), answering without it", chatErrorClass(err))
	return plain()
}

// aiCountSearches adds the searches an answer was billed for to the AI usage, as their own feature.
func aiCountSearches(chatID int64, provider string, searches int) {
	for range searches {
		aiCount(chatID, aiusage.LaneWebSearch, aiProviderName(provider), aiOK, aiTokens{})
	}
}

// chatSearchReserve takes one unit of the hourly search budgets and returns the counters it took, so an
// answer that searched nothing can give them back. A spent budget or a counter fault takes none.
func chatSearchReserve(client *redis.Client, chatID, userID int64) ([]string, bool) {
	var taken []string
	lane := chatLaneBudget(chatID, userID, "web:b", chatSearchUserBudget, chatSearchChatBudget, chatSearchGlobalBudget)
	lane.taken = &taken
	if chatReserveLane(client, chatID, lane) != chatBudgetReserved {
		aiBudgetRefund(client, taken)
		return nil, false
	}
	return taken, true
}

var chatSourceHost = regexp.MustCompile(`^[a-z0-9-]+(\.[a-z0-9-]+)+$`)

// chatTelegramHost reports whether host is one of Telegram's own, whose pages advertise a chat or a
// channel: t.me, telegram.me, telegram.dog and their subdomains.
func chatTelegramHost(host string) bool {
	for _, own := range []string{"t.me", "telegram.me", "telegram.dog"} {
		if host == own || strings.HasSuffix(host, "."+own) {
			return true
		}
	}
	return false
}

// chatSourceLink is a cited page as a site name and a link, or false when its address is not one to show:
// only https, a plain public host name that is not Telegram's own, no credentials, no port, and no word
// the guard blocks.
func chatSourceLink(source chatSource) (name, link string, ok bool) {
	if len(source.URL) > chatSearchMaxURL {
		return "", "", false
	}
	u, err := url.Parse(source.URL)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return "", "", false
	}
	host := strings.ToLower(u.Hostname())
	if !chatSourceHost.MatchString(host) || net.ParseIP(host) != nil || chatTelegramHost(host) || lexguard.CheckAny(host).Blocked {
		return "", "", false
	}
	return strings.TrimPrefix(host, "www."), u.String(), true
}

// chatSourcesLine is the last line of a reply that searched, "Sources: a.org · b.com", and the links of
// its names as entities for the message text plus that line. No name or address comes from the model's
// text. Without a showable source it returns "".
func chatSourcesLine(text, languageCode string, sources []chatSource) (string, []gotgbot.MessageEntity) {
	var names, links []string
	for _, source := range sources {
		name, link, ok := chatSourceLink(source)
		if ok && len(names) < chatSearchMaxSources && !slices.Contains(names, name) {
			names, links = append(names, name), append(links, link)
		}
	}
	if len(names) == 0 {
		return "", nil
	}
	length := func(s string) int64 { return int64(len(utf16.Encode([]rune(s)))) }
	line := "\n\n" + settingsText(i18n.MustNewTranslator(languageCode), "chat_reply_sources") + " "
	entities := make([]gotgbot.MessageEntity, 0, len(names))
	for i, name := range names {
		if i > 0 {
			line += " · "
		}
		entities = append(entities, gotgbot.MessageEntity{Type: "text_link", Offset: length(text + line), Length: length(name), Url: links[i]})
		line += name
	}
	return line, entities
}
