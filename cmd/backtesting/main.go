package main

import (
	"context"
	"log/slog"
	"os"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker/backtest"
	chart "github.com/sklinkert/at/internal/chart"
	"github.com/sklinkert/at/internal/chart/amcharts"
	"github.com/sklinkert/at/internal/env"
	"github.com/sklinkert/at/internal/paperwallet"
	"github.com/sklinkert/at/internal/storage"
	"github.com/sklinkert/at/internal/strategy"
	heikinashi "github.com/sklinkert/at/internal/strategy/HeikinAshi"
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
	broker                string
	gatherPerformanceData bool
	instrument            string
	persistData           bool
	debug                 bool
	dbHost                string
	dbUser                string
	dbPassword            string
	dbName                string
	dbPort                int
	strategyName          string
	priceDBFile           string
	priceSource           string
	yearFrom              int
	yearTo                int
	monthFrom             int
	monthTo               int
	candleDuration        string
	checkBalance          bool
	initialBalance        decimal.Decimal
	tradingFeePercent     decimal.Decimal
	slippage              decimal.Decimal
	igAPIURL              string
	igIdentifier          string
	igAPIKey              string
	igPassword            string
	igAccountID           string
}

func main() {
	const BrokerBacktest = "backtest"
	var graph chart.Chart
	var ctx = context.Background()

	lvl := new(slog.LevelVar)
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: lvl})))

	var err error
	var e env.Reader
	conf.debug = e.Bool("DEBUG")
	conf.gatherPerformanceData = e.Bool("PERFORMANCE_DATA")
	conf.checkBalance = e.Bool("CHECK_BALANCE")
	conf.initialBalance = e.Amount("INITIAL_BALANCE", decimal.NewFromInt(1000))
	conf.tradingFeePercent = e.Amount("TRADING_FEE_PERCENT", decimal.NewFromFloat(0.01))
	conf.slippage = e.Amount("SLIPPAGE", decimal.Zero)
	conf.priceSource = e.String("PRICE_SOURCE", "LOCAL_DB")
	conf.priceDBFile = e.String("PRICE_DB_FILE", "/data/EURUSD/db")
	conf.instrument = e.String("INSTRUMENT", "CS.D.EURUSD.MINI.IP")
	conf.broker = e.String("BROKER", BrokerBacktest)
	conf.strategyName = e.String("STRATEGY", strategy.NameRSI)
	conf.candleDuration = e.String("CANDLE_DURATION", "60m")
	conf.yearFrom = e.Int("YEAR_FROM", 1970)
	conf.yearTo = e.Int("YEAR_TO", 2022)
	conf.monthFrom = e.Int("MONTH_FROM", 1)
	conf.monthTo = e.Int("MONTH_TO", 12)

	if err := e.Err(); err != nil {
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

	periodFrom, periodTo := backtestPeriod(conf.yearFrom, conf.monthFrom, conf.yearTo, conf.monthTo)

	var priceDBOption backtest.Option
	var traderOptions []trader.Option
	switch conf.priceSource {
	case "COINBASE":
		priceDBOption = backtest.WithQuotesSource(backtest.QuotesSourceCoinbase)
	case "RECORDED":
		ticks, warmUp, err := recordedPrices(ctx, conf.priceDBFile, conf.instrument, periodFrom, periodTo)
		if err != nil {
			fatal("cannot replay recorded prices", err)
		}
		priceDBOption = backtest.WithRecordedTicks(ticks)
		traderOptions = append(traderOptions, trader.WithFeedStoredCandles(strategyBackend, warmUp))
	default:
		priceDBOption = backtest.WithQuotesSource(backtest.QuotesSourceSqlite)
	}

	walletOptions := []paperwallet.Option{
		paperwallet.WithInitialBalance(conf.initialBalance),
		paperwallet.WithTradingFeePercent(conf.tradingFeePercent),
		paperwallet.WithSlippage(conf.slippage),
	}
	if conf.checkBalance {
		walletOptions = append(walletOptions, paperwallet.WithBalanceCheck())
	}
	papperWallet := paperwallet.New(walletOptions...)

	brokerBackend := backtest.New(conf.instrument, periodFrom, periodTo, papperWallet,
		backtest.WithPriceDBFile(conf.priceDBFile, time.Minute),
		backtest.WithCandlePeriod(candleDuration),
		priceDBOption,
	)

	//graph = plotly.NewChart()
	graph = amcharts.NewChart(conf.instrument)

	traderOptions = append(traderOptions,
		trader.WithBroker(brokerBackend),
		trader.WithStrategy(strategyBackend),
		trader.WithPersistPerformance(storage.NewPerformanceRepository(db)),
		trader.WithCandleSubscription(graph),
		trader.WithPositionSubscription(graph),
	)
	tr := trader.New(ctx, conf.instrument, "", traderOptions...)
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
