package main

import (
	"path/filepath"
	"testing"

	"github.com/sklinkert/at/pkg/broker"
)

func TestBacktest(t *testing.T) {
	file, err := filepath.Abs(priceFile)
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir()) // the backtest writes its result file into the working directory
	tr := newBacktest(file)
	if err := tr.Start(); err != nil {
		t.Fatal(err)
	}

	positions, err := tr.GetClosedPositions()
	if err != nil || len(positions) == 0 {
		t.Fatalf("got %d positions, %v", len(positions), err)
	}
	for _, position := range positions {
		if position.BuyDirection != broker.BuyDirectionLong || position.TargetPrice.LessThan(position.StopLossPrice) {
			t.Errorf("unexpected position: %+v", position)
		}
	}
}
