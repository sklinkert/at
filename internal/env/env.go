// Package env reads settings from environment variables.
package env

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/shopspring/decimal"
)

// Reader collects all problems, so that Err reports them at once.
type Reader struct {
	errs []error
}

// Err returns every missing or invalid setting, or nil.
func (r *Reader) Err() error {
	return errors.Join(r.errs...)
}

func (r *Reader) String(key, fallback string) string {
	if value, ok := os.LookupEnv(key); ok {
		return value
	}
	return fallback
}

func (r *Reader) RequiredString(key string) string {
	value := os.Getenv(key)
	if value == "" {
		r.errs = append(r.errs, fmt.Errorf("%s is not set", key))
	}
	return value
}

func (r *Reader) Int(key string, fallback int) int {
	return parse(r, key, fallback, strconv.Atoi)
}

// Amount reads a decimal number that is not negative.
func (r *Reader) Amount(key string, fallback decimal.Decimal) decimal.Decimal {
	return parse(r, key, fallback, func(value string) (decimal.Decimal, error) {
		amount, err := decimal.NewFromString(value)
		if err == nil && amount.IsNegative() {
			err = errors.New("must not be negative")
		}
		return amount, err
	})
}

func (r *Reader) Bool(key string) bool {
	return parse(r, key, false, strconv.ParseBool)
}

// List reads values separated by commas.
func (r *Reader) List(key string) []string {
	value := os.Getenv(key)
	if value == "" {
		return nil
	}
	return strings.Split(value, ",")
}

func (r *Reader) RequiredList(key string) []string {
	r.RequiredString(key)
	return r.List(key)
}

func parse[T any](r *Reader, key string, fallback T, parser func(string) (T, error)) T {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	parsed, err := parser(value)
	if err != nil {
		r.errs = append(r.errs, fmt.Errorf("%s is invalid: %q", key, value))
		return fallback
	}
	return parsed
}
