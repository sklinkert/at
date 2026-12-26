package coinbase

import (
	"testing"
	"time"

	"github.com/preichenberger/go-coinbasepro/v2"
	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/internal/paperwallet"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/tick"
)

func ticker(bid, ask string) coinbasepro.Message {
	return coinbasepro.Message{
		Type:      "ticker",
		ProductID: "BTC-USD",
		Time:      coinbasepro.Time(time.Date(2024, 1, 2, 12, 0, 0, 0, time.UTC)),
		BestBid:   bid,
		BestAsk:   ask,
	}
}

func TestHandleMessage_OrdersAreFilledAtTheReceivedPrice(t *testing.T) {
	cb := New("BTC-USD", paperwallet.New())

	cb.handleMessage(ticker("99", "101"), func(tick.Tick) {
		order := broker.NewMarketOrder(broker.BuyDirectionLong, 1, "BTC-USD", decimal.NewFromInt(120), decimal.NewFromInt(90))
		_, err := cb.Buy(order)
		assert.NoError(t.Fatalf, err)
	})

	open, err := cb.GetOpenPositions()
	assert.NoError(t.Fatalf, err)
	assert.EqualInt(t.Fatalf, 1, len(open))
	assert.EqualStrings(t, "101", open[0].BuyPrice.String())

	cb.handleMessage(ticker("89", "91"), func(tick.Tick) {})

	closed, err := cb.GetClosedPositions()
	assert.NoError(t.Fatalf, err)
	assert.EqualInt(t.Fatalf, 1, len(closed))
	assert.EqualStrings(t, "90", closed[0].SellPrice.String())
}

func TestHandleMessage_IgnoresUnusableMessages(t *testing.T) {
	cb := New("BTC-USD", paperwallet.New())
	heartbeat := ticker("99", "101")
	heartbeat.Type = "heartbeat"

	for _, message := range []coinbasepro.Message{heartbeat, ticker("", "101"), ticker("99", ""), ticker("0", "101"), ticker("101", "99")} {
		cb.handleMessage(message, func(received tick.Tick) {
			t.Errorf("unexpected tick: %s", received.String())
		})
	}
}
