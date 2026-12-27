package sma10

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/ohlc"
)

const long, short = broker.BuyDirectionLong, broker.BuyDirectionShort

var tuesday = time.Date(2024, 1, 2, 12, 0, 0, 0, time.UTC)

// candle has a high and a low that are 1 away from the price.
func candle(at time.Time, price float64) *ohlc.OHLC {
	c := ohlc.New("TEST", at, time.Hour, false)
	for _, p := range []float64{price, price + 1, price - 1, price} {
		c.NewPrice(decimal.NewFromFloat(p), at)
	}
	c.ForceClose()
	return c
}

// afterTrend returns a strategy that has seen 200 candles going from 101 to 300, or from 300 to 101.
func afterTrend(up bool) *SMA {
	s := New("TEST", time.Hour)
	for i := 1; i <= int(s.GetWarmUpCandleAmount()); i++ {
		price := float64(100 + i)
		if !up {
			price = float64(301 - i)
		}
		s.OnWarmUpCandle(candle(tuesday, price))
	}
	return s
}

func onCandle(s *SMA, c *ohlc.OHLC) (toOpen []broker.Order, toClosePositions []broker.Position) {
	toOpen, _, toClosePositions = s.OnCandle([]*ohlc.OHLC{c})
	return
}

func TestSMA_Entry(t *testing.T) {
	for name, tc := range map[string]struct {
		up         bool
		price      float64
		wantOrders int
	}{
		"long: below SMA 10, above SMA 200":  {true, 295, 1},
		"not below SMA 10":                   {true, 296, 0},
		"long: at SMA 200":                   {true, 200.5, 1},
		"long: below SMA 200":                {true, 200, 0},
		"short: above SMA 10, below SMA 200": {false, 106, 1},
		"not above SMA 10":                   {false, 105, 0},
		"short: at SMA 200":                  {false, 200.5, 1},
		"short: above SMA 200":               {false, 201, 0},
	} {
		t.Run(name, func(t *testing.T) {
			toOpen, toClose := onCandle(afterTrend(tc.up), candle(tuesday, tc.price))
			assert.EqualInt(t.Fatalf, tc.wantOrders, len(toOpen))
			assert.EqualInt(t, 0, len(toClose))
		})
	}
}

func TestSMA_Orders(t *testing.T) {
	toOpen, _ := onCandle(afterTrend(true), candle(tuesday, 250))
	assert.EqualStrings(t, "long 250 255 248.75", describe(toOpen[0]))

	toOpen, _ = onCandle(afterTrend(false), candle(tuesday, 150))
	assert.EqualStrings(t, "short 150 147 150.75", describe(toOpen[0]))
}

func describe(o broker.Order) string {
	price := map[broker.BuyDirection]string{long: "long 250 ", short: "short 150 "}[o.Direction]
	return price + o.TargetPrice.String() + " " + o.StopLossPrice.String()
}

func TestSMA_NeedsWarmUp(t *testing.T) {
	toOpen, toClose := onCandle(New("TEST", time.Hour), candle(tuesday, 250))
	assert.EqualInt(t, 0, len(toOpen)+len(toClose))
}

func TestSMA_Exit(t *testing.T) {
	for name, tc := range map[string]struct {
		direction broker.BuyDirection
		up        bool
		price     float64
		wantClose int
	}{
		"long above SMA 10":      {long, true, 296, 1},
		"long not above SMA 10":  {long, true, 295, 0},
		"short below SMA 10":     {short, false, 105, 1},
		"short not below SMA 10": {short, false, 106, 0},
	} {
		t.Run(name, func(t *testing.T) {
			s := afterTrend(tc.up)
			s.OnPosition([]broker.Position{{BuyDirection: tc.direction}}, nil)
			toOpen, toClose := onCandle(s, candle(tuesday, tc.price))
			assert.EqualInt(t, tc.wantClose, len(toClose))
			assert.EqualInt(t, 0, len(toOpen))
		})
	}
}

func TestSMA_TradingHours(t *testing.T) {
	defer func(local *time.Location) { time.Local = local }(time.Local)

	for name, tc := range map[string]struct {
		at         time.Time
		wantOrders int
	}{
		"friday":            {tuesday.AddDate(0, 0, 3), 1},
		"saturday":          {tuesday.AddDate(0, 0, 4), 0},
		"sunday":            {tuesday.AddDate(0, 0, 5), 0},
		"new york opens":    {tuesday.Add(2 * time.Hour), 0},
		"after the opening": {tuesday.Add(3 * time.Hour), 1},
		"new york closes":   {tuesday.Add(9 * time.Hour), 0},
		"after the close":   {tuesday.Add(10 * time.Hour), 1},
	} {
		for _, hours := range []int{-12, 0, 14} { // the time zone of the computer must not matter
			time.Local = time.FixedZone("local", hours*60*60)
			for up, price := range map[bool]float64{true: 250, false: 150} {
				toOpen, _ := onCandle(afterTrend(up), candle(tc.at, price))
				if len(toOpen) != tc.wantOrders {
					t.Errorf("%s, UTC%+d: want %d orders, got %d", name, hours, tc.wantOrders, len(toOpen))
				}
			}
		}
	}
}
