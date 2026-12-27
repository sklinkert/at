package ib

import (
	"errors"
	"log/slog"
	"time"

	"github.com/scmhub/ibapi"
	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/pkg/tick"
)

const (
	livePrices    = 1
	delayedPrices = 3
)

// ListenToPriceFeed reconnects after a disconnect, TWS and IB Gateway restart every day. It
// returns if the state of a trade is unknown after that.
func (b *Broker) ListenToPriceFeed(onTick func(tick.Tick)) {
	defer func() { _ = b.client.Disconnect() }()
	for b.ctx.Err() == nil {
		b.receive(onTick)
		if b.ctx.Err() != nil {
			return
		}
		slog.Warn("Connection to Interactive Brokers lost")
		for b.ctx.Err() == nil {
			err := b.start()
			if err == nil {
				slog.Info("Connected to Interactive Brokers again")
				break
			}
			slog.Error("Cannot reconnect to Interactive Brokers", "error", err)
			if errors.Is(err, errUnknownOutcome) {
				return
			}
			select {
			case <-b.ctx.Done():
			case <-time.After(b.reconnectDelay):
			}
		}
	}
}

// receive returns when the connection is lost or ctx is done.
func (b *Broker) receive(onTick func(tick.Tick)) {
	for {
		b.mu.Lock()
		closed, changed := b.session.closed, b.changed
		subscribe := b.session.priceRequest == 0
		if subscribe {
			b.session.priceRequest = b.session.takeID()
			b.session.bid, b.session.ask = 0, 0
		}
		id := b.session.priceRequest
		b.mu.Unlock()

		if subscribe {
			b.subscribe(id)
		}
		select {
		case <-b.ctx.Done():
			return
		case <-closed:
			return
		case currentTick := <-b.ticks:
			onTick(currentTick)
		case <-changed: // the subscription may be lost
		}
	}
}

func (b *Broker) subscribe(id int64) {
	priceType := int64(livePrices)
	if b.config.DelayedPrices {
		priceType = delayedPrices
	}
	b.client.ReqMarketDataType(priceType)
	b.client.ReqMktData(id, b.contract, "", false, false, nil)
}

func (e *events) TickPrice(id int64, tickType ibapi.TickType, price float64, _ ibapi.TickAttrib) {
	e.b.mu.Lock()
	defer e.b.mu.Unlock()
	s := &e.b.session
	if id != s.priceRequest {
		return
	}
	switch tickType {
	case ibapi.BID, ibapi.DELAYED_BID:
		s.bid = price
	case ibapi.ASK, ibapi.DELAYED_ASK:
		s.ask = price
	default:
		return
	}
	if s.bid <= 0 || s.ask < s.bid { // no price, or only one side has been updated yet
		return
	}
	currentTick := tick.New(e.b.instrument, time.Now(), decimal.NewFromFloat(s.bid), decimal.NewFromFloat(s.ask))
	select {
	case e.b.ticks <- currentTick:
	default:
		slog.Error("Price dropped, the strategy is too slow", "tick", currentTick.String())
	}
}
