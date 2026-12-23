package modules

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/knowledgebase"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/recall"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/wordrank"
)

// The reply-side recall query (Phase 50, words since Phase 56): one embedding of the member's
// message, cached 10 minutes by hash, scored in Go against the chat's newest chunks, and the same
// chunks ranked by shared words. Only conversation
// replies fill their job fields here; chime-ins, briefs, verdicts and reactions never do.

var (
	// chatRecallThreshold is the least cosine a chunk must reach to be quoted. A variable
	// only so tests can shrink it.
	chatRecallThreshold = 0.55
	// chatEmbedCacheTTL bounds one cached query embedding.
	chatEmbedCacheTTL    = 10 * time.Minute
	chatRecallMaxHits    = 3
	chatKnowledgeMaxHits = 2
)

// chatCosine is the cosine similarity of two vectors: 0 for mismatched, empty or
// zero-norm inputs.
func chatCosine(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		x, y := float64(a[i]), float64(b[i])
		dot += x * y
		na += x * x
		nb += y * y
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

// chatEmbedCacheKey is the 10-minute cache slot of one query text in one chat. The hash
// keeps the text itself out of Redis keys and logs.
func chatEmbedCacheKey(chatID int64, text string) string {
	sum := sha256.Sum256([]byte(text))
	return fmt.Sprintf("%s{%d}:emb:q:%x", chatKeyPrefix, chatID, sum[:16])
}

// chatEmbedQuery returns the embedding of one reply text: a cache hit needs no call, a
// miss calls on an optional-call context (cut short chatSendReserve before the job
// deadline, so a slow embed never eats the send). Any failure gives (nil, false).
func chatEmbedQuery(ctx context.Context, client *redis.Client, chatID int64, text string) ([]float32, bool) {
	text = strings.TrimSpace(text)
	if text == "" || client == nil {
		return nil, false
	}
	key := chatEmbedCacheKey(chatID, text)
	getCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	raw, err := client.Get(getCtx, key).Result()
	cancel()
	if err == nil {
		if packed, decErr := base64.StdEncoding.DecodeString(raw); decErr == nil {
			var vec models.Vector
			if vec.Scan(packed) == nil && len(vec) == recall.Dim {
				return []float32(vec), true
			}
		}
	}
	callCtx, callCancel := chatOptionalCallContext(ctx)
	defer callCancel()
	if callCtx.Err() != nil {
		return nil, false
	}
	vec, err := chatEmbedText(callCtx, chatID, text)
	if err != nil || len(vec) != recall.Dim {
		return nil, false
	}
	if packed, packErr := models.Vector(vec).Value(); packErr == nil {
		if data, ok := packed.([]byte); ok {
			setCtx, setCancel := context.WithTimeout(ctx, chatRedisTimeout)
			_ = client.Set(setCtx, key, base64.StdEncoding.EncodeToString(data), chatEmbedCacheTTL).Err()
			setCancel()
		}
	}
	return vec, true
}

func chatRecallOverlaps(msgIDs []int64, shown map[int64]bool) bool {
	for _, id := range msgIDs {
		if shown[id] {
			return true
		}
	}
	return false
}

// chatRecallMergeK is the constant of reciprocal rank fusion.
const chatRecallMergeK = 60

// chatMergeRanked merges the meaning ranking (cosine at the threshold or above) and the word ranking
// of docs by reciprocal rank and returns at most limit document indexes, best first. A document only
// the words found needs a rare shared word. When words add nothing the meaning order stands.
func chatMergeRanked(words string, docs []string, embeddings []models.Vector, query []float32, limit int) []int {
	type meant struct {
		doc    int
		cosine float64
	}
	var meaning []meant
	for i, embedding := range embeddings {
		if len(query) != recall.Dim || len(embedding) != recall.Dim {
			continue
		}
		if s := chatCosine(query, embedding); s >= chatRecallThreshold {
			meaning = append(meaning, meant{doc: i, cosine: s})
		}
	}
	sort.SliceStable(meaning, func(i, j int) bool { return meaning[i].cosine > meaning[j].cosine })

	score := make(map[int]float64, len(meaning))
	order := make([]int, 0, len(meaning))
	for rank, m := range meaning {
		score[m.doc] = 1 / float64(chatRecallMergeK+rank+1)
		order = append(order, m.doc)
	}
	for rank, hit := range wordrank.Rank(words, docs) {
		if _, ok := score[hit.Index]; !ok {
			if !hit.Rare {
				continue
			}
			order = append(order, hit.Index)
		}
		score[hit.Index] += 1 / float64(chatRecallMergeK+rank+1)
	}
	sort.SliceStable(order, func(i, j int) bool { return score[order[i]] > score[order[j]] })
	if len(order) > limit {
		order = order[:limit]
	}
	return order
}

// chatRecallForReply returns the recall chunks nearest in meaning or sharing words with
// words (see chatMergeRanked), oldest first. Chunks overlapping the shown transcript or ambient lines
// are dropped.
func chatRecallForReply(ctx context.Context, chatID int64, words string, query []float32, shown map[int64]bool) []chatprompt.Recalled {
	rows, err := recall.Candidates(ctx, chatID, recall.MaxCandidates)
	if err != nil {
		log.WithFields(log.Fields{"chat_id": chatID}).Debug("[Chat] recall chunks could not be read for a reply")
		return nil
	}
	rows = slices.DeleteFunc(rows, func(c recall.Chunk) bool { return chatRecallOverlaps(c.MsgIDs, shown) })
	docs := make([]string, len(rows))
	embeddings := make([]models.Vector, len(rows))
	for i, c := range rows {
		// The speaker labels stay: a question about what somebody said finds their lines.
		docs[i], embeddings[i] = chatWithoutForwardedMark(c.Text), c.Embedding
	}
	picked := chatMergeRanked(words, docs, embeddings, query, chatRecallMaxHits)
	sort.SliceStable(picked, func(i, j int) bool { return rows[picked[i]].FirstMsgID < rows[picked[j]].FirstMsgID })
	chunks := make([]chatprompt.Recalled, 0, len(picked))
	for _, i := range picked {
		chunks = append(chunks, chatprompt.Recalled{Text: rows[i].Text, At: rows[i].CreatedAt})
	}
	return chunks
}

// chatKnowledgeForReply returns the texts of the knowledge chunks nearest in meaning or sharing words
// with words, best first.
func chatKnowledgeForReply(ctx context.Context, chatID int64, words string, query []float32) []string {
	rows, err := knowledgebase.All(ctx, chatID)
	if err != nil {
		log.WithFields(log.Fields{"chat_id": chatID}).Debug("[Chat] knowledge chunks could not be read for a reply")
		return nil
	}
	docs := make([]string, len(rows))
	embeddings := make([]models.Vector, len(rows))
	for i, c := range rows {
		docs[i], embeddings[i] = c.Text, c.Embedding
	}
	picked := chatMergeRanked(words, docs, embeddings, query, chatKnowledgeMaxHits)
	texts := make([]string, 0, len(picked))
	for _, i := range picked {
		texts = append(texts, rows[i].Text)
	}
	return texts
}

// chatRecallBotNames are the starts of the built-in names a member may call the bot by, every case
// form included.
var chatRecallBotNames = []string{"xenobot", "ксенобот", "кзенобот"}

// chatRecallNamesBot reports whether a word of the member's text is the bot's name: a built-in one,
// or one of own, the stems of the bot's first name and the group's extra names.
func chatRecallNamesBot(word string, own []string) bool {
	bare := strings.ToLower(strings.TrimFunc(word, func(r rune) bool { return !unicode.IsLetter(r) }))
	for _, name := range chatRecallBotNames {
		if strings.HasPrefix(bare, name) {
			return true
		}
	}
	tokens := wordrank.Tokens(word)
	return len(tokens) > 0 && slices.Contains(own, tokens[0])
}

// chatQuoteSearchText is what the quote adds to a search: the part the member points at, else the start of the
// whole message. The label of a picture without words is nothing to search for.
func chatQuoteSearchText(quoted *chatprompt.Turn) string {
	if quoted == nil {
		return ""
	}
	text := cmp.Or(quoted.Part, quoted.Text)
	if strings.HasPrefix(text, "[") && strings.HasSuffix(text, "]") {
		return ""
	}
	return chatprompt.Clean(text, chatprompt.MaxQuotedRunes)
}

// chatRecallSearchText is what a turn asks about: the member's words and the message they reply to. A turn that is
// only a media label has no words of its own.
func chatRecallSearchText(job *chatJob) string {
	if !job.hasText {
		return job.quoteSearch
	}
	return strings.TrimSpace(chatWithoutForwardedMark(job.turn.Text) + " " + job.quoteSearch)
}

// chatRecallQueryWords is the search text as searched by words: without the bot's own names, which
// say nothing about what is asked.
func chatRecallQueryWords(ctx context.Context, job *chatJob) string {
	text := chatRecallSearchText(job)
	if text == "" {
		return ""
	}
	var names []string
	if job.bot != nil {
		names = append(names, job.bot.FirstName)
	}
	if pres, err := chatJobPresence(ctx, job); err == nil {
		names = append(names, pres.BotNameList()...)
	}
	// A built-in name is matched by its start alone: its short stem would swallow other names.
	names = slices.DeleteFunc(names, func(name string) bool { return chatRecallNamesBot(name, nil) })
	own := wordrank.Tokens(strings.Join(names, " "))
	kept := slices.DeleteFunc(strings.Fields(text), func(word string) bool { return chatRecallNamesBot(word, own) })
	return strings.Join(kept, " ")
}

// chatFillRecallForJob embeds the job's turn once and fills its recall fields; without an embedding
// the words alone search. It is the only caller of the query path, from conversation-reply preparation.
func chatFillRecallForJob(ctx context.Context, client *redis.Client, job *chatJob, historyIDs, ambientIDs map[int64]bool) {
	if !chatRecallLive(ctx, job.chatID) {
		return
	}
	query, _ := chatEmbedQuery(ctx, client, job.chatID, cmp.Or(chatRecallSearchText(job), job.turn.Text))
	words := chatRecallQueryWords(ctx, job)
	shown := make(map[int64]bool, len(historyIDs)+len(ambientIDs)+2)
	for id := range historyIDs {
		shown[id] = true
	}
	for id := range ambientIDs {
		shown[id] = true
	}
	for _, id := range job.messageIDs() {
		shown[id] = true
	}
	if job.quotedMessageID > 0 {
		shown[job.quotedMessageID] = true
	}
	job.recallChunks = chatRecallForReply(ctx, job.chatID, words, query, shown)
	job.kbChunks = chatKnowledgeForReply(ctx, job.chatID, words, query)
}
