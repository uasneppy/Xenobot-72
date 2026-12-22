package modules

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/knowledgebase"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/recall"
)

// The reply-side recall query (Phase 50): one embedding of the member's message, cached
// 10 minutes by hash, scored in Go against the chat's newest chunks. Only conversation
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

type chatScoredText struct {
	text    string
	score   float64
	firstID int64
}

func chatRecallOverlaps(msgIDs []int64, shown map[int64]bool) bool {
	for _, id := range msgIDs {
		if shown[id] {
			return true
		}
	}
	return false
}

// chatRecallForReply returns the texts of the nearest recall chunks at or above the
// threshold, oldest first. Chunks with no usable embedding or overlapping the shown
// transcript/ambient lines are dropped.
func chatRecallForReply(ctx context.Context, chatID int64, query []float32, shown map[int64]bool) []string {
	rows, err := recall.Candidates(ctx, chatID, recall.MaxCandidates)
	if err != nil {
		log.WithFields(log.Fields{"chat_id": chatID}).Debug("[Chat] recall chunks could not be read for a reply")
		return nil
	}
	var scored []chatScoredText
	for _, c := range rows {
		if len(c.Embedding) != recall.Dim || chatRecallOverlaps(c.MsgIDs, shown) {
			continue
		}
		if s := chatCosine(query, c.Embedding); s >= chatRecallThreshold {
			scored = append(scored, chatScoredText{text: c.Text, score: s, firstID: c.FirstMsgID})
		}
	}
	sort.SliceStable(scored, func(i, j int) bool { return scored[i].score > scored[j].score })
	if len(scored) > chatRecallMaxHits {
		scored = scored[:chatRecallMaxHits]
	}
	sort.SliceStable(scored, func(i, j int) bool { return scored[i].firstID < scored[j].firstID })
	texts := make([]string, 0, len(scored))
	for _, s := range scored {
		texts = append(texts, s.text)
	}
	return texts
}

// chatKnowledgeForReply returns the texts of the nearest knowledge chunks at or above the
// threshold, best score first.
func chatKnowledgeForReply(ctx context.Context, chatID int64, query []float32) []string {
	rows, err := knowledgebase.Candidates(ctx, chatID)
	if err != nil {
		log.WithFields(log.Fields{"chat_id": chatID}).Debug("[Chat] knowledge chunks could not be read for a reply")
		return nil
	}
	var scored []chatScoredText
	for _, c := range rows {
		if s := chatCosine(query, c.Embedding); s >= chatRecallThreshold {
			scored = append(scored, chatScoredText{text: c.Text, score: s})
		}
	}
	sort.SliceStable(scored, func(i, j int) bool { return scored[i].score > scored[j].score })
	if len(scored) > chatKnowledgeMaxHits {
		scored = scored[:chatKnowledgeMaxHits]
	}
	texts := make([]string, 0, len(scored))
	for _, s := range scored {
		texts = append(texts, s.text)
	}
	return texts
}

// chatFillRecallForJob embeds the job's turn once and fills its recall fields. It is the
// only caller of the query path, from conversation-reply preparation.
func chatFillRecallForJob(ctx context.Context, client *redis.Client, job *chatJob, historyIDs, ambientIDs map[int64]bool) {
	if !chatRecallLive(ctx, job.chatID) {
		return
	}
	query, ok := chatEmbedQuery(ctx, client, job.chatID, job.turn.Text)
	if !ok {
		return
	}
	shown := make(map[int64]bool, len(historyIDs)+len(ambientIDs)+2)
	for id := range historyIDs {
		shown[id] = true
	}
	for id := range ambientIDs {
		shown[id] = true
	}
	shown[job.messageID] = true
	if job.quotedMessageID > 0 {
		shown[job.quotedMessageID] = true
	}
	job.recallChunks = chatRecallForReply(ctx, job.chatID, query, shown)
	job.kbChunks = chatKnowledgeForReply(ctx, job.chatID, query)
}
