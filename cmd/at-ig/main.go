package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/sklinkert/at/internal/broker/ig"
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
	"github.com/sklinkert/igmarkets"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func fatal(msg string, err error) {
	slog.Error(msg, "error", err)
	os.Exit(1)
}

// Example setup for IG.com broker

// GitRev is injected by compiler by -X main.Version=$(VERSION)
var GitRev string

var conf struct {
	broker                string
	gatherPerformanceData bool
	instrument            string
	debug                 bool
	recordPrices          bool
	dbHost                string
	dbUser                string
	dbPassword            string
	dbName                string
	dbPort                int
	strategyName          string
	priceDBFile           string
	yearFrom              int
	yearTo                int
	candleDuration        string
	igAPIURL              string
	igIdentifier          string
	igAPIKey              string
	igPassword            string
	igAccountID           string
	currencyCode          string
}

func mustConnectDB() *gorm.DB {
	var err error
	var db *gorm.DB
	if conf.dbHost == "sqlite" {
		db, err = gorm.Open(sqlite.Open("at-demo.db"), &gorm.Config{})
	} else {
		dsn := fmt.Sprintf("host=%s user=%s password=%s dbname=%s port=%d sslmode=require",
			conf.dbHost, conf.dbUser, conf.dbPassword, conf.dbName, conf.dbPort)
		db, err = gorm.Open(postgres.Open(dsn), &gorm.Config{})
	}
	if err != nil {
		fatal("failed to connect database", err)
	}
	if err := storage.Migrate(db); err != nil {
		fatal("database migration failed", err)
	}
	return db
}

func main() {
	var ctx = context.Background()

	lvl := new(slog.LevelVar)
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: lvl})))

	var err error
	var e env.Reader
	conf.debug = e.Bool("DEBUG")
	conf.recordPrices = e.Bool("RECORD_PRICES")
	conf.gatherPerformanceData = e.Bool("PERFORMANCE_DATA")
	conf.priceDBFile = e.String("PRICE_DB_FILE", "/data/EURUSD/db")
	conf.instrument = e.String("INSTRUMENT", "CS.D.EURUSD.MINI.IP")
	conf.currencyCode = e.String("CURRENCY_CODE", "EUR")
	conf.broker = e.String("BROKER", "none")
	conf.strategyName = e.String("STRATEGY", strategy.NameRSI)
	conf.candleDuration = e.String("CANDLE_DURATION", "60m")
	conf.igAPIURL = e.String("IG_API_URL", igmarkets.DemoAPIURL)
	conf.igIdentifier = e.String("IG_IDENTIFIER", "")
	conf.igAPIKey = e.String("IG_API_KEY", "")
	conf.igPassword = e.String("IG_PASSWORD", "")
	conf.igAccountID = e.String("IG_ACCOUNT", "")
	conf.dbHost = e.String("DB_HOST", "guest")
	conf.dbUser = e.String("DB_USER", "guest")
	conf.dbPassword = e.String("DB_PASSWORD", "guest")
	conf.dbName = e.String("DB_NAME", "guest")
	conf.dbPort = e.Int("DB_PORT", 25060)
	conf.yearFrom = e.Int("YEAR_FROM", 1970)
	conf.yearTo = e.Int("YEAR_TO", 2022)
	if err := e.Err(); err != nil {
		fatal("env loading failed", err)
	}
	if conf.debug {
		lvl.Set(slog.LevelDebug)
	}
	if GitRev == "" {
		slog.Error("GitRev not set")
		os.Exit(1)
	}

	candleDuration, err := time.ParseDuration(conf.candleDuration)
	if err != nil {
		fatal("cannot parse candle duration", err)
	}

	var strategyBackend strategy.Strategy
	switch conf.strategyName {
	case strategy.NameHeikinAshi:
		strategyBackend = heikinashi.New(conf.instrument)
	case strategy.NameScalper:
		strategyBackend = scalper.New(conf.instrument)
	case strategy.NameStochRSI:
		strategyBackend = stochrsi.New(conf.instrument)
	case strategy.NameLowCandle:
		strategyBackend = lowcandle.New(conf.instrument, candleDuration)
	case strategy.NameRSI:
		strategyBackend = rsi.New(conf.instrument, candleDuration)
	case strategy.NameRSIADX:
		strategyBackend = rsiadx.New(conf.instrument, candleDuration)
	default:
		slog.Error("unsupported strategy", "strategy", conf.strategyName)
		os.Exit(1)
	}

	slog.Info("Starting broker " + conf.broker)

	brokerBackend, err := ig.New(conf.instrument, conf.igAPIURL, conf.igAPIKey, conf.igAccountID,
		conf.igIdentifier, conf.igPassword)
	if err != nil {
		fatal("ig.New() failed", err)
	}

	db := mustConnectDB()
	candles := storage.NewCandleRepository(db)

	options := []trader.Option{
		trader.WithBroker(brokerBackend),
		trader.WithPersistCandleData(candles),
		trader.WithStrategy(strategyBackend),
		trader.WithFeedStoredCandles(strategyBackend, candles),
		trader.WithCurrencyCode(conf.currencyCode),
	}
	if conf.recordPrices {
		options = append(options, trader.WithPersistTickData(storage.NewTickRepository(db)))
	}
	tr := trader.New(ctx, conf.instrument, GitRev, options...)
	if err := tr.Start(); err != nil {
		fatal("failed to start trader", err)
	}
	tr.Summary()
}
