package atr

import (
	"github.com/sklinkert/at/pkg/indicator"
	"github.com/sklinkert/at/pkg/ohlc"
	talib "ta-lib.github.io/go"
)

const Value = "ATR_VALUE"

var core = talib.NewCore()

type ATR struct {
	size        int
	lookback    int
	highPrices  []float64 // the prices are kept only until the stream is open
	lowPrices   []float64
	closePrices []float64
	stream      *talib.ATRStream
	err         error
}

// New creates a new instance.
// size is usually 14
func New(size int) *ATR {
	lookback, err := core.ATRLookback(size)
	return &ATR{
		size:     size,
		lookback: lookback,
		err:      err,
	}
}

func (v *ATR) Insert(o *ohlc.OHLC) {
	if !o.Closed() || v.err != nil {
		return
	}

	highPrice, _ := o.High.Float64()
	lowPrice, _ := o.Low.Float64()
	closePrice, _ := o.Close.Float64()
	if v.stream != nil {
		_, v.err = v.stream.Update(highPrice, lowPrice, closePrice)
		return
	}

	v.highPrices = append(v.highPrices, highPrice)
	v.lowPrices = append(v.lowPrices, lowPrice)
	v.closePrices = append(v.closePrices, closePrice)
	if len(v.closePrices) > v.lookback {
		v.stream, _, v.err = core.ATROpen(v.highPrices, v.lowPrices, v.closePrices, v.size)
		v.highPrices, v.lowPrices, v.closePrices = nil, nil, nil
	}
}

func (v *ATR) Value() (map[string]float64, error) {
	if v.err != nil {
		return nil, v.err
	}
	if v.stream == nil {
		return nil, indicator.ErrNotEnoughData
	}
	return map[string]float64{Value: v.stream.Value()}, nil
}

func (v *ATR) ValueResultKeys() []string {
	return []string{Value}
}
