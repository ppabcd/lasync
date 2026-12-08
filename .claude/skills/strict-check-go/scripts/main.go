// Command strictcheck is the strict check for Go: KR001-KR005 with a shrink-only baseline.
//
// Run from the module root. The files are listed so the go tool never needs this directory's import
// path, which starts with a dot:
//
//	go run .claude/skills/strict-check-go/scripts/*.go
//	go run .claude/skills/strict-check-go/scripts/*.go --init-baseline | --update-baseline
//
// Zero findings over the baseline is the gate.
package main

import (
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"slices"
	"strings"
)

type located struct {
	path string
	finding
}

func main() {
	findings, err := findingsInProject()
	if err != nil {
		os.Exit(failWith(err))
	}
	counts := map[string]int{}
	for _, found := range findings {
		counts[found.path+" "+found.rule]++
	}
	switch {
	case slices.Contains(os.Args[1:], "--init-baseline"):
		os.Exit(initBaseline(counts))
	case slices.Contains(os.Args[1:], "--update-baseline"):
		os.Exit(lowerBaseline(counts))
	}
	os.Exit(reportAgainstBaseline(findings, counts))
}

func findingsInProject() ([]located, error) {
	paths, err := goSourceFiles()
	if err != nil {
		return nil, err
	}
	var all []located
	for _, path := range paths {
		inFile, err := findingsInFile(path)
		if err != nil {
			return nil, err
		}
		for _, found := range inFile {
			all = append(all, located{path: path, finding: found})
		}
	}
	return all, nil
}

func findingsInFile(path string) ([]finding, error) {
	source, err := os.ReadFile(path)
	if err != nil || isGenerated(source) {
		return nil, err
	}
	files := token.NewFileSet()
	parsed, err := parser.ParseFile(files, path, source, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	found := append(analyseFile(files, parsed, lineCount(source)), nameOfFile(path)...)
	return withoutSilenced(found, strings.Split(string(source), "\n")), nil
}

// lineCount matches what an editor shows: a trailing newline does not open another line.
func lineCount(source []byte) int {
	return strings.Count(strings.TrimSuffix(string(source), "\n"), "\n") + 1
}

// initBaseline lets only a project without a baseline record its existing debt in one go.
func initBaseline(counts map[string]int) int {
	if baselineExists() {
		fmt.Printf("strict-check: %s exists; it only shrinks (--update-baseline)\n", baselinePath)
		return 1
	}
	if err := writeBaseline(counts); err != nil {
		return failWith(err)
	}
	total := 0
	for _, count := range counts {
		total += count
	}
	fmt.Printf("strict-check: baseline records %d existing finding(s)\n", total)
	return 0
}

func lowerBaseline(counts map[string]int) int {
	baseline, err := readBaseline()
	if err == nil {
		err = lowerBaselineTo(baseline, counts)
	}
	if err != nil {
		return failWith(err)
	}
	over := keysOver(counts, baseline)
	for _, key := range over {
		fmt.Printf("NEW  %s: fix it; the baseline is never raised\n", key)
	}
	fmt.Printf("strict-check: baseline lowered, %d entry(ies) still over\n", len(over))
	return min(len(over), 1)
}

func reportAgainstBaseline(findings []located, counts map[string]int) int {
	baseline, err := readBaseline()
	if err != nil {
		return failWith(err)
	}
	over, stale := keysOver(counts, baseline), keysOver(baseline, counts)
	for _, found := range findings {
		fmt.Printf("%s:%d  %s  %s\n", found.path, found.line, found.rule, found.message)
	}
	for _, key := range over {
		fmt.Printf("NEW    %s: more findings than the baseline allows\n", key)
	}
	for _, key := range stale {
		fmt.Printf("FIXED  %s: lower the baseline with --update-baseline\n", key)
	}
	fmt.Printf("strict-check (go): %d finding(s), %d over the baseline, %d to lower\n", len(findings), len(over), len(stale))
	return min(len(over)+len(stale), 1)
}

func failWith(err error) int {
	fmt.Fprintln(os.Stderr, "strict-check:", err)
	return 2
}
