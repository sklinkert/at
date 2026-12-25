package stoch

import (
	"github.com/sklinkert/at/pkg/indicator"
	"github.com/sklinkert/at/pkg/ohlc"
	talib "ta-lib.github.io/go"
)

const ValueK = "Stoch_VALUE_K"
const ValueD = "Stoch_VALUE_D"

var core = talib.NewCore()

type Stoch struct {
	fastKPeriod int
	fastDPeriod int
	lookback    int
	highPrices  []float64 // the prices are kept only until the stream is open
	lowPrices   []float64
	closePrices []float64
	stream      *talib.STOCHFStream
	err         error
}

func New(fastKPeriod, fastDPeriod int) *Stoch {
	lookback, err := core.STOCHFLookback(fastKPeriod, fastDPeriod, talib.MATypeSMA)
	return &Stoch{
		fastKPeriod: fastKPeriod,
		fastDPeriod: fastDPeriod,
		lookback:    lookback,
		err:         err,
	}
}

func (v *Stoch) Insert(o *ohlc.OHLC) {
	if !o.Closed() || v.err != nil {
		return
	}

	highPrice, _ := o.High.Float64()
	lowPrice, _ := o.Low.Float64()
	closePrice, _ := o.Close.Float64()
	if v.stream != nil {
		_, _, v.err = v.stream.Update(highPrice, lowPrice, closePrice)
		return
	}

	v.highPrices = append(v.highPrices, highPrice)
	v.lowPrices = append(v.lowPrices, lowPrice)
	v.closePrices = append(v.closePrices, closePrice)
	if len(v.closePrices) > v.lookback {
		v.stream, _, _, v.err = core.STOCHFOpen(v.highPrices, v.lowPrices, v.closePrices, v.fastKPeriod, v.fastDPeriod, talib.MATypeSMA)
		v.highPrices, v.lowPrices, v.closePrices = nil, nil, nil
	}
}

func (v *Stoch) Value() (map[string]float64, error) {
	if v.err != nil {
		return nil, v.err
	}
	if v.stream == nil {
		return nil, indicator.ErrNotEnoughData
	}
	k, d := v.stream.Value()
	return map[string]float64{ValueK: k, ValueD: d}, nil
}

func (v *Stoch) ValueResultKeys() []string {
	return []string{ValueK, ValueD}
}
