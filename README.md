# Automated Trader (at)

[![CI](https://github.com/sklinkert/at/actions/workflows/ci.yaml/badge.svg)](https://github.com/sklinkert/at/actions/workflows/ci.yaml)
[![Go Reference](https://pkg.go.dev/badge/github.com/sklinkert/at.svg)](https://pkg.go.dev/github.com/sklinkert/at)
[![Go Version](https://img.shields.io/github/go-mod/go-version/sklinkert/at)](go.mod)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

A Go framework for building, backtesting, and running automated trading strategies for stocks, forex, and crypto.

You write the strategy. `at` feeds it with prices, executes its orders, and measures the result. The same strategy runs in a backtest, with simulated money, and against a real broker.

> **This is a framework, not a ready-made trading bot.** The bundled strategies are examples, not profitable systems.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/architecture-dark.svg">
  <img alt="The broker sends prices and positions to the trader. The trader sends candles, ticks and positions to your strategy, and executes the orders it returns." src="docs/architecture-light.svg">
</picture>

**Contents:** [Quick start](#quick-start) · [Write your own strategy](#write-your-own-strategy) · [Backtest your own data](#backtest-your-own-data) · [Trade live](#trade-live) · [Project layout](#project-layout)

## Quick start

You need Go 1.26 or newer. No account and no download of price data: a small EUR/USD sample is included.

```sh
git clone https://github.com/sklinkert/at.git && cd at

# 1. Import the sample prices into ./data/EURUSD.db
IMPORT_HISTDATA_CSV_FILES="examples/sample-data/EURUSD-2021-01.csv" INSTRUMENT="EURUSD" \
  go run ./cmd/import-histdata

# 2. Backtest the RSI strategy
PRICE_DB_FILE="./data/EURUSD.db" INSTRUMENT="EURUSD" STRATEGY="rsi" CANDLE_DURATION="1m" \
YEAR_FROM=2021 YEAR_TO=2021 \
  go run ./cmd/backtesting
```

You get a summary (shortened here):

```
  Initial balance: 1000
      End Balance: 999.7341098004
           Period: 04.01.2021 -> 05.01.2021
  Total positions: 69 (33 long, 36 short)
 Profit positions: 26 (37.68%)
          Max win: 0.18% 0.00 (22.91 pips)
         Max loss: -0.62% -0.01 (-78.70 pips)
Total performance: -0.27 (-2658.90 pips)
     Max drawdown: -0.03% -0.27
     Sharpe ratio: n/a
    Profit factor: 0.15
```

- **Max drawdown:** the largest loss from a peak of the account value, including open positions.
- **Sharpe ratio:** yearly return compared to its ups and downs, from daily values. Needs at least 30 days.
- **Profit factor:** all profits divided by all losses. Below 1, the strategy loses money.

| Result | Where |
|---|---|
| Every trade as CSV | `results/backtesting_result.csv` |
| Price chart with trades | <http://localhost:8080/chart> |
| Equity curve | <http://localhost:8080/equity> |

The program keeps running to serve the charts. Stop it with `Ctrl+C`.

Equity curve of a longer backtest (S&P 500, `rsiadx`, 2020 to 2021):

![Equity curve of a backtest](docs/backtest-equity-curve.png)

## Write your own strategy

A strategy implements the [`Strategy`](pkg/strategy/strategy.go) interface. The important part is `OnCandle`. It is called after every closed candle and returns what to open and what to close:

```go
func (s *Dip) OnCandle(closedCandles []*ohlc.OHLC) (toOpen, toClose []broker.Order, toClosePositions []broker.Position) {
	candle := closedCandles[len(closedCandles)-1]
	s.sma.Insert(candle)

	average, err := s.sma.Value()
	if err != nil || len(s.openPositions) > 0 {
		return // not enough candles yet, or already invested
	}

	// Buy if the price is 0.1% below its average. Take profit at +0.2%, stop at -0.1%.
	if candle.Close.InexactFloat64() < average[sma.Value]*0.999 {
		target := candle.Close.Mul(decimal.NewFromFloat(1.002))
		stopLoss := candle.Close.Mul(decimal.NewFromFloat(0.999))
		toOpen = append(toOpen, broker.NewMarketOrder(broker.BuyDirectionLong, 1, s.instrument, target, stopLoss))
	}
	return
}
```

To run it:

1. Create your own project and add `at` with `go get github.com/sklinkert/at@latest`. No fork needed.
2. Copy [`examples/custom-strategy`](examples/custom-strategy). It has this strategy and a backtest of it with the sample prices: `go run .`
3. To trade live, replace the backtest with a broker, as in [`cmd/at-alpaca/main.go`](cmd/at-alpaca/main.go).

There is no stable version yet, so names can still change.

Good to know:

- Target and stop loss are optional. Pass `decimal.Zero` to leave one out.
- `OnTick` is called for every price, but orders can only be placed from `OnCandle`.

**Included strategies:** `rsi`, `rsiadx`, `sma10`, `stochrsi`, `engulfing`, `harami`, `lowcandle`, `scalper`, `heikinashi`

**Included indicators:** ADX, ATR, RSI, SMA, Stochastic, Stochastic RSI, and candlestick patterns, see [`pkg/indicator`](pkg/indicator)

## Backtest your own data

1. Download tick data as CSV from [histdata.com](https://www.histdata.com/) (forex, gold, S&P 500). The [import guide](cmd/import-histdata/README.md) has a download script.
2. Import it as in the quick start. `IMPORT_HISTDATA_CSV_FILES` takes several files, separated by commas.
3. Set the period with `YEAR_FROM`, `MONTH_FROM`, `YEAR_TO` and `MONTH_TO`.

For crypto, you can load prices directly from Coinbase. This needs no account and no import:

```sh
PRICE_SOURCE="COINBASE" INSTRUMENT="BTC-USD" STRATEGY="rsi" CANDLE_DURATION="1h" \
YEAR_FROM=2024 MONTH_FROM=1 YEAR_TO=2024 MONTH_TO=1 \
  go run ./cmd/backtesting
```

Coinbase returns 300 candles per request, so short candles over a long period take a while.

By default, positions can be larger than the balance, as with leveraged forex and CFD accounts. Set `CHECK_BALANCE=1` to reject orders that the balance cannot pay for.

Set the costs of your broker, otherwise the results look too good: `TRADING_FEE_PERCENT` is charged for every purchase and every sale, `SLIPPAGE` is how much worse than quoted your price is, for example `0.0001` for EUR/USD. If your prices have no spread, add half of it to the slippage.

All settings and their defaults are in [`.env.example`](.env.example).

## Trade live

| Broker | Simulated money | Real money |
|---|:---:|:---:|
| [IG](https://www.ig.com/) | ✅ demo account | ✅ |
| [Alpaca](https://alpaca.markets/) (US stocks) | ✅ paper account | ✅ |
| [Interactive Brokers](https://www.interactivebrokers.com/) (stocks, forex) | 🧪 paper account | 🧪 |
| [Coinbase](https://www.coinbase.com/) | ✅ paper wallet | ❌ |

🧪 = new, only tested against a simulated broker so far.

**Coinbase** uses live prices and simulated money. It needs no account:

```sh
go run ./cmd/at-coinbase
```

**IG** uses the demo account unless you set `IG_API_URL` to the live API:

```sh
IG_IDENTIFIER="..." IG_PASSWORD="..." IG_API_KEY="..." IG_ACCOUNT="..." \
INSTRUMENT="CS.D.EURUSD.MINI.IP" STRATEGY="rsi" CANDLE_DURATION="60m" DB_HOST="sqlite" \
  go run -ldflags "-X main.GitRev=$(git rev-parse --short HEAD)" ./cmd/at-ig
```

`DB_HOST="sqlite"` stores candles in a local file. For PostgreSQL, set `DB_HOST`, `DB_PORT`, `DB_USER`, `DB_PASSWORD` and `DB_NAME`.

**Alpaca** trades US stocks. It uses the free paper account unless you set `APCA_API_BASE_URL="https://api.alpaca.markets"`:

```sh
APCA_API_KEY_ID="..." APCA_API_SECRET_KEY="..." \
INSTRUMENT="AAPL" STRATEGY="rsi" CANDLE_DURATION="5m" \
  go run ./cmd/at-alpaca
```

- Target and stop loss are stored at Alpaca, so they also work while the program is not running.
- Only positions opened by this program are managed. Shares you bought yourself are never sold.
- Alpaca keeps one position per stock. Orders against an existing position are rejected, so long and short at the same time is not possible.
- Fractional shares work only for long orders without target and stop loss. Crypto is not supported.
- Prices come from the IEX exchange, which is free. With a paid data plan, set `ALPACA_FEED="sip"` for all US exchanges.

**Interactive Brokers** needs a running [IB Gateway](https://www.interactivebrokers.com/en/trading/ibgateway-stable.php) or Trader Workstation with the API enabled and "Read-Only API" switched off:

```sh
INSTRUMENT="AAPL" STRATEGY="rsi" CANDLE_DURATION="5m" IB_DELAYED_PRICES=true \
  go run ./cmd/at-ib
```

| | Paper account | Real money |
|---|---|---|
| IB Gateway | `IB_PORT=4002` (default) | `IB_PORT=4001 IB_REAL_MONEY=true` |
| Trader Workstation | `IB_PORT=7497` | `IB_PORT=7496 IB_REAL_MONEY=true` |

- `INSTRUMENT` is a stock (`AAPL`) or a currency pair (`EUR.USD`). For stocks outside the US, set `IB_CURRENCY` and `IB_PRIMARY_EXCHANGE`.
- Live prices need a market data subscription. `IB_DELAYED_PRICES=true` works without one, but is only good for tests.
- Target and stop loss are stored at Interactive Brokers, so they also work while the program is not running.
- If Interactive Brokers rejects the target or stop loss of a new order, the program closes the position at once.
- Trades are kept in `at-ib-<account>-<instrument>.json`, because the IB Gateway only reports the executions of the current day. Keep this file. If a trade cannot be explained after a restart, the program stops instead of guessing.
- Every running bot needs its own `IB_CLIENT_ID`, and has to keep it.
- Only whole shares, no futures and no options. Only positions opened by this program are managed.

### Record and replay live prices

Would a backtest have made the same trades as your live bot? Set `RECORD_PRICES=true` for any of the bots. It stores every price in the bot's database:

```sh
RECORD_PRICES=true go run ./cmd/at-coinbase
```

Then replay them with the same strategy and candle duration, and compare the trades:

```sh
PRICE_SOURCE="RECORDED" PRICE_DB_FILE="at-demo.db" INSTRUMENT="BTC-USD" STRATEGY="rsiadx" CANDLE_DURATION="1m" \
YEAR_FROM=2026 YEAR_TO=2026 \
  go run ./cmd/backtesting
```

- The strategy gets the same prices in the same order, and the same older candles to start with. Different trades come from the broker: other fill prices, fees, or rejected orders.
- A bot forgets its current candles when it restarts, the replay does not. Compare sessions without a restart.
- Busy markets need a lot of space, BTC-USD about 60 MB per day.

To add another broker, implement the [`Broker`](pkg/broker/broker.go) interface.

## Project layout

| Path | What it does |
|---|---|
| [`cmd/`](cmd) | Programs: backtest, price import, IG, Alpaca, Interactive Brokers and Coinbase bots |
| [`pkg/trader`](pkg/trader) | Builds candles, calls the strategy, executes orders |
| [`pkg/strategy`](pkg/strategy) | `Strategy` interface and examples |
| [`pkg/broker`](pkg/broker) | `Broker` interface, IG, Alpaca, Interactive Brokers, Coinbase, and backtest |
| [`examples/custom-strategy`](examples/custom-strategy) | Your own strategy in your own project |
| [`pkg/paperwallet`](pkg/paperwallet) | Simulated fills, fees, and slippage |
| [`pkg/storage`](pkg/storage) | Saves candles, ticks, and results (SQLite, PostgreSQL) |
| [`pkg/chart`](pkg/chart) | Price chart and equity curve |
| [`pkg/indicator`](pkg/indicator) | `Indicator` interface and indicators |
| [`pkg/eo`](pkg/eo) | Environment overlays: adapt a strategy to market volatility |

## Contributing

Contributions are welcome. See [CONTRIBUTING.md](CONTRIBUTING.md) for how to build, test, lint, and add a new strategy or indicator.

## Disclaimer

The developers are not liable for any losses arising from buying or selling securities. All included strategies are examples and are in no case ready trading systems. Trade at your own risk.

## License

[MIT](LICENSE)
