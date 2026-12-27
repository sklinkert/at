package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/alpacahq/alpaca-trade-api-go/v3/marketdata"
	"github.com/sklinkert/at/internal/broker/alpaca"
	"github.com/sklinkert/at/internal/env"
	"github.com/sklinkert/at/internal/storage"
	"github.com/sklinkert/at/internal/strategy"
	heikinashi "github.com/sklinkert/at/internal/strategy/HeikinAshi"
	"github.com/sklinkert/at/internal/strategy/lowcandle"
	"github.com/sklinkert/at/internal/strategy/rsi"
	"github.com/sklinkert/at/internal/strategy/rsiadx"
	"github.com/sklinkert/at/internal/strategy/scalper"
	"github.com/sklinkert/at/internal/strategy/stochrsi"
	"github.com/sklinkert/at/internal/trader"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func main() {
	if err := run(); err != nil {
		slog.Error("at-alpaca failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	var e env.Reader
	debug := e.Bool("DEBUG")
	instrument := e.String("INSTRUMENT", "AAPL")
	strategyName := e.String("STRATEGY", strategy.NameRSI)
	duration := e.String("CANDLE_DURATION", "60m")
	dbFile := e.String("DB_FILE", "at-alpaca.db")
	recordPrices := e.Bool("RECORD_PRICES")
	config := alpaca.Config{
		APIKey:    e.RequiredString("APCA_API_KEY_ID"),
		APISecret: e.RequiredString("APCA_API_SECRET_KEY"),
		BaseURL:   e.String("APCA_API_BASE_URL", alpaca.PaperURL),
		Feed:      e.String("ALPACA_FEED", marketdata.IEX),
	}
	if err := e.Err(); err != nil {
		return err
	}
	if debug {
		slog.SetLogLoggerLevel(slog.LevelDebug)
	}

	candleDuration, err := time.ParseDuration(duration)
	if err != nil {
		return fmt.Errorf("CANDLE_DURATION is invalid: %w", err)
	}
	selected, err := newStrategy(strategyName, instrument, candleDuration)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	broker, err := alpaca.New(ctx, instrument, config)
	if err != nil {
		return err
	}
	slog.Info("Connected to Alpaca", "RealMoney", config.BaseURL == alpaca.LiveURL, "Instrument", instrument)

	db, err := gorm.Open(sqlite.Open(dbFile), &gorm.Config{})
	if err != nil {
		return err
	}
	if err := storage.Migrate(db); err != nil {
		return err
	}
	candles := storage.NewCandleRepository(db)

	options := []trader.Option{
		trader.WithBroker(broker),
		trader.WithPersistCandleData(candles),
		trader.WithStrategy(selected),
		trader.WithFeedStoredCandles(selected, candles),
		trader.WithCurrencyCode("USD"),
	}
	if recordPrices {
		options = append(options, trader.WithPersistTickData(storage.NewTickRepository(db)))
	}
	tr := trader.New(ctx, instrument, "", options...)
	if err := tr.Start(); err != nil {
		return err
	}
	tr.Summary()
	return nil
}

func newStrategy(name, instrument string, candleDuration time.Duration) (strategy.Strategy, error) {
	switch name {
	case strategy.NameHeikinAshi:
		return heikinashi.New(instrument), nil
	case strategy.NameScalper:
		return scalper.New(instrument), nil
	case strategy.NameStochRSI:
		return stochrsi.New(instrument), nil
	case strategy.NameLowCandle:
		return lowcandle.New(instrument, candleDuration), nil
	case strategy.NameRSI:
		return rsi.New(instrument, candleDuration), nil
	case strategy.NameRSIADX:
		return rsiadx.New(instrument, candleDuration), nil
	}
	return nil, fmt.Errorf("unsupported strategy %q", name)
}
