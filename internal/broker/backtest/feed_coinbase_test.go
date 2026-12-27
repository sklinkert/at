package backtest

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/preichenberger/go-coinbasepro/v2"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/ohlc"
)

// fakeCoinbase behaves like the real API: newest candle first, start and end included, 300 candles at most.
func fakeCoinbase(t *testing.T, requests *int) *coinbasepro.Client {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*requests++
		query := r.URL.Query()
		start, _ := time.Parse(time.RFC3339, query.Get("start"))
		end, _ := time.Parse(time.RFC3339, query.Get("end"))
		seconds, _ := strconv.Atoi(query.Get("granularity"))

		var candles []string
		for at := end.Truncate(time.Duration(seconds) * time.Second); !at.Before(start); at = at.Add(-time.Duration(seconds) * time.Second) {
			candles = append(candles, fmt.Sprintf("[%d,90,120,100,110,1]", at.Unix()))
		}
		if len(candles) > 300 || r.URL.Path != "/products/BTC-USD/candles" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprint(w, `{"message":"bad request"}`)
			return
		}
		_, _ = fmt.Fprintf(w, "[%s]", strings.Join(candles, ","))
	}))
	t.Cleanup(server.Close)

	client := coinbasepro.NewClient()
	client.BaseURL = server.URL
	return client
}

func fetch(t *testing.T, client *coinbasepro.Client, instrument string, to time.Time, period time.Duration) ([]ohlc.OHLC, error) {
	t.Helper()
	b := New(instrument, coinbaseFrom, to, nil, WithCandlePeriod(period))
	receiver := make(chan ohlc.OHLC, 1000)
	err := b.fetchCoinbaseCandles(client, receiver)
	close(receiver)

	var candles []ohlc.OHLC
	for candle := range receiver {
		candles = append(candles, candle)
	}
	return candles, err
}

var coinbaseFrom = time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)

func TestFetchCoinbaseCandles_AllPagesOldestFirst(t *testing.T) {
	for count, wantRequests := range map[int]int{1: 1, 300: 1, 301: 2, 650: 3} {
		var requests int
		to := coinbaseFrom.Add(time.Duration(count-1) * time.Minute)
		candles, err := fetch(t, fakeCoinbase(t, &requests), "BTC-USD", to, time.Minute)

		assert.NoError(t.Fatalf, err)
		assert.EqualInt(t, wantRequests, requests)
		assert.EqualInt(t.Fatalf, count, len(candles))
		for i, candle := range candles {
			assert.EqualStrings(t.Fatalf, coinbaseFrom.Add(time.Duration(i)*time.Minute).String(), candle.Start.String())
		}
	}
}

func TestFetchCoinbaseCandles_Prices(t *testing.T) {
	var requests int
	candles, err := fetch(t, fakeCoinbase(t, &requests), "BTC-USD", coinbaseFrom, time.Hour)
	assert.NoError(t.Fatalf, err)

	candle := candles[0]
	assert.EqualStrings(t, "100 120 90 110", fmt.Sprint(candle.Open, candle.High, candle.Low, candle.Close))
	assert.EqualStrings(t, "1h0m0s", candle.Duration.String())
}

func TestFetchCoinbaseCandles_Errors(t *testing.T) {
	var requests int
	client := fakeCoinbase(t, &requests)

	_, err := fetch(t, client, "UNKNOWN", coinbaseFrom, time.Minute)
	assert.ErrorIncludesMessage(t, "bad request", err)
	_, err = fetch(t, client, "BTC-USD", coinbaseFrom, 90*time.Second)
	assert.ErrorIncludesMessage(t, "full minutes", err)
}

func TestCoinbaseGranularity(t *testing.T) {
	for period, want := range map[time.Duration]time.Duration{
		time.Minute:      time.Minute,
		10 * time.Minute: 5 * time.Minute,
		30 * time.Minute: 15 * time.Minute,
		4 * time.Hour:    time.Hour,
		12 * time.Hour:   6 * time.Hour,
		24 * time.Hour:   24 * time.Hour,
	} {
		got, err := coinbaseGranularity(period)
		assert.NoError(t.Fatalf, err)
		assert.EqualStrings(t, want.String(), got.String())
	}
}
