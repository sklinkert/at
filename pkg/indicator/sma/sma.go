package sma

import (
	"github.com/sklinkert/at/pkg/indicator"
	"github.com/sklinkert/at/pkg/ohlc"
	talib "ta-lib.github.io/go"
)

const Value = "SMA_VALUE"

var core = talib.NewCore()

type SMA struct {
	size        int
	lookback    int
	closePrices []float64 // only until the stream is open
	stream      *talib.SMAStream
	err         error
}

func New(size int) *SMA {
	lookback, err := core.SMALookback(size)
	return &SMA{
		size:     size,
		lookback: lookback,
		err:      err,
	}
}

func (v *SMA) Insert(o *ohlc.OHLC) {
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
		v.stream, _, v.err = core.SMAOpen(v.closePrices, v.size)
		v.closePrices = nil
	}
}

func (v *SMA) Value() (map[string]float64, error) {
	if v.err != nil {
		return nil, v.err
	}
	if v.stream == nil {
		return nil, indicator.ErrNotEnoughData
	}
	return map[string]float64{Value: v.stream.Value()}, nil
}

func (v *SMA) ValueResultKeys() []string {
	return []string{Value}
}
