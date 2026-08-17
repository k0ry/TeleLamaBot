package bot

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/k0ry/TeleLamaBot/internal/telegram"
)

type Poller interface {
	GetUpdates(ctx context.Context, offset int64, timeout time.Duration) ([]telegram.Update, error)
}

type Runner struct {
	poller      Poller
	handler     *Handler
	pollTimeout time.Duration
	workers     int
	logger      *slog.Logger
}

func NewRunner(poller Poller, handler *Handler, pollTimeout time.Duration, workers int, logger *slog.Logger) *Runner {
	if logger == nil {
		logger = slog.Default()
	}
	return &Runner{
		poller:      poller,
		handler:     handler,
		pollTimeout: pollTimeout,
		workers:     workers,
		logger:      logger,
	}
}

func (r *Runner) Run(ctx context.Context) error {
	workerCtx, cancelWorkers := context.WithCancel(ctx)
	queue := make(chan telegram.Update, r.workers*2)
	var workers sync.WaitGroup
	for range r.workers {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for update := range queue {
				r.handler.Handle(workerCtx, update)
			}
		}()
	}

	defer func() {
		cancelWorkers()
		close(queue)
		done := make(chan struct{})
		go func() {
			workers.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			r.logger.Warn("timed out waiting for message handlers")
		}
	}()

	var offset int64
	backoff := time.Second
	for {
		updates, err := r.poller.GetUpdates(ctx, offset, r.pollTimeout)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			var apiErr *telegram.APIError
			if errors.As(err, &apiErr) && apiErr.Code == http.StatusUnauthorized {
				return fmt.Errorf("Telegram rejected the bot token: %w", err)
			}
			r.logger.Error("getUpdates failed", "error", err, "retry_in", backoff)
			if err := wait(ctx, backoff); err != nil {
				return nil
			}
			backoff *= 2
			if backoff > 30*time.Second {
				backoff = 30 * time.Second
			}
			continue
		}
		backoff = time.Second

		for _, update := range updates {
			if update.UpdateID >= offset {
				offset = update.UpdateID + 1
			}
			if !Eligible(update) {
				continue
			}
			select {
			case queue <- update:
			default:
				r.handler.RejectOverloaded(ctx, update)
			}
		}
	}
}

func wait(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
