package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCheckFile(t *testing.T) {
	t.Parallel()

	enabled := map[string]bool{"gosec": true, "errcheck": true, "nolintlint": true}
	src := []byte(`package example
const message = "// #nosec G107"
const example = "//nolint:disabled"
//nolint:gosec,errcheck // A documented exception.
func exampleFunc() {
	foo() // #nosec G107
	/* #nosec */
	//gosec:disable G304
	//nolint:errcheck,disabled
	//nolint:nolintlint
}
`)

	require.Equal(t, []string{
		"example.go:6: use //nolint:gosec with a reason",
		"example.go:7: use //nolint:gosec with a reason",
		"example.go:8: use //nolint:gosec with a reason",
		"example.go:9: cannot suppress disabled",
		"example.go:10: cannot suppress nolintlint",
	}, checkFile("example.go", src, enabled))
}
