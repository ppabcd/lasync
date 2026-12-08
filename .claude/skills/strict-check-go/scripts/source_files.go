package main

// Which files the check reads: every .go under the module root, minus dependencies, test data,
// generated code and the patterns listed under "exclude" in .strict-check/config.json.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const configPath = ".strict-check/config.json"

var (
	skippedDirectories = map[string]bool{
		".git": true, ".claude": true, "vendor": true, "node_modules": true, "testdata": true,
		"dist": true, "build": true,
	}
	generatedMarker = regexp.MustCompile(`(?m)^// Code generated .* DO NOT EDIT\.$`)
)

// goSourceFiles lists the files to check, relative to the root, with forward slashes.
func goSourceFiles() ([]string, error) {
	excluded, err := excludedPatterns()
	if err != nil {
		return nil, err
	}
	var paths []string
	walkErr := filepath.WalkDir(".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return directoryDecision(path, entry, err)
		}
		slashed := filepath.ToSlash(path)
		if strings.HasSuffix(path, ".go") && !matchesAny(excluded, slashed) {
			paths = append(paths, slashed)
		}
		return nil
	})
	return paths, walkErr
}

func directoryDecision(path string, entry fs.DirEntry, err error) error {
	if err != nil {
		return err
	}
	if path != "." && skippedDirectories[entry.Name()] {
		return filepath.SkipDir
	}
	return nil
}

// isGenerated follows the go tool's convention: generated code is fixed by its generator.
func isGenerated(source []byte) bool {
	return generatedMarker.Match(source)
}

func excludedPatterns() ([]*regexp.Regexp, error) {
	raw, err := os.ReadFile(configPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var config struct {
		Exclude []string `json:"exclude"`
	}
	if err := json.Unmarshal(raw, &config); err != nil {
		return nil, fmt.Errorf("%s: %w", configPath, err)
	}
	patterns := make([]*regexp.Regexp, 0, len(config.Exclude))
	for _, pattern := range config.Exclude {
		patterns = append(patterns, regexp.MustCompile(pattern))
	}
	return patterns, nil
}

func matchesAny(patterns []*regexp.Regexp, path string) bool {
	return slices.ContainsFunc(patterns, func(pattern *regexp.Regexp) bool { return pattern.MatchString(path) })
}
