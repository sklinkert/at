package alpaca

import (
	"log/slog"
	"time"

	"github.com/alpacahq/alpaca-trade-api-go/v3/marketdata/stream"
	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/pkg/tick"
)

// ListenToPriceFeed reports the price of every trade as bid and ask.
func (b *Broker) ListenToPriceFeed(onTick func(tick.Tick)) {
	options := []stream.StockOption{
		stream.WithCredentials(b.config.APIKey, b.config.APISecret),
		stream.WithReconnectSettings(0, 5*time.Second), // 0 = try forever
		stream.WithProcessors(1),                       // keeps the order
		stream.WithTrades(func(trade stream.Trade) {
			price := decimal.NewFromFloat(trade.Price)
			currentTick := tick.New(trade.Symbol, trade.Timestamp, price, price)
			if err := currentTick.Validate(); err != nil {
				slog.Warn("Ignoring invalid price", "error", err)
				return
			}
			onTick(currentTick)
		}, b.instrument),
	}
	if b.streamURL != "" {
		options = append(options, stream.WithBaseURL(b.streamURL))
	}

	client := stream.NewStocksClient(b.config.Feed, options...)
	if err := client.Connect(b.ctx); err != nil {
		slog.Error("Cannot connect to the Alpaca price feed", "error", err)
		return
	}
	if err := <-client.Terminated(); err != nil {
		slog.Error("Alpaca price feed stopped", "error", err)
	}
}
