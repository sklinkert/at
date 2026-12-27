package scalper

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/ohlc"
	"github.com/sklinkert/at/pkg/tick"
)

func candles(moves ...int64) (result []*ohlc.OHLC) {
	noon := time.Date(2024, 1, 2, 12, 0, 0, 0, time.UTC)
	for _, move := range moves {
		c := ohlc.New("TEST", noon, 5*time.Minute, false)
		c.NewPrice(decimal.NewFromInt(100), noon)
		c.NewPrice(decimal.NewFromInt(100+move), noon)
		c.ForceClose()
		result = append(result, c)
	}
	return result
}

func newScalper() *scalper {
	s := New("TEST")
	s.OnTick(tick.New("TEST", time.Now(), decimal.NewFromInt(1000), decimal.NewFromInt(2000)))
	return s
}

func TestScalper_TradesTheFirstCandleAgainstTheTrend(t *testing.T) {
	for name, tc := range map[string]struct {
		moves []int64
		want  int
	}{
		"9 down, 1 up":        {[]int64{-1, -1, -1, -1, -1, -1, -1, -1, -1, 1}, 1},
		"9 down, 1 unchanged": {[]int64{-1, -1, -1, -1, -1, -1, -1, -1, -1, 0}, 1},
		"9 up, 1 down":        {[]int64{1, 1, 1, 1, 1, 1, 1, 1, 1, -1}, 1},
		"older candles":       {[]int64{1, 1, -1, -1, -1, -1, -1, -1, -1, -1, -1, 1}, 1},
		"first of 10 differs": {[]int64{1, -1, -1, -1, -1, -1, -1, -1, -1, 1}, 0},
		"last before differs": {[]int64{-1, -1, -1, -1, -1, -1, -1, -1, 1, 1}, 0},
		"trend continues":     {[]int64{1, 1, 1, 1, 1, 1, 1, 1, 1, 1}, 0},
		"only 9 candles":      {[]int64{-1, -1, -1, -1, -1, -1, -1, -1, 1}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			toOpen, _, _ := newScalper().OnCandle(candles(tc.moves...))
			assert.EqualInt(t, tc.want, len(toOpen))
		})
	}
}

func TestScalper_Prices(t *testing.T) {
	toOpen, _, _ := newScalper().OnCandle(candles(-1, -1, -1, -1, -1, -1, -1, -1, -1, 1))
	assert.True(t, toOpen[0].Direction == broker.BuyDirectionLong) // bought at the ask price of 2000
	assert.EqualStrings(t, "2002.4", toOpen[0].TargetPrice.String())
	assert.EqualStrings(t, "1995", toOpen[0].StopLossPrice.String())

	toOpen, _, _ = newScalper().OnCandle(candles(1, 1, 1, 1, 1, 1, 1, 1, 1, -1))
	assert.True(t, toOpen[0].Direction == broker.BuyDirectionShort) // sold at the bid price of 1000
	assert.EqualStrings(t, "998.8", toOpen[0].TargetPrice.String())
	assert.EqualStrings(t, "1002.5", toOpen[0].StopLossPrice.String())
}

func TestScalper_OnePositionAtATime(t *testing.T) {
	s := newScalper()
	s.OnPosition([]broker.Position{{}}, nil)
	toOpen, _, _ := s.OnCandle(candles(-1, -1, -1, -1, -1, -1, -1, -1, -1, 1))
	assert.EqualInt(t, 0, len(toOpen))
}
