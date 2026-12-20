package main

import (
	"go/token"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"
)

func TestWrapcheck(t *testing.T) {
	t.Parallel()

	const (
		src   = "package p\nfunc (a A) Run() error {return f()}\nfunc (b B) Run() error {return f()}\n"
		moved = "\n\n" + src
	)

	before := fstest.MapFS{"p.go": {Data: []byte(src)}}
	after := fstest.MapFS{"p.go": {Data: []byte(moved)}}
	old := issue{
		FromLinter: "wrapcheck",
		Text:       "unwrapped f",
		Pos:        token.Position{Filename: "p.go", Offset: strings.Index(src, "return")},
	}
	first := old
	first.Pos.Offset = strings.Index(moved, "return")
	second := old
	second.Pos.Offset = strings.LastIndex(moved, "return")
	different := first
	different.Text = "unwrapped g"

	problems, err := compare([]issue{old}, []issue{second, different, first, first}, before, after)
	require.NoError(t, err)
	require.Equal(t, []issue{second, different, first}, problems)
}

func TestInvalidReports(t *testing.T) {
	t.Parallel()

	_, err := readReport(fstest.MapFS{"report": {Data: []byte("{}")}}, "report")
	require.Error(t, err)

	for _, rule := range []string{"typecheck", "gocognit"} {
		_, err = compare([]issue{{FromLinter: rule}}, nil, nil, nil)
		require.Error(t, err)
	}
}
