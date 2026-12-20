// Command check-new-lint compares two complete golangci-lint JSON reports.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
)

const wrapcheck = "wrapcheck"

var errDiagnostic = errors.New("unexpected diagnostic")

type issue struct {
	FromLinter string         `json:"FromLinter"`
	Text       string         `json:"Text"`
	Pos        token.Position `json:"Pos"`
}

type key struct {
	rule, file, function, detail string
}

type sources struct {
	root  fs.FS
	files map[string]*ast.File
}

// Parse each file in its own file set so offsets are relative to that file.
func (s sources) function(pos token.Position) (string, error) {
	file := s.files[pos.Filename]
	if file == nil {
		data, err := fs.ReadFile(s.root, pos.Filename)
		if err != nil {
			return "", fmt.Errorf("read source: %w", err)
		}

		file, err = parser.ParseFile(token.NewFileSet(), pos.Filename, data, parser.SkipObjectResolution)
		if err != nil {
			return "", fmt.Errorf("parse source: %w", err)
		}

		s.files[pos.Filename] = file
	}

	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || token.Pos(pos.Offset+1) < fn.Pos() || token.Pos(pos.Offset+1) >= fn.End() {
			continue
		}

		if fn.Recv != nil {
			return types.ExprString(fn.Recv.List[0].Type) + "." + fn.Name.Name, nil
		}

		return fn.Name.Name, nil
	}
	// A function literal in a package-level initializer has no enclosing declaration.
	return "", nil
}

var complexity = regexp.MustCompile(`^(?:cognitive|cyclomatic) complexity ([0-9]+) of func (.+) is high`)

func (s sources) identify(i issue) (key, int, error) {
	k := key{rule: i.FromLinter, file: i.Pos.Filename}
	switch i.FromLinter {
	case wrapcheck:
		name, err := s.function(i.Pos)
		k.function = name
		k.detail = i.Text

		return k, 1, err
	case "gocognit", "gocyclo":
		match := complexity.FindStringSubmatch(i.Text)
		if match == nil {
			return k, 0, fmt.Errorf("%w: %s", errDiagnostic, i.Text)
		}

		score, err := strconv.Atoi(match[1])
		if err != nil {
			return k, 0, fmt.Errorf("parse complexity: %w", err)
		}

		k.function = match[2]

		return k, score, nil
	default:
		return k, 0, fmt.Errorf("%w: %s: %s", errDiagnostic, i.FromLinter, i.Text)
	}
}

func readReport(dir fs.FS, name string) ([]issue, error) {
	data, err := fs.ReadFile(dir, name)
	if err != nil {
		return nil, fmt.Errorf("read report: %w", err)
	}

	var report struct {
		Issues json.RawMessage `json:"Issues"`
	}
	if err = json.Unmarshal(data, &report); err != nil {
		return nil, fmt.Errorf("decode report: %w", err)
	}

	var issues []issue
	if err = json.Unmarshal(report.Issues, &issues); err != nil {
		return nil, fmt.Errorf("decode issues: %w", err)
	}

	return issues, nil
}

func compare(base, current []issue, oldRoot, newRoot fs.FS) ([]issue, error) {
	limits := make(map[key]int)

	old := sources{oldRoot, make(map[string]*ast.File)}
	for _, i := range base {
		k, value, err := old.identify(i)
		if err != nil {
			return nil, fmt.Errorf("base %s: %w", i.Pos, err)
		}

		if k.rule == wrapcheck {
			limits[k] += value
		} else {
			limits[k] = max(value, limits[k])
		}
	}

	var problems []issue

	now := sources{newRoot, make(map[string]*ast.File)}
	for _, i := range current {
		k, value, err := now.identify(i)
		if err != nil {
			return nil, fmt.Errorf("current %s: %w", i.Pos, err)
		}

		if value > limits[k] {
			problems = append(problems, i)
		} else if k.rule == wrapcheck {
			limits[k]--
		}
	}

	return problems, nil
}

func main() {
	log.SetFlags(0)

	if len(os.Args) != 2 {
		log.Fatal("usage: check-new-lint REPORT_DIRECTORY")
	}

	dir := os.DirFS(os.Args[1])

	base, err := readReport(dir, "base.json")
	if err != nil {
		log.Fatal("base: ", err)
	}

	current, err := readReport(dir, "current.json")
	if err != nil {
		log.Fatal("current: ", err)
	}

	problems, err := compare(base, current, os.DirFS(filepath.Join(os.Args[1], "goautowp")), os.DirFS("."))
	if err != nil {
		log.Fatal(err)
	}

	for _, i := range problems {
		log.Printf("%s: %s (%s)", i.Pos, i.Text, i.FromLinter)
	}

	log.Printf("Go lint: %d base, %d current, %d new or worse", len(base), len(current), len(problems))

	if len(problems) > 0 {
		os.Exit(1)
	}
}
