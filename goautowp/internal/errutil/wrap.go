// Package errutil adds operation context to errors.
package errutil

import "fmt"

// Wrap preserves successful results when returning a possibly nil error.
func Wrap(err error, operation string) error {
	if err == nil {
		return nil
	}

	return fmt.Errorf("%s: %w", operation, err)
}
