package main

import (
	"go/token"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"
)

func TestComplexity(t *testing.T) {
	t.Parallel()

	cognitive := issue{FromLinter: "gocognit", Text: "cognitive complexity 35 of func `Run` is high (> 30)"}
	cyclomatic := issue{FromLinter: "gocyclo", Text: "cyclomatic complexity 32 of func `Run` is high (> 30)"}
	higher := cyclomatic
	higher.Text = "cyclomatic complexity 33 of func `Run` is high (> 30)"
	lower := cognitive
	lower.Text = "cognitive complexity 31 of func `Run` is high (> 30)"
	added := lower
	added.Text = "cognitive complexity 31 of func `Start` is high (> 30)"

	problems, err := compare([]issue{cognitive, cyclomatic}, []issue{lower, higher, added}, nil, nil)
	require.NoError(t, err)
	require.Equal(t, []issue{higher, added}, problems)
}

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
