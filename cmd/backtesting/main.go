package main

import (
	"context"
	"log/slog"
	"os"
	"time"

	"github.com/lfritz/env"
	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker/backtest"
	chart "github.com/sklinkert/at/internal/chart"
	"github.com/sklinkert/at/internal/chart/amcharts"
	"github.com/sklinkert/at/internal/paperwallet"
	"github.com/sklinkert/at/internal/storage"
	"github.com/sklinkert/at/internal/strategy"
	heikinashi "github.com/sklinkert/at/internal/strategy/HeikinAshi"
	"github.com/sklinkert/at/internal/strategy/doji"
	"github.com/sklinkert/at/internal/strategy/engulfing"
	"github.com/sklinkert/at/internal/strategy/harami"
	"github.com/sklinkert/at/internal/strategy/lowcandle"
	"github.com/sklinkert/at/internal/strategy/rsi"
	"github.com/sklinkert/at/internal/strategy/rsiadx"
	"github.com/sklinkert/at/internal/strategy/scalper"
	"github.com/sklinkert/at/internal/strategy/sma10"
	"github.com/sklinkert/at/internal/strategy/stochrsi"
	"github.com/sklinkert/at/internal/trader"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func fatal(msg string, err error) {
	slog.Error(msg, "error", err)
	os.Exit(1)
}

var conf struct {
	importHistDataCSVFiles []string
	broker                 string
	gatherPerformanceData  bool
	instrument             string
	persistData            bool
	debug                  bool
	dbHost                 string
	dbUser                 string
	dbPassword             string
	dbName                 string
	dbPort                 int
	strategyName           string
	priceDBFile            string
	priceSource            string
	yearFrom               int
	yearTo                 int
	monthFrom              int
	monthTo                int
	candleDuration         string
	checkBalance           bool
	igAPIURL               string
	igIdentifier           string
	igAPIKey               string
	igPassword             string
	igAccountID            string
}

func main() {
	const BrokerBacktest = "backtest"
	var graph chart.Chart
	var ctx = context.Background()

	lvl := new(slog.LevelVar)
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: lvl})))

	var err error
	var e = env.New()
	e.Flag("DEBUG", &conf.debug, "Enable debug logging")
	e.Flag("PERFORMANCE_DATA", &conf.gatherPerformanceData, "Gather performance data and print as CSV")
	e.Flag("CHECK_BALANCE", &conf.checkBalance, "Reject orders that the balance cannot pay for")
	e.OptionalList("IMPORT_HISTDATA_CSV_FILES", &conf.importHistDataCSVFiles, ",", []string{}, "Import CSV files from histdata.com")
	e.OptionalString("PRICE_SOURCE", &conf.priceSource, "LOCAL_DB", "Price source for backtesting. E.g. 'PATTERN_TRADING'")
	e.OptionalString("PRICE_DB_FILE", &conf.priceDBFile, "/data/EURUSD/db", "SQLite DB file for price data (OHLCs)")
	e.OptionalString("INSTRUMENT", &conf.instrument, "CS.D.EURUSD.MINI.IP", "instrument to trade")
	e.OptionalString("BROKER", &conf.broker, BrokerBacktest, "Broker backend")
	e.OptionalString("STRATEGY", &conf.strategyName, strategy.NameRSI, "strategy to be executed")
	e.OptionalString("CANDLE_DURATION", &conf.candleDuration, "60m", "Duration for OHLC candle")
	e.OptionalInt("YEAR_FROM", &conf.yearFrom, 1970, "Backtesting beginning year")
	e.OptionalInt("YEAR_TO", &conf.yearTo, 2022, "Backtesting end year")
	e.OptionalInt("MONTH_FROM", &conf.monthFrom, 1, "Backtesting beginning month")
	e.OptionalInt("MONTH_TO", &conf.monthTo, 12, "Backtesting end month")

	if err := e.Load(); err != nil {
		fatal("env loading failed", err)
	}
	if conf.debug {
		lvl.Set(slog.LevelDebug)
	}

	db, err := gorm.Open(sqlite.Open("backtesting.db"), &gorm.Config{})
	if err != nil {
		fatal("failed to open database file", err)
	}
	if err := storage.Migrate(db); err != nil {
		fatal("database migration failed", err)
	}
	candleDuration, err := time.ParseDuration(conf.candleDuration)
	if err != nil {
		fatal("cannot parse candle duration", err)
	}

	var strategyBackend strategy.Strategy
	switch conf.strategyName {
	case strategy.NameDOJI:
		strategyBackend = doji.New(conf.instrument)
	case strategy.NameHeikinAshi:
		strategyBackend = heikinashi.New(conf.instrument)
	case strategy.NameScalper:
		strategyBackend = scalper.New(conf.instrument)
	case strategy.NameStochRSI:
		strategyBackend = stochrsi.New(conf.instrument)
	case strategy.NameLowCandle:
		strategyBackend = lowcandle.New(conf.instrument, candleDuration)
	case strategy.NameHarami:
		strategyBackend = harami.New(conf.instrument, candleDuration)
	case strategy.NameSMA10:
		strategyBackend = sma10.New(conf.instrument, candleDuration)
	case strategy.NameEngulfing:
		strategyBackend = engulfing.New(conf.instrument, candleDuration)
	case strategy.NameRSI:
		strategyBackend = rsi.New(conf.instrument, candleDuration)
	case strategy.NameRSIADX:
		strategyBackend = rsiadx.New(conf.instrument, candleDuration)
	default:
		slog.Error("unsupported strategy", "strategy", conf.strategyName)
		os.Exit(1)
	}

	slog.Info("Starting broker " + conf.broker)
	var dataFeed backtest.Option
	if len(conf.importHistDataCSVFiles) == 0 {
		dataFeed = backtest.WithPriceDBFile(conf.priceDBFile, time.Minute)
	} else {
		dataFeed = backtest.WithTickDataFiles(conf.importHistDataCSVFiles)
	}

	periodFrom := time.Date(conf.yearFrom, time.Month(conf.monthFrom), 1, 0, 0, 0, 0, time.UTC)
	periodTo := time.Date(conf.yearTo, time.Month(conf.monthTo), 31, 23, 23, 59, 0, time.UTC)

	var priceDBOption backtest.Option
	switch conf.priceSource {
	case "COINBASE":
		priceDBOption = backtest.WithQuotesSource(backtest.QuotesSourceCoinbase)
	default:
		priceDBOption = backtest.WithQuotesSource(backtest.QuotesSourceSqlite)
	}

	initialBalance := decimal.NewFromFloat(1000)
	tradingFeePercent := decimal.NewFromFloat(0.01)
	walletOptions := []paperwallet.Option{
		paperwallet.WithInitialBalance(initialBalance),
		paperwallet.WithTradingFeePercent(tradingFeePercent),
		//paperwallet.WithSlippage(slippageAbsolute),
	}
	if conf.checkBalance {
		walletOptions = append(walletOptions, paperwallet.WithBalanceCheck())
	}
	papperWallet := paperwallet.New(walletOptions...)

	brokerBackend := backtest.New(conf.instrument, periodFrom, periodTo, papperWallet, dataFeed,
		backtest.WithCandlePeriod(candleDuration),
		priceDBOption,
	)

	//graph = plotly.NewChart()
	graph = amcharts.NewChart(conf.instrument)

	tr := trader.New(ctx, conf.instrument, "",
		trader.WithBroker(brokerBackend),
		trader.WithStrategy(strategyBackend),
		trader.WithPersistPerformance(storage.NewPerformanceRepository(db)),
		trader.WithCandleSubscription(graph),
		trader.WithPositionSubscription(graph),
	)
	if err := tr.Start(); err != nil {
		fatal("failed to start trader", err)
	}

	chartHTML, err := graph.RenderChartToHTML()
	if err != nil {
		fatal("Unable to render chart as HTML", err)
	}
	if err := tr.SavePerformanceRecord(chartHTML); err != nil {
		slog.Error("unable to store performance record", "error", err)
	}
	tr.Summary()

	if err := graph.Start(); err != nil {
		slog.Error("failed to start amcharts server", "error", err)
	}
}
