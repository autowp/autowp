// Command check-nolint checks Go comments against the enabled golangci-lint rules.
package main

import (
	"fmt"
	"go/scanner"
	"go/token"
	"io/fs"
	"log"
	"os"
	"regexp"
	"strings"
)

var (
	nolint         = regexp.MustCompile(`^//[ \t]*nolint:[ \t]*([a-zA-Z0-9_,-]+)`)
	gosecDirective = regexp.MustCompile(`#nosec\b|gosec:disable\b`)
)

func checkFile(name string, src []byte, enabled map[string]bool) []string {
	var (
		lexer    scanner.Scanner
		problems []string
	)

	file := token.NewFileSet().AddFile(name, -1, len(src))
	lexer.Init(file, src, nil, scanner.ScanComments)

	for {
		pos, kind, text := lexer.Scan()
		if kind == token.EOF {
			return problems
		}

		if kind != token.COMMENT {
			continue
		}

		if gosecDirective.MatchString(text) {
			problems = append(problems, fmt.Sprintf("%s:%d: use //nolint:gosec with a reason", name, file.Line(pos)))
		}

		problems = append(problems, checkSuppressedRules(name, file.Line(pos), text, enabled)...)
	}
}

func checkSuppressedRules(name string, line int, text string, enabled map[string]bool) []string {
	match := nolint.FindStringSubmatch(text)
	if match == nil {
		return nil
	}

	var problems []string

	for rule := range strings.SplitSeq(match[1], ",") {
		if rule == "nolintlint" || !enabled[rule] {
			problems = append(problems, fmt.Sprintf("%s:%d: cannot suppress %s", name, line, rule))
		}
	}

	return problems
}

func main() {
	log.SetFlags(0)

	if len(os.Args) <= 2 {
		log.Fatal("usage: check-nolint <enabled rules> <go files...>")
	}

	enabled := make(map[string]bool)
	for rule := range strings.FieldsSeq(os.Args[1]) {
		enabled[rule] = true
	}

	root := os.DirFS(".")
	failed := false

	for _, name := range os.Args[2:] {
		src, err := fs.ReadFile(root, name)
		if err != nil {
			log.Fatal(err)
		}

		for _, problem := range checkFile(name, src, enabled) {
			failed = true

			log.Print(strings.ReplaceAll(strings.ReplaceAll(problem, "\r", "\\r"), "\n", "\\n"))
		}
	}

	if failed {
		os.Exit(1)
	}
}
