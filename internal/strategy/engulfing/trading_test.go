package engulfing

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/ohlc"
)

const long, short = broker.BuyDirectionLong, broker.BuyDirectionShort

func warmedUp(average float64) *Engulfing {
	s := New("test", time.Hour)
	for i := 0; i < smaCandles; i++ {
		s.OnWarmUpCandle(generateCandle(average, average))
	}
	return s
}

func onCandles(s *Engulfing, first, second *ohlc.OHLC) ([]broker.Order, []broker.Position) {
	s.pattern.Insert(first)
	toOpen, _, toClose := s.OnCandle([]*ohlc.OHLC{first, second})
	return toOpen, toClose
}

func TestEngulfing_ChecksTheAverage(t *testing.T) {
	for name, tc := range map[string]struct {
		average       float64
		first, second *ohlc.OHLC
		wantOrders    int
	}{
		"long above the average":  {90, generateCandle(102, 103), generateCandle(104, 101), 1},
		"long below the average":  {110, generateCandle(102, 103), generateCandle(104, 101), 0},
		"short below the average": {110, generateCandle(99, 98), generateCandle(97, 100), 1},
		"short above the average": {90, generateCandle(99, 98), generateCandle(97, 100), 0},
	} {
		t.Run(name, func(t *testing.T) {
			toOpen, _ := onCandles(warmedUp(tc.average), tc.first, tc.second)
			assert.EqualInt(t, tc.wantOrders, len(toOpen))
		})
	}
}

func TestEngulfing_Prices(t *testing.T) {
	toOpen, _ := onCandles(warmedUp(110), generateCandle(99, 98), generateCandle(97, 100))
	assert.EqualStrings(t, "90", toOpen[0].TargetPrice.String())
	assert.EqualStrings(t, "110", toOpen[0].StopLossPrice.String())
}

func TestEngulfing_Exit(t *testing.T) {
	for name, tc := range map[string]struct {
		direction     broker.BuyDirection
		first, second float64
		wantClose     int
	}{
		"long, higher close":  {long, 100, 101, 1},
		"long, same close":    {long, 100, 100, 0},
		"long, lower close":   {long, 100, 99, 0},
		"short, lower close":  {short, 100, 99, 1},
		"short, same close":   {short, 100, 100, 0},
		"short, higher close": {short, 100, 101, 0},
	} {
		t.Run(name, func(t *testing.T) {
			s := warmedUp(100)
			s.OnPosition([]broker.Position{{BuyDirection: tc.direction}}, nil)
			toOpen, toClose := onCandles(s, generateCandle(tc.first, tc.first), generateCandle(tc.second, tc.second))
			assert.EqualInt(t, tc.wantClose, len(toClose))
			assert.EqualInt(t, 0, len(toOpen))
		})
	}
}

func TestEngulfing_NeedsTwoCandlesAndWarmUp(t *testing.T) {
	toOpen, _, _ := warmedUp(90).OnCandle([]*ohlc.OHLC{generateCandle(104, 101)})
	assert.EqualInt(t, 0, len(toOpen))
	toOpen, _ = onCandles(New("test", time.Hour), generateCandle(102, 103), generateCandle(104, 101))
	assert.EqualInt(t, 0, len(toOpen))
}

func TestEngulfing_NoTradingOnWeekends(t *testing.T) {
	defer func(local *time.Location) { time.Local = local }(time.Local)

	for day, wantOrders := range map[int]int{8: 1, 9: 0, 10: 0, 11: 1} { // friday to monday
		for _, hours := range []int{-13, 0, 13} { // the time zone of the computer must not matter
			time.Local = time.FixedZone("local", hours*60*60)
			at := time.Date(2021, 1, day, 12, 0, 0, 0, time.UTC)
			second := ohlc.New("test", at, time.Hour, false)
			second.NewPrice(decimal.NewFromInt(104), at)
			second.NewPrice(decimal.NewFromInt(101), at)
			second.ForceClose()

			toOpen, _ := onCandles(warmedUp(90), generateCandle(102, 103), second)
			if len(toOpen) != wantOrders {
				t.Errorf("January %d, UTC%+d: want %d orders, got %d", day, hours, wantOrders, len(toOpen))
			}
		}
	}
}
