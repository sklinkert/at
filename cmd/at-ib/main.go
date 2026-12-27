package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/rs/zerolog"
	"github.com/scmhub/ibapi"
	"github.com/sklinkert/at/internal/env"
	"github.com/sklinkert/at/pkg/broker/ib"
	"github.com/sklinkert/at/pkg/storage"
	"github.com/sklinkert/at/pkg/strategy"
	"github.com/sklinkert/at/pkg/strategy/heikinashi"
	"github.com/sklinkert/at/pkg/strategy/lowcandle"
	"github.com/sklinkert/at/pkg/strategy/rsi"
	"github.com/sklinkert/at/pkg/strategy/rsiadx"
	"github.com/sklinkert/at/pkg/strategy/scalper"
	"github.com/sklinkert/at/pkg/strategy/stochrsi"
	"github.com/sklinkert/at/pkg/trader"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func main() {
	if err := run(); err != nil {
		slog.Error("at-ib failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	var e env.Reader
	debug := e.Bool("DEBUG")
	instrument := e.String("INSTRUMENT", "AAPL")
	strategyName := e.String("STRATEGY", strategy.NameRSI)
	duration := e.String("CANDLE_DURATION", "60m")
	dbFile := e.String("DB_FILE", "at-ib.db")
	recordPrices := e.Bool("RECORD_PRICES")
	config := ib.Config{
		Host:            e.String("IB_HOST", ib.DefaultHost),
		Port:            e.Int("IB_PORT", ib.DefaultPort),
		ClientID:        int64(e.Int("IB_CLIENT_ID", 1)),
		Account:         e.String("IB_ACCOUNT", ""),
		Currency:        e.String("IB_CURRENCY", "USD"),
		PrimaryExchange: e.String("IB_PRIMARY_EXCHANGE", ""),
		RealMoney:       e.Bool("IB_REAL_MONEY"),
		DelayedPrices:   e.Bool("IB_DELAYED_PRICES"),
		TradeFile:       e.String("IB_TRADE_FILE", ""),
	}
	if err := e.Err(); err != nil {
		return err
	}
	if debug {
		slog.SetLogLoggerLevel(slog.LevelDebug)
	} else {
		ibapi.SetLogLevel(int(zerolog.WarnLevel))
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
	broker, err := ib.New(ctx, instrument, config)
	if err != nil {
		return err
	}
	slog.Info("Connected to Interactive Brokers", "RealMoneyAllowed", config.RealMoney, "Instrument", instrument)

	db, err := gorm.Open(sqlite.Open(dbFile), &gorm.Config{})
	if err != nil {
		return err
	}
	if err := storage.Migrate(db); err != nil {
		return err
	}
	currency := config.Currency
	if _, quote, isPair := strings.Cut(instrument, "."); isPair {
		currency = quote
	}
	candles := storage.NewCandleRepository(db)

	options := []trader.Option{
		trader.WithBroker(broker),
		trader.WithPersistCandleData(candles),
		trader.WithStrategy(selected),
		trader.WithFeedStoredCandles(selected, candles),
		trader.WithCurrencyCode(currency),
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
