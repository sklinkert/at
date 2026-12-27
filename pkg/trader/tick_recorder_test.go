package trader

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/tick"
)

// slowTicks blocks every write until the test allows it.
type slowTicks struct {
	started chan struct{}
	proceed chan error
	stored  []tick.Tick
	batches int
}

func newSlowTicks() *slowTicks {
	return &slowTicks{started: make(chan struct{}, 1), proceed: make(chan error)}
}

func (r *slowTicks) Create(ctx context.Context, ticks []tick.Tick) error {
	select {
	case r.started <- struct{}{}:
	default:
	}
	if err := <-r.proceed; err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	r.batches++
	r.stored = append(r.stored, ticks...)
	return nil
}

func numberedTick(number int) tick.Tick {
	price := decimal.NewFromInt(int64(number))
	return tick.New("TEST", noon.Add(time.Duration(number)*time.Millisecond), price, price)
}

func TestTickRecorder_StoresTheQueueInOrderWhenTheProgramStops(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	repository := newSlowTicks()
	recorder := newTickRecorder(ctx, repository)
	recorder.record(numberedTick(0))
	<-repository.started
	const count = 2*recorderBatchSize + 1
	for i := 1; i <= count; i++ {
		recorder.record(numberedTick(i)) // does not wait for the database
	}
	cancel()
	close(repository.proceed)
	recorder.close()

	assert.EqualInt(t, 4, repository.batches) // 1 + 500 + 500 + 1
	assert.EqualInt(t.Fatalf, count+1, len(repository.stored))
	for i, stored := range repository.stored {
		assert.EqualInt(t, i, int(stored.Bid.IntPart()))
	}
}

func TestTickRecorder_NeverBlocks(t *testing.T) {
	repository := newSlowTicks()
	recorder := newTickRecorder(t.Context(), repository)
	recorder.record(numberedTick(0))
	<-repository.started
	for i := range recorderQueueSize + 5 {
		recorder.record(numberedTick(i + 1))
	}
	close(repository.proceed)
	recorder.close()
	assert.EqualInt(t, recorderQueueSize+1, len(repository.stored))
}

func TestTickRecorder_ContinuesAfterAnError(t *testing.T) {
	repository := newSlowTicks()
	recorder := newTickRecorder(t.Context(), repository)
	recorder.record(numberedTick(1))
	repository.proceed <- errors.New("disk full")
	recorder.record(numberedTick(2))
	repository.proceed <- nil
	recorder.close()
	assert.EqualInt(t.Fatalf, 1, len(repository.stored))
	assert.EqualStrings(t, "2", repository.stored[0].Bid.String())
}

func TestTrader_RecordsOnlyValidTicks(t *testing.T) {
	invalid := tick.New("TEST", noon, decimal.Zero, decimal.NewFromInt(1))
	repository := newSlowTicks()
	close(repository.proceed)
	tr := New(t.Context(), "TEST", "",
		WithBroker(&fakeBroker{ticks: []tick.Tick{numberedTick(1), invalid, numberedTick(2)}}),
		WithStrategy(&fakeStrategy{}),
		WithPersistTickData(repository),
	)
	assert.NoError(t.Fatalf, tr.Start())
	assert.EqualInt(t, 2, len(repository.stored)) // Start returns after everything is stored
}
