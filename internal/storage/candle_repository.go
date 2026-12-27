package storage

import (
	"context"
	"slices"
	"time"

	"github.com/sklinkert/at/internal/trader"
	"github.com/sklinkert/at/pkg/ohlc"
	"gorm.io/gorm"
)

var _ trader.CandleRepository = (*CandleRepository)(nil)

type CandleRepository struct {
	db     *gorm.DB
	before time.Time
}

func NewCandleRepository(db *gorm.DB) *CandleRepository {
	return &CandleRepository{db: db}
}

// Before returns a repository that finds only candles that had ended at the given time.
func (r *CandleRepository) Before(t time.Time) *CandleRepository {
	return &CandleRepository{db: r.db, before: t.UTC()}
}

func (r *CandleRepository) Create(ctx context.Context, candle ohlc.OHLC) error {
	candle.Start = candle.Start.UTC()
	candle.End = candle.End.UTC()
	return r.db.WithContext(ctx).Create(&candle).Error
}

func (r *CandleRepository) FindLatest(ctx context.Context, instrument string, duration time.Duration, limit int) ([]ohlc.OHLC, error) {
	var candles []ohlc.OHLC
	query := r.db.WithContext(ctx).Where("instrument = ? AND duration = ?", instrument, duration)
	if !r.before.IsZero() {
		query = query.Where("\"end\" <= ?", r.before)
	}
	err := query.
		Order("\"end\" DESC").
		Limit(limit).
		Find(&candles).Error
	if err != nil {
		return nil, err
	}
	for i := range candles { // PostgreSQL returns local times
		candles[i].Start = candles[i].Start.UTC()
		candles[i].End = candles[i].End.UTC()
	}
	slices.Reverse(candles)
	return candles, nil
}
