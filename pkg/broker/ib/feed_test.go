package ib

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/scmhub/ibapi"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/tick"
)

// receiveUntil runs the price feed until the wanted number of ticks has arrived.
func receiveUntil(t *testing.T, b *Broker, want int, prices func()) (ticks []tick.Tick) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	b.ctx = ctx
	go prices()
	b.ListenToPriceFeed(func(currentTick tick.Tick) {
		ticks = append(ticks, currentTick)
		if len(ticks) == want {
			cancel()
		}
	})
	assert.EqualInt(t.Fatalf, want, len(ticks))
	return ticks
}

func (s *server) waitForPriceRequest(count int) int64 {
	for {
		s.mu.Lock()
		if len(s.priceRequests) >= count {
			defer s.mu.Unlock()
			return s.priceRequests[count-1]
		}
		s.mu.Unlock()
		time.Sleep(time.Millisecond)
	}
}

func TestPriceFeed(t *testing.T) {
	b, s := newTestBroker(t)
	send := func(id int64, tickType ibapi.TickType, price float64) {
		s.events.TickPrice(id, tickType, price, ibapi.TickAttrib{})
	}
	ticks := receiveUntil(t, b, 4, func() {
		id := s.waitForPriceRequest(1)
		send(id, ibapi.BID, 100) // no ask yet
		send(id+99, ibapi.ASK, 1)
		send(id, ibapi.ASK, 100.5)
		send(id, ibapi.LAST, 7)
		send(id, ibapi.BID, 101) // above the ask, the new ask follows
		send(id, ibapi.ASK, 101)
		send(id, ibapi.BID, -1) // no buyer

		s.events.Error(-1, 0, 1101, "data lost", "")
		id = s.waitForPriceRequest(2)
		send(id, ibapi.DELAYED_BID, 200) // old prices are forgotten
		send(id, ibapi.DELAYED_ASK, 201)

		s.events.ConnectionClosed()
		id = s.waitForPriceRequest(3)
		send(id, ibapi.BID, 300)
		send(id, ibapi.ASK, 300)
	})
	var got []string
	for _, currentTick := range ticks {
		got = append(got, currentTick.Instrument+" "+currentTick.Bid.String()+" "+currentTick.Ask.String())
	}
	assert.EqualStrings(t, "AAPL 100 100.5, AAPL 101 101, AAPL 200 201, AAPL 300 300", strings.Join(got, ", "))
	assert.EqualInt(t, 2, s.connects)
	assert.EqualInt(t, livePrices, int(s.marketDataType))
}
