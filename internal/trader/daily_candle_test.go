package trader

import (
	"context"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/ohlc"
	"github.com/sklinkert/at/pkg/tick"
)

type recordingStrategy struct {
	fakeStrategy
	received []ohlc.OHLC
}

func (s *recordingStrategy) OnCandle(closedCandles []*ohlc.OHLC) (toOpen, toClose []broker.Order, toClosePositions []broker.Position) {
	s.received = append(s.received, *closedCandles[len(closedCandles)-1])
	return
}

func TestTrader_StrategyNeverReceivesTheDailyCandle(t *testing.T) {
	var s = &recordingStrategy{}
	var candles = &fakeCandles{created: make(chan ohlc.OHLC, 10)}
	tr := New(context.Background(), "BTC", "",
		WithBroker(&fakeBroker{}),
		WithStrategy(s),
		WithPersistCandleData(candles),
	)
	var beforeMidnight = time.Date(2024, 1, 2, 23, 58, 0, 0, time.UTC)
	for i, price := range []int64{10, 20, 30, 40} {
		p := decimal.NewFromInt(price)
		tr.processTick(tick.New("BTC", beforeMidnight.Add(time.Duration(i)*time.Minute), p, p))
	}

	assert.EqualInt(t.Fatalf, 3, len(s.received))
	for i, want := range []string{"10", "20", "30"} {
		assert.EqualStrings(t, time.Minute.String(), s.received[i].Duration.String())
		assert.EqualStrings(t, want, s.received[i].Close.String())
		assert.EqualStrings(t, want, s.received[i].Open.String())
	}

	var stored = map[time.Duration]int{}
	for i := 0; i < 4; i++ {
		stored[receive(t, candles.created).Duration]++
	}
	assert.EqualInt(t, 3, stored[time.Minute])
	assert.EqualInt(t, 1, stored[24*time.Hour])
}
