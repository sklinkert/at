package harami

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/ohlc"
)

func candle(open, high, low, close float64) *ohlc.OHLC {
	at := time.Date(2024, 1, 2, 12, 0, 0, 0, time.UTC)
	c := ohlc.New("TEST", at, time.Hour, false)
	for _, price := range []float64{open, high, low, close} {
		c.NewPrice(decimal.NewFromFloat(price), at)
	}
	c.ForceClose()
	return c
}

func warmedUp(price float64) *Harami {
	s := New("TEST", time.Hour)
	for i := 0; i < int(s.GetWarmUpCandleAmount()); i++ {
		s.OnWarmUpCandle(candle(price, price+1, price-1, price))
	}
	return s
}

var (
	falling = candle(110, 111, 99, 100)
	inside  = candle(103, 108, 102, 107)
)

func TestHarami_Entry(t *testing.T) {
	for name, tc := range map[string]struct {
		average       float64
		first, second *ohlc.OHLC
		wantOrders    int
	}{
		"harami":                      {90, falling, inside, 1},
		"below the average":           {120, falling, inside, 0},
		"first candle rises":          {90, candle(100, 111, 99, 110), inside, 0},
		"second candle falls":         {90, falling, candle(107, 108, 102, 103), 0},
		"second candle does not move": {90, falling, candle(105, 108, 102, 105), 0},
		"high outside the first body": {90, falling, candle(103, 110, 102, 107), 0},
		"low outside the first body":  {90, falling, candle(103, 108, 100, 107), 0},
	} {
		t.Run(name, func(t *testing.T) {
			toOpen, _, toClose := warmedUp(tc.average).OnCandle([]*ohlc.OHLC{tc.first, tc.second})
			assert.EqualInt(t.Fatalf, tc.wantOrders, len(toOpen))
			assert.EqualInt(t, 0, len(toClose))
			if tc.wantOrders == 1 {
				assert.True(t, toOpen[0].Direction == broker.BuyDirectionLong)
				assert.EqualStrings(t, "214", toOpen[0].TargetPrice.String())
				assert.EqualStrings(t, "106.465", toOpen[0].StopLossPrice.String())
			}
		})
	}
}

func TestHarami_NeedsTwoCandlesAndWarmUp(t *testing.T) {
	toOpen, _, _ := warmedUp(90).OnCandle([]*ohlc.OHLC{inside})
	assert.EqualInt(t, 0, len(toOpen))
	toOpen, _, _ = New("TEST", time.Hour).OnCandle([]*ohlc.OHLC{falling, inside})
	assert.EqualInt(t, 0, len(toOpen))
}

func TestHarami_Exit(t *testing.T) {
	for name, tc := range map[string]struct {
		average, closePrice float64
		wantClose           int
	}{
		"above the last 7 highs":     {100, 102, 1},
		"not above the last 7 highs": {100, 101, 0},
		"at the average":             {100, 100, 0},
		"below the average":          {100, 99, 1},
	} {
		t.Run(name, func(t *testing.T) {
			s := warmedUp(tc.average)
			s.OnPosition([]broker.Position{{Reference: "p"}}, nil)
			_, _, toClose := s.OnCandle([]*ohlc.OHLC{falling, candle(tc.closePrice, tc.closePrice, tc.closePrice, tc.closePrice)})
			assert.EqualInt(t, tc.wantClose, len(toClose))
		})
	}
}

func TestHarami_OpensOnlyOnePosition(t *testing.T) {
	s := warmedUp(106)
	s.OnPosition([]broker.Position{{Reference: "p"}}, nil)
	toOpen, _, _ := s.OnCandle([]*ohlc.OHLC{falling, inside})
	assert.EqualInt(t, 0, len(toOpen))
}
