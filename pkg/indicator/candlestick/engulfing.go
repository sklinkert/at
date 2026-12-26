package candlestick

import (
	"github.com/sklinkert/at/pkg/indicator"
	"github.com/sklinkert/at/pkg/ohlc"
	talib "ta-lib.github.io/go"
)

// EngulfingValue is 100 when the body of the last candle engulfs the body of an
// opposite one before it and closes up (bullish), -100 when it closes down
// (bearish), and 0 without the pattern. It is 80 or -80 when the two bodies share
// one end.
const EngulfingValue = "ENGULFING_VALUE"

var core = talib.NewCore()

type Engulfing struct {
	lookback    int
	openPrices  []float64 // the prices are kept only until the stream is open
	highPrices  []float64
	lowPrices   []float64
	closePrices []float64
	stream      *talib.CDLENGULFINGStream
	err         error
}

// NewEngulfing creates a new instance.
func NewEngulfing() *Engulfing {
	lookback, err := core.CDLENGULFINGLookback()
	return &Engulfing{
		lookback: lookback,
		err:      err,
	}
}

func (v *Engulfing) Insert(o *ohlc.OHLC) {
	if !o.Closed() || v.err != nil {
		return
	}

	openPrice, _ := o.Open.Float64()
	highPrice, _ := o.High.Float64()
	lowPrice, _ := o.Low.Float64()
	closePrice, _ := o.Close.Float64()
	if v.stream != nil {
		_, v.err = v.stream.Update(openPrice, highPrice, lowPrice, closePrice)
		return
	}

	v.openPrices = append(v.openPrices, openPrice)
	v.highPrices = append(v.highPrices, highPrice)
	v.lowPrices = append(v.lowPrices, lowPrice)
	v.closePrices = append(v.closePrices, closePrice)
	if len(v.closePrices) > v.lookback {
		v.stream, _, v.err = core.CDLENGULFINGOpen(v.openPrices, v.highPrices, v.lowPrices, v.closePrices)
		v.openPrices, v.highPrices, v.lowPrices, v.closePrices = nil, nil, nil, nil
	}
}

func (v *Engulfing) Value() (map[string]float64, error) {
	if v.err != nil {
		return nil, v.err
	}
	if v.stream == nil {
		return nil, indicator.ErrNotEnoughData
	}
	return map[string]float64{EngulfingValue: float64(v.stream.Value())}, nil
}

func (v *Engulfing) ValueResultKeys() []string {
	return []string{EngulfingValue}
}
