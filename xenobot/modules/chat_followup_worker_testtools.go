//go:build testtools

package modules

import "context"

// StopFollowupWorkerForTest ends the follow-up loop and returns once its goroutine has exited, so a
// test that restores shared configuration or the database handle afterwards cannot race a running
// cycle. The loop has no stop function of its own: the conversation pool's cancel ends it (that is the
// point of joining StopChat), so this cancels the pool, waits for the loop, and then restores the pool
// the way the pool's own tests do. It is a test helper; no production code calls it.
func StopFollowupWorkerForTest() {
	followupWorkerMu.Lock()
	done := followupWorkerDone
	followupWorkerMu.Unlock()
	StopChat()
	if done != nil {
		<-done
	}
	chatDraining.Store(false)
	chatPoolContext.mu.Lock()
	chatPoolContext.ctx, chatPoolContext.cancel = context.WithCancel(context.Background())
	chatPoolContext.mu.Unlock()
}
