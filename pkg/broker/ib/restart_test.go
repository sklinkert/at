package ib

import (
	"errors"
	"testing"
	"time"

	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/tick"
)

func restart(t *testing.T, b *Broker, s *server) (*Broker, error) {
	return connectTo(t, s, Config{TradeFile: string(b.file)})
}

func TestRestart_KeepsPositionsFromEarlierDays(t *testing.T) {
	b, s := newTestBroker(t)
	position := open(t, b, marketOrder(long, 2, 110, 90))
	s.execs = nil // IB forgets executions over night

	b, err := restart(t, b, s)
	assert.NoError(t.Fatalf, err)
	restored, err := b.GetOpenPosition(position.Reference)
	assert.NoError(t.Fatalf, err)
	assert.EqualStrings(t, position.String(), restored.String())
	assert.EqualStrings(t, "110 90", restored.TargetPrice.String()+" "+restored.StopLossPrice.String())
	assert.NoError(t, b.Sell(restored))
	assert.EqualStrings(t, "0 orders, 0 open, 1 closed", counts(b))
}

func TestRestart_FindsSalesOfTheSameDay(t *testing.T) {
	b, s := newTestBroker(t)
	open(t, b, marketOrder(long, 2, 110, 90))
	s.events = &events{b: &Broker{changed: make(chan struct{})}} // the bot is not running
	s.fill(s.last(t, "STP"), 2, 90)

	b, err := restart(t, b, s)
	assert.NoError(t.Fatalf, err)
	assert.EqualStrings(t, "0 orders, 0 open, 1 closed", counts(b))
	_, err = restart(t, b, s)
	assert.NoError(t, err)
}

func TestRestart_RefusesToGuess(t *testing.T) {
	b, s := newTestBroker(t)
	open(t, b, marketOrder(long, 2, 110, 90))
	s.events = &events{b: &Broker{changed: make(chan struct{})}}
	s.fill(s.last(t, "STP"), 2, 90)
	s.execs = nil // it was yesterday

	_, err := restart(t, b, s)
	assert.True(t, errors.Is(err, errUnknownOutcome))
	assert.ErrorIncludesMessage(t, "is missing at Interactive Brokers", err)
}

func TestRestart_AfterAPartlyFilledTargetAndASale(t *testing.T) {
	b, s := newTestBroker(t)
	position := open(t, b, marketOrder(long, 5, 110, 90))
	s.fill(s.last(t, "LMT"), 2, 110)
	assert.NoError(t.Fatalf, b.Sell(position))
	assert.EqualStrings(t, "3", s.last(t, "MKT").TotalQuantity.String())
	closed, _ := b.GetClosedPositions()
	assert.EqualStrings(t, "104", closed[0].SellPrice.String()) // 2 for 110, 3 for 100

	_, err := restart(t, b, s)
	assert.NoError(t, err)
}

func TestPriceFeed_StopsIfATradeIsUnknownAfterReconnect(t *testing.T) {
	b, s := newTestBroker(t)
	b.config.DelayedPrices = true
	open(t, b, marketOrder(long, 2, 0, 90))
	done := make(chan struct{})
	go func() {
		b.ListenToPriceFeed(func(tick.Tick) {})
		close(done)
	}()
	s.waitForPriceRequest(1)
	s.orders = nil
	s.events.ConnectionClosed()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the bot is still running")
	}
	assert.EqualInt(t, delayedPrices, int(s.marketDataType))
	_, err := b.Buy(marketOrder(long, 1, 0, 0))
	assert.True(t, errors.Is(err, errNotConnected))
}
