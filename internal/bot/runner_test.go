package bot

import (
	"context"
	"testing"
	"time"

	"github.com/k0ry/TeleLamaBot/internal/telegram"
)

type sequencePoller struct {
	calls        int
	secondOffset int64
	cancel       context.CancelFunc
}

func (p *sequencePoller) GetUpdates(ctx context.Context, offset int64, _ time.Duration) ([]telegram.Update, error) {
	p.calls++
	if p.calls == 1 {
		return []telegram.Update{
			{UpdateID: 3},
			textUpdate(1, "/start"),
		}, nil
	}
	p.secondOffset = offset
	p.cancel()
	return nil, ctx.Err()
}

func TestRunnerAdvancesOffsetAndStopsOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	poller := &sequencePoller{cancel: cancel}
	sender := &fakeSender{}
	handler := newTestHandler(sender, &fakeLLM{response: "unused"})
	runner := NewRunner(poller, handler, time.Second, 1, nil)

	if err := runner.Run(ctx); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if poller.secondOffset != 11 {
		t.Fatalf("second offset = %d, want 11", poller.secondOffset)
	}
	if sender.last() == "" {
		t.Fatal("queued update was not handled during shutdown")
	}
}

func TestEligibleRejectsNonTextUpdates(t *testing.T) {
	tests := []telegram.Update{
		{},
		{Message: &telegram.Message{}},
		{Message: &telegram.Message{From: &telegram.User{ID: 1}, Chat: telegram.Chat{ID: 2}}},
		{Message: &telegram.Message{From: &telegram.User{ID: 1}, Chat: telegram.Chat{ID: 2}, Text: "  "}},
	}
	for index, update := range tests {
		if Eligible(update) {
			t.Errorf("case %d unexpectedly eligible", index)
		}
	}
}
