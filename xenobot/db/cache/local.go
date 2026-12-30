package cache

import (
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eko/gocache/lib/v4/marshaler"
	"github.com/hashicorp/golang-lru/v2/expirable"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/metrics"
)

// The local layer is a short-TTL, size-bounded, in-process copy of what
// GetFromCacheOrLoad reads from Redis. It stores msgpack bytes, never Go
// values: every hit decodes a fresh copy, so a caller that mutates its result
// cannot corrupt what the next caller sees.
//
// Other replicas can serve a value for up to CACHE_LOCAL_TTL seconds after a
// write; the replica that wrote evicts its own copy in DeleteCache.

// localLayer binds the LRU to the marshaler it mirrors. When the backing
// store is swapped (InitCache, tests), the LRU is purged so it never serves
// entries that the new store does not hold.
type localLayer struct {
	lru   *expirable.LRU[string, []byte] // nil when the layer is off
	owner *marshaler.Marshaler
	valid bool
	ttl   int
	size  int
}

var (
	localMu    sync.Mutex
	localState atomic.Pointer[localLayer]

	// beforeLocalSetHook runs at the start of localSet, i.e. after the Redis
	// read (or Redis write, on a load) and before the local population. Tests
	// set it to stage a DeleteCache in that window; it is nil in production.
	beforeLocalSetHook func(key string)

	captchaPendingPrefix = CacheKey("captcha_pending") + ":"
	staffGroupPrefix     = CacheKey("staff_group") + ":"
	staffLinkOfPrefix    = CacheKey("staff_link_of") + ":"
	raidDetectionPrefix  = CacheKey("raid_detection") + ":"

	memberRequirementsPrefix = CacheKey("member_requirements") + ":"
	deleteRulesPrefix        = CacheKey("delete_rules") + ":"

	staffForwardBlockPrefix = CacheKey("staff_forward_block") + ":"
	chatConvPrefix          = CacheKey("chat_conv") + ":"
	filterOptionsPrefix     = CacheKey("filter_options") + ":"
	newcomerSettingsPrefix  = CacheKey("newcomer_settings") + ":"
	adminGuardPrefix        = CacheKey("admin_guard") + ":"
	trustedLinksPrefix      = CacheKey("trusted_links") + ":"

	eventMessagesPrefix = CacheKey("event_messages") + ":"

	chatEscalationPrefix = CacheKey("chat_escalation") + ":"

	chatManualDefaultsPrefix  = CacheKey("chat_manual_defaults") + ":"
	chatReasonShortcutsPrefix = CacheKey("chat_reason_shortcuts") + ":"

	chatAdvancedThresholdsPrefix = CacheKey("chat_advanced_thresholds") + ":"
	chatPresencePrefix           = CacheKey("chat_presence") + ":"
	chatLorebookPrefix           = CacheKey("chat_lorebook") + ":"
	reactionRulesPrefix          = CacheKey("reaction_rules") + ":"
	fedAdminsPrefix              = CacheKey("fed_admins") + ":"
	// The AI spam switches: a filter or Help improve turned off stops on every replica at once.
	aiSpamSettingsPrefix = CacheKey("ai_spam_settings") + ":"
	// The texts a group marked as spam: one an admin has just cleared must not be deleted elsewhere.
	spamMarksPrefix = CacheKey("spam_marks") + ":"
)

// skipLocal reports whether key must never be served from process memory.
//
// List here every key whose freshness matters more than a Redis round trip:
// a value written on another replica (or outside DeleteCache) would otherwise
// be served stale for up to CACHE_LOCAL_TTL seconds.
func skipLocal(key string) bool {
	// Captcha pending flag gates whether a new member's messages are held;
	// a replica must see a flag set elsewhere immediately.
	//
	// Staff Group gates decide authority-adjacent routing (is this chat a Staff
	// Group, which Staff Group manages this group) and must never be stale on
	// another replica. The trailing colon in each prefix keeps a key such as
	// "staff_groupx" from matching.
	//
	// Raid detection settings decide whether a join or a message can lock the
	// group, and an admin's change must reach every replica at once (D-12), not
	// after CACHE_LOCAL_TTL seconds.
	//
	// Member requirements settings are read on every supergroup message by the
	// requirements watcher: a rule an admin switched off must stop punishing on
	// every replica at the next message, not after CACHE_LOCAL_TTL seconds (D-20).
	//
	// The delete_rules key (deletion rules) is read by the service message watcher and by every send site
	// that may schedule a deletion: a rule switched off must stop acting on every
	// replica at the next message, not after CACHE_LOCAL_TTL seconds.
	//
	// The staff_forward_block key (a Staff Group's forward source list and its action) is read
	// by the forward watcher on every forward from a listed source: a removed source must stop
	// acting on every replica at the next message, not after CACHE_LOCAL_TTL seconds.
	//
	// The chat_conv key (a group's conversation setting) is read on every message addressed to
	// the bot: an owner who switches conversations off must stop replies on every replica at the
	// next message, not after CACHE_LOCAL_TTL seconds.
	// The event_messages key (a group's custom event messages) is read at every manual
	// punishment reply: a Remove or a Silent switch must act at the very next command on every
	// replica, not after CACHE_LOCAL_TTL seconds (D-05).
	//
	// The chat_escalation key (a group's escalation ladder) is read at every automatic punishment
	// a ladder source raises: a ladder an owner switched off or changed must act on every replica
	// at the next punishment, not after CACHE_LOCAL_TTL seconds (D-28).
	//
	// The chat_manual_defaults and chat_reason_shortcuts keys are read on every manual moderation
	// command: a default duration, reason-required switch, appeal link, or shortcut change must
	// act on every replica at the very next command, not after CACHE_LOCAL_TTL seconds.
	//
	// The chat_advanced_thresholds key holds per-group overrides for raid detection, member
	// requirements, lockdown reminders, and captcha timeout: a threshold change or reset must
	// act on every replica on the very next event, not after CACHE_LOCAL_TTL seconds.
	//
	// The chat_presence key holds per-group Interactive Presence settings: an admin's toggle or
	// threshold change must reach every replica on the very next reaction or message, not after
	// CACHE_LOCAL_TTL seconds.
	//
	// The chat_lorebook key holds a group's keyword lorebook entries: edits in private settings
	// must reach every replica at once, not after CACHE_LOCAL_TTL seconds.
	//
	// The filter_options key holds a group's word filter switches, read by the blacklist watcher: a
	// switch turned off must stop acting on every replica at the next message.
	// The newcomer_settings key holds a group's newcomer rules: a rule switched off must stop
	// acting on every replica at the next message.
	// The admin_guard key holds a group's admin guard switch and paused admins, read wherever an
	// admin's authority is judged: a pause must hold, and end, on every replica at once.
	// The reaction_rules key holds per-rule static reaction options: option edits in private
	// settings must reach every replica on the next message, not after CACHE_LOCAL_TTL seconds.
	//
	// The fed_admins key is the federation admin list that gates /fban and /unfban: a demoted
	// federation admin must lose that power on every replica at once (DB-10).
	// The trusted_links key is read by the url lock and the newcomers' No links rule: an entry an
	// admin removed must stop letting links through on every replica at the next message.
	return strings.HasPrefix(key, captchaPendingPrefix) ||
		strings.HasPrefix(key, staffGroupPrefix) ||
		strings.HasPrefix(key, staffLinkOfPrefix) ||
		strings.HasPrefix(key, raidDetectionPrefix) ||
		strings.HasPrefix(key, memberRequirementsPrefix) ||
		strings.HasPrefix(key, deleteRulesPrefix) ||
		strings.HasPrefix(key, staffForwardBlockPrefix) ||
		strings.HasPrefix(key, chatConvPrefix) ||
		strings.HasPrefix(key, filterOptionsPrefix) ||
		strings.HasPrefix(key, newcomerSettingsPrefix) ||
		strings.HasPrefix(key, adminGuardPrefix) ||
		strings.HasPrefix(key, trustedLinksPrefix) ||
		strings.HasPrefix(key, eventMessagesPrefix) ||
		strings.HasPrefix(key, chatEscalationPrefix) ||
		strings.HasPrefix(key, chatManualDefaultsPrefix) ||
		strings.HasPrefix(key, chatReasonShortcutsPrefix) ||
		strings.HasPrefix(key, chatAdvancedThresholdsPrefix) ||
		strings.HasPrefix(key, chatPresencePrefix) ||
		strings.HasPrefix(key, chatLorebookPrefix) ||
		strings.HasPrefix(key, reactionRulesPrefix) ||
		strings.HasPrefix(key, fedAdminsPrefix) ||
		strings.HasPrefix(key, aiSpamSettingsPrefix) ||
		strings.HasPrefix(key, spamMarksPrefix)
}

func localSettings() (ttl, size int) {
	cfg := config.AppConfig
	if cfg == nil {
		return config.DefaultCacheLocalTTLSeconds, config.DefaultCacheLocalMaxEntries
	}
	if cfg.DisableCache || cfg.CacheLocalTTLSeconds <= 0 {
		return 0, 0
	}
	size = cfg.CacheLocalMaxEntries
	if size <= 0 {
		size = config.DefaultCacheLocalMaxEntries
	}
	return cfg.CacheLocalTTLSeconds, size
}

// localFor returns the local LRU mirroring m, or nil when the layer is off.
func localFor(m *marshaler.Marshaler) *expirable.LRU[string, []byte] {
	if st := localState.Load(); st != nil && st.valid && st.owner == m {
		return st.lru
	}
	return bindLocal(m)
}

func bindLocal(m *marshaler.Marshaler) *expirable.LRU[string, []byte] {
	localMu.Lock()
	defer localMu.Unlock()
	prev := localState.Load()
	if prev != nil && prev.valid && prev.owner == m {
		return prev.lru
	}
	ttl, size := localSettings()
	next := &localLayer{owner: m, valid: true, ttl: ttl, size: size}
	switch {
	case ttl <= 0:
		// Layer off.
	case prev != nil && prev.lru != nil && prev.ttl == ttl && prev.size == size:
		// Same settings, new backing store: reuse the LRU (each one owns a
		// cleanup goroutine that never exits) but drop its contents.
		prev.lru.Purge()
		next.lru = prev.lru
	default:
		next.lru = expirable.NewLRU[string, []byte](size, nil, time.Duration(ttl)*time.Second)
	}
	if prev != nil && prev.lru != nil && prev.lru != next.lru {
		prev.lru.Purge()
	}
	localState.Store(next)
	return next.lru
}

func localGet(lru *expirable.LRU[string, []byte], key string) ([]byte, bool) {
	raw, ok := lru.Get(key)
	if ok {
		metrics.CacheLocalHits.Inc()
	} else {
		metrics.CacheLocalMisses.Inc()
	}
	return raw, ok
}

// localSet stores raw only if no DeleteCache for key's stripe ran since gen
// was read. The re-check after Add closes the window where DeleteCache runs
// between the first check and the Add; DeleteCache evicts again after its
// generation bump for the same reason.
func localSet(lru *expirable.LRU[string, []byte], key string, raw []byte, gen uint64) {
	if beforeLocalSetHook != nil {
		beforeLocalSetHook(key)
	}
	if generationFor(key).Load() != gen {
		return
	}
	lru.Add(key, raw)
	if generationFor(key).Load() != gen {
		lru.Remove(key)
	}
}

func localDelete(key string) {
	if st := localState.Load(); st != nil && st.lru != nil {
		st.lru.Remove(key)
	}
}
