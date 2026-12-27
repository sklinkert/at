package storage

import (
	"context"
	"iter"
	"time"

	"github.com/sklinkert/at/internal/trader"
	"github.com/sklinkert/at/pkg/tick"
	"gorm.io/gorm"
)

var _ trader.TickRepository = (*TickRepository)(nil)

type TickRepository struct {
	db       *gorm.DB
	pageSize int
}

func NewTickRepository(db *gorm.DB) *TickRepository {
	return &TickRepository{db: db, pageSize: 10_000}
}

func (r *TickRepository) Create(ctx context.Context, ticks []tick.Tick) error {
	rows := make([]tick.Tick, len(ticks))
	for i, t := range ticks {
		t.Datetime = t.Datetime.UTC()
		rows[i] = t
	}
	return r.db.WithContext(ctx).Create(&rows).Error
}

// Find returns the ticks in the order they were stored. It stops after an error.
func (r *TickRepository) Find(ctx context.Context, instrument string, from, to time.Time) iter.Seq2[tick.Tick, error] {
	return func(yield func(tick.Tick, error) bool) {
		var lastID uint
		for {
			var page []tick.Tick
			err := r.db.WithContext(ctx).
				Where("instrument = ? AND datetime BETWEEN ? AND ? AND id > ?", instrument, from.UTC(), to.UTC(), lastID).
				Order("id").
				Limit(r.pageSize).
				Find(&page).Error
			if err != nil {
				yield(tick.Tick{}, err)
				return
			}
			for _, row := range page {
				if !yield(tick.New(row.Instrument, row.Datetime.UTC(), row.Bid, row.Ask), nil) {
					return
				}
			}
			if len(page) < r.pageSize {
				return
			}
			lastID = page[len(page)-1].ID
		}
	}
}
