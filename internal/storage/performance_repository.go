package storage

import (
	"context"
	"errors"
	"fmt"

	"github.com/sklinkert/at/internal/trader"
	"gorm.io/gorm"
)

var _ trader.PerformanceRepository = (*PerformanceRepository)(nil)

type PerformanceRepository struct {
	db *gorm.DB
}

func NewPerformanceRepository(db *gorm.DB) *PerformanceRepository {
	return &PerformanceRepository{db: db}
}

// Create keeps the record and the remaining positions if a single position cannot be stored.
func (r *PerformanceRepository) Create(ctx context.Context, record *trader.PerformanceRecord) error {
	db := r.db.WithContext(ctx)
	if err := db.Create(record).Error; err != nil {
		return fmt.Errorf("cannot store performance record: %w", err)
	}

	var errs []error
	for _, position := range record.ClosedPositions {
		position.PerformanceRecordID = record.ID
		if err := db.Create(&position).Error; err != nil {
			errs = append(errs, fmt.Errorf("cannot store closed position %s: %w", position.Reference, err))
		}
	}
	return errors.Join(errs...)
}
