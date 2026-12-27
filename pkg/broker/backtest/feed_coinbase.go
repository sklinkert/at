package backtest

import (
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/preichenberger/go-coinbasepro/v2"
	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/pkg/ohlc"
)

const (
	coinbaseURL               = "https://api.exchange.coinbase.com"
	coinbaseCandlesPerRequest = 300
)

var coinbaseGranularities = []time.Duration{
	24 * time.Hour, 6 * time.Hour, time.Hour, 15 * time.Minute, 5 * time.Minute, time.Minute,
}

func (b *Backtest) retrieveCandlesFromCoinbase(receiver chan ohlc.OHLC) {
	defer close(receiver)

	client := coinbasepro.NewClient()
	client.BaseURL = coinbaseURL
	client.RetryCount = 5 // only used if the rate limit is hit

	if err := b.fetchCoinbaseCandles(client, receiver); err != nil {
		panic(fmt.Sprintf("cannot fetch candles from coinbase: %v", err))
	}
}

func (b *Backtest) fetchCoinbaseCandles(client *coinbasepro.Client, receiver chan<- ohlc.OHLC) error {
	granularity, err := coinbaseGranularity(b.candlePeriod)
	if err != nil {
		return err
	}

	var count int
	for from := b.periodFrom; !from.After(b.periodTo); from = from.Add(coinbaseCandlesPerRequest * granularity) {
		to := from.Add((coinbaseCandlesPerRequest - 1) * granularity)
		if to.After(b.periodTo) {
			to = b.periodTo
		}
		rates, err := client.GetHistoricRates(b.instrument, coinbasepro.GetHistoricRatesParams{
			Start:       from,
			End:         to,
			Granularity: int(granularity.Seconds()),
		})
		if err != nil {
			return fmt.Errorf("%s from %s to %s: %w", b.instrument, from, to, err)
		}

		slices.Reverse(rates) // newest first
		for _, rate := range rates {
			receiver <- b.coinbaseCandle(rate, granularity)
		}
		count += len(rates)
	}

	slog.Info("Candles fetched from Coinbase", "count", count, "duration", granularity)
	return nil
}

// coinbaseGranularity returns the longest candle Coinbase offers that the wanted candle can be built from.
func coinbaseGranularity(candlePeriod time.Duration) (time.Duration, error) {
	for _, granularity := range coinbaseGranularities {
		if candlePeriod >= granularity && candlePeriod%granularity == 0 {
			return granularity, nil
		}
	}
	return 0, fmt.Errorf("candle duration must be in full minutes: %s", candlePeriod)
}

func (b *Backtest) coinbaseCandle(rate coinbasepro.HistoricRate, granularity time.Duration) ohlc.OHLC {
	start := rate.Time.UTC()
	candle := ohlc.New(b.instrument, start, granularity, false)
	for _, price := range []float64{rate.Open, rate.High, rate.Low, rate.Close} {
		candle.NewPrice(decimal.NewFromFloat(price), start)
	}
	candle.ForceClose()
	return *candle
}
