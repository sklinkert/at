package stochrsi

import (
	"github.com/sklinkert/at/pkg/indicator"
	"github.com/sklinkert/at/pkg/ohlc"
	talib "ta-lib.github.io/go"
)

const ValueK = "StochRSI_VALUE_K"
const ValueD = "StochRSI_VALUE_D"

var core = talib.NewCore()

type StochRSI struct {
	fastKPeriod  int
	fastDPeriod  int
	inTimePeriod int
	lookback     int
	closePrices  []float64 // only until the stream is open
	stream       *talib.STOCHRSIStream
	err          error
}

func New(fastKPeriod, fastDPeriod, size int) *StochRSI {
	lookback, err := core.STOCHRSILookback(size, fastKPeriod, fastDPeriod, talib.MATypeSMA)
	return &StochRSI{
		fastKPeriod:  fastKPeriod,
		fastDPeriod:  fastDPeriod,
		inTimePeriod: size,
		lookback:     lookback,
		err:          err,
	}
}

func (v *StochRSI) Insert(o *ohlc.OHLC) {
	if !o.Closed() || v.err != nil {
		return
	}

	closePrice, _ := o.Close.Float64()
	if v.stream != nil {
		_, _, v.err = v.stream.Update(closePrice)
		return
	}

	v.closePrices = append(v.closePrices, closePrice)
	if len(v.closePrices) > v.lookback {
		v.stream, _, _, v.err = core.STOCHRSIOpen(v.closePrices, v.inTimePeriod, v.fastKPeriod, v.fastDPeriod, talib.MATypeSMA)
		v.closePrices = nil
	}
}

func (v *StochRSI) Value() (map[string]float64, error) {
	if v.err != nil {
		return nil, v.err
	}
	if v.stream == nil {
		return nil, indicator.ErrNotEnoughData
	}
	k, d := v.stream.Value()
	return map[string]float64{ValueK: k, ValueD: d}, nil
}

func (v *StochRSI) ValueResultKeys() []string {
	return []string{ValueK, ValueD}
}
