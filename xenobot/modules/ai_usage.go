package modules

import (
	"context"
	"errors"
	"sync"
	"time"

	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/aiusage"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/claude"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/featherless"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/metrics"
)

// Every request to an AI provider is counted once, in Prometheus and in a tally in memory that the
// Shows Up tick adds to ai_usage_daily. A call that was never sent is not counted. A shutdown may
// lose the last minute of the tally; nothing is ever counted twice.

// The outcomes of a request.
const (
	aiOK      = "ok"
	aiRefused = "refused"
	aiEmpty   = "empty"
	aiFailed  = "error"
)

// aiProviderTypeSafe is the spam filter's provider; the others are chatconv's.
const aiProviderTypeSafe = "typesafe"

const (
	// aiUsageRetention is how long a day's counts are kept.
	aiUsageRetention = 90 * 24 * time.Hour
	aiUsageTimeout   = 5 * time.Second
)

// aiTokens is one request's usage. Input is the whole prompt, cached parts included; Output
// includes billed thinking.
type aiTokens struct{ Input, Output, CacheRead, CacheWrite int64 }

type aiUsageKey struct {
	day            time.Time
	chatID         int64
	lane, provider string
}

var aiTally struct {
	sync.Mutex
	rows map[aiUsageKey]*aiusage.Row
	// dropped counts the calls the full tally did not take since the last flush.
	dropped int64
}

// Variables so tests can shrink the tally or fail a write.
var (
	// aiUsageMaxKeys bounds the tally. Beyond it a new chat, lane or provider counts in Prometheus only.
	aiUsageMaxKeys = 10000
	aiUsageAdd     = aiusage.Add
)

// aiCount records one request. It never blocks on anything but the tally's mutex and never fails.
func aiCount(chatID int64, lane, provider, outcome string, u aiTokens) {
	metrics.AICalls.WithLabelValues(lane, provider, outcome).Inc()
	for _, kind := range []struct {
		name string
		n    int64
	}{{"input", u.Input}, {"output", u.Output}, {"cache_read", u.CacheRead}, {"cache_write", u.CacheWrite}} {
		if kind.n > 0 {
			metrics.AITokens.WithLabelValues(lane, provider, kind.name).Add(float64(kind.n))
		}
	}
	aiUsageMerge(time.Now().UTC().Truncate(24*time.Hour), aiusage.Row{
		ChatID: chatID, Lane: lane, Provider: provider, Calls: 1,
		Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite,
	})
}

// aiUsageMerge adds a row into the tally.
func aiUsageMerge(day time.Time, row aiusage.Row) {
	key := aiUsageKey{day: day, chatID: row.ChatID, lane: row.Lane, provider: row.Provider}
	aiTally.Lock()
	defer aiTally.Unlock()
	have := aiTally.rows[key]
	if have == nil {
		if len(aiTally.rows) >= aiUsageMaxKeys {
			aiTally.dropped += row.Calls
			return
		}
		if aiTally.rows == nil {
			aiTally.rows = map[aiUsageKey]*aiusage.Row{}
		}
		aiTally.rows[key] = &row
		return
	}
	have.Calls += row.Calls
	have.Input += row.Input
	have.Output += row.Output
	have.CacheRead += row.CacheRead
	have.CacheWrite += row.CacheWrite
}

// aiUsageTake empties the tally and returns it by day.
func aiUsageTake() map[time.Time][]aiusage.Row {
	aiTally.Lock()
	rows := aiTally.rows
	aiTally.rows = nil
	aiTally.Unlock()
	days := map[time.Time][]aiusage.Row{}
	for key, row := range rows {
		days[key.day] = append(days[key.day], *row)
	}
	return days
}

// aiUsageFlush adds the tally to the stored counts. Counts that certainly did not land go back into
// the tally for the next flush; after an unknown outcome they are dropped, so none is added twice.
func aiUsageFlush(ctx context.Context) {
	aiTally.Lock()
	dropped := aiTally.dropped
	aiTally.dropped = 0
	aiTally.Unlock()
	if dropped > 0 {
		log.Warnf("[AIUsage] the tally was full: %d calls were not counted for their group", dropped)
	}
	for day, rows := range aiUsageTake() {
		record, cancel := context.WithTimeout(ctx, aiUsageTimeout)
		err := aiUsageAdd(record, day, rows)
		cancel()
		if err == nil {
			continue
		}
		if !errors.Is(err, aiusage.ErrUnknownOutcome) {
			for _, row := range rows {
				aiUsageMerge(day, row)
			}
		}
		log.Warnf("[AIUsage] the counts could not be stored: %s", aiUsageErrClass(err))
	}
}

// aiUsageErrClass names a failed write for the log: the database's SQLSTATE when there is one, never
// its message, which can quote values.
func aiUsageErrClass(err error) string {
	var state interface{ SQLState() string }
	if errors.As(err, &state) {
		return "SQLSTATE " + state.SQLState()
	}
	return escalationErrClass(err)
}

// aiCountCall records a request that was answered or failed. sent is false when its context had
// already ended, so nothing left the bot. A failed request's tokens are those its error carries.
func aiCountCall(sent bool, chatID int64, lane, provider string, err error, refused bool, u aiTokens) {
	if !sent || aiNeverSent(err) {
		return
	}
	if err != nil && u == (aiTokens{}) {
		u = aiErrorTokens(err)
	}
	aiCount(chatID, lane, provider, aiOutcomeOf(err, refused), u)
}

// aiCountJev records one spam filter request. An answer without token numbers counts as zero.
func aiCountJev(sent bool, chatID int64, lane string, verdict *aispamVerdict, err error) {
	var u aiTokens
	if verdict != nil {
		u = aiTokens{Input: int64(verdict.InputTokens), Output: int64(verdict.OutputTokens)}
	}
	aiCountCall(sent, chatID, lane, aiProviderTypeSafe, err, false, u)
}

// aiNeverSent reports an error a provider client returned before it sent anything.
func aiNeverSent(err error) bool {
	var unsent interface{ NotSent() bool }
	return errors.As(err, &unsent) && unsent.NotSent()
}

func aiOutcomeOf(err error, refused bool) string {
	switch {
	case err == nil && refused, errors.Is(err, claude.ErrBlocked), errors.Is(err, featherless.ErrBlocked):
		return aiRefused
	case err == nil:
		return aiOK
	case chatEmptyAnswer(err):
		return aiEmpty
	}
	return aiFailed
}

// aiErrorTokens reads the usage a billed answer without a result carries.
func aiErrorTokens(err error) aiTokens {
	var used interface {
		TokenUsage() (input, output, cacheRead, cacheWrite int)
	}
	if !errors.As(err, &used) {
		return aiTokens{}
	}
	in, out, read, write := used.TokenUsage()
	return aiTokens{Input: int64(in), Output: int64(out), CacheRead: int64(read), CacheWrite: int64(write)}
}

// aiTokensOfAnswer puts a conversation answer in aiTokens' terms: Anthropic reports the cached parts
// beside the input, and Gemini reports thinking beside the output.
func aiTokensOfAnswer(provider string, a chatAnswer) aiTokens {
	u := aiTokens{
		Input: int64(a.InputTokens), Output: int64(a.OutputTokens + a.ThoughtTokens),
		CacheRead: int64(a.CacheReadTokens), CacheWrite: int64(a.CacheWriteTokens),
	}
	if provider == chatconv.ProviderAnthropic {
		u.Input += u.CacheRead + u.CacheWrite
	}
	return u
}

// aiProviderName keeps the provider label to the ones chatProviderFor knows.
func aiProviderName(provider string) string {
	switch provider {
	case chatconv.ProviderGoogle, chatconv.ProviderFeatherless:
		return provider
	}
	return chatconv.ProviderAnthropic
}
