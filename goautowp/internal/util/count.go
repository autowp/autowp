package util

import (
	"errors"
	"math"
)

var ErrCountOutOfRange = errors.New("count is outside the non-negative int32 range")

// Count32 checks totals before exposing them through int32 API fields.
func Count32(value int64) (int32, error) {
	if value < 0 || value > math.MaxInt32 {
		return 0, ErrCountOutOfRange
	}

	return int32(value), nil
}

// CountResult32 adapts a repository count without losing its query error.
func CountResult32(value int, err error) (int32, error) {
	if err != nil {
		return 0, err
	}

	return Count32(int64(value))
}
