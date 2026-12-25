package modules

import "sync"

// chatGroupWaitingMax is how many commands of one group may wait in a command queue. A member has one, in
// all groups together, so nobody fills a queue every group shares.
const chatGroupWaitingMax = 2

// chatWaitingJobs counts the commands waiting in one queue. The zero value is ready.
type chatWaitingJobs struct {
	mu     sync.Mutex
	groups map[int64]int
	users  map[int64]bool
}

var (
	chatBriefWaiting chatWaitingJobs
	chatToyWaiting   chatWaitingJobs
)

// enter takes a place for the command and reports whether there was one. leave gives it back once a worker
// takes the command, or when it was not queued after all.
func (w *chatWaitingJobs) enter(chatID, userID int64) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.groups[chatID] >= chatGroupWaitingMax || w.users[userID] {
		return false
	}
	if w.groups == nil {
		w.groups, w.users = map[int64]int{}, map[int64]bool{}
	}
	w.groups[chatID]++
	if !aiSharedAccount(userID) {
		w.users[userID] = true
	}
	return true
}

func (w *chatWaitingJobs) leave(chatID, userID int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.groups[chatID]--; w.groups[chatID] <= 0 {
		delete(w.groups, chatID)
	}
	delete(w.users, userID)
}
