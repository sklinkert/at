package trader

import (
	"context"
	"log/slog"
	"time"

	"github.com/sklinkert/at/pkg/tick"
)

const (
	recorderQueueSize    = 10_000
	recorderBatchSize    = 500
	recorderWriteTimeout = 10 * time.Second
)

// tickRecorder stores ticks in the order they arrive, without delaying the trader.
type tickRecorder struct {
	ctx        context.Context
	repository TickRepository
	queue      chan tick.Tick
	done       chan struct{}
}

func newTickRecorder(ctx context.Context, repository TickRepository) *tickRecorder {
	r := &tickRecorder{
		ctx:        context.WithoutCancel(ctx), // the queue is still written when the program stops
		repository: repository,
		queue:      make(chan tick.Tick, recorderQueueSize),
		done:       make(chan struct{}),
	}
	go r.run()
	return r
}

func (r *tickRecorder) record(t tick.Tick) {
	select {
	case r.queue <- t:
	default:
		slog.Error("Price not recorded, the database is too slow", "tick", t.String())
	}
}

func (r *tickRecorder) run() {
	defer close(r.done)
	for first := range r.queue {
		batch := []tick.Tick{first}
		for len(batch) < recorderBatchSize && len(r.queue) > 0 {
			batch = append(batch, <-r.queue)
		}
		r.store(batch)
	}
}

func (r *tickRecorder) store(batch []tick.Tick) {
	ctx, cancel := context.WithTimeout(r.ctx, recorderWriteTimeout)
	defer cancel()
	if err := r.repository.Create(ctx, batch); err != nil {
		slog.Error("Cannot record prices", "error", err, "lost", len(batch))
	}
}

// close returns when everything is stored.
func (r *tickRecorder) close() {
	close(r.queue)
	<-r.done
}
