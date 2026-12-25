package rsi

import (
	"github.com/sklinkert/at/pkg/indicator"
	"github.com/sklinkert/at/pkg/ohlc"
	talib "ta-lib.github.io/go"
)

const Value = "RSI_VALUE"

var core = talib.NewCore()

type RSI struct {
	size        int
	lookback    int
	closePrices []float64 // only until the stream is open
	stream      *talib.RSIStream
	err         error
}

// New creates a new instance.
// size is usually 14
func New(size int) *RSI {
	lookback, err := core.RSILookback(size)
	return &RSI{
		size:     size,
		lookback: lookback,
		err:      err,
	}
}

// Insert feeds a closed candle. Wilder's averages run from the first candle on, so feed
// more than size+1 candles for a value that no longer depends on where the data starts.
func (v *RSI) Insert(o *ohlc.OHLC) {
	if !o.Closed() || v.err != nil {
		return
	}

	closePrice, _ := o.Close.Float64()
	if v.stream != nil {
		_, v.err = v.stream.Update(closePrice)
		return
	}

	v.closePrices = append(v.closePrices, closePrice)
	if len(v.closePrices) > v.lookback {
		v.stream, _, v.err = core.RSIOpen(v.closePrices, v.size)
		v.closePrices = nil
	}
}

func (v *RSI) Value() (map[string]float64, error) {
	if v.err != nil {
		return nil, v.err
	}
	if v.stream == nil {
		return nil, indicator.ErrNotEnoughData
	}
	return map[string]float64{Value: v.stream.Value()}, nil
}

func (v *RSI) ValueResultKeys() []string {
	return []string{Value}
}
