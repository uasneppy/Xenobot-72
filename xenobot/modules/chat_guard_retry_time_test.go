//go:build testtools

package modules

import (
	"context"
	"testing"
	"time"
)

// The guard's retry is optional: it must end while the job still has time to send.
func TestChatGuardRetryLeavesTimeToSend(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	jobDeadline, _ := ctx.Deadline()

	var retryDeadline time.Time
	chatSwap(t, &chatProviderOf, func(string) chatProvider {
		return chatFuncProvider(func(c context.Context, _ chatRequest) (chatAnswer, error) {
			retryDeadline, _ = c.Deadline()
			return chatAnswer{Text: "clean"}, nil
		})
	})
	_, _, status := chatGuardEnforce(ctx, context.Background(), chatGuardSpec[string]{
		Lane: "conversation", Provider: "anthropic", Req: chatRequest{Static: "s", User: "u"},
		Initial: "це хуйня", Texts: []string{"це хуйня"},
		Parse: chatGuardParsePlain(chatFilterAnswer),
	})
	if status != chatGuardOK {
		t.Fatalf("status = %v", status)
	}
	if left := jobDeadline.Sub(retryDeadline); left < chatSendReserve {
		t.Fatalf("the retry's deadline leaves %v of the job's, want at least %v", left, chatSendReserve)
	}
}
