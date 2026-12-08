package main

// The ledger of existing debt, .strict-check/baseline.go.json: findings per "file rule" that old
// code may keep. It is written once for a project that has none and afterwards only shrinks, so
// room freed by a fix cannot be used up again.

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

const baselinePath = ".strict-check/baseline.go.json"

func baselineExists() bool {
	_, err := os.Stat(baselinePath)
	return err == nil
}

func readBaseline() (map[string]int, error) {
	raw, err := os.ReadFile(baselinePath)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]int{}, nil
	}
	if err != nil {
		return nil, err
	}
	baseline := map[string]int{}
	return baseline, json.Unmarshal(raw, &baseline)
}

func writeBaseline(counts map[string]int) error {
	if err := os.MkdirAll(filepath.Dir(baselinePath), 0o755); err != nil {
		return err
	}
	encoded, err := json.MarshalIndent(counts, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(baselinePath, append(encoded, '\n'), 0o644)
}

// lowerBaselineTo drops each entry to today's count; none is ever raised.
func lowerBaselineTo(baseline, counts map[string]int) error {
	lowered := map[string]int{}
	for key, allowed := range baseline {
		if kept := min(allowed, counts[key]); kept > 0 {
			lowered[key] = kept
		}
	}
	return writeBaseline(lowered)
}

// keysOver lists, sorted, the keys whose count in actual is above the count in allowed.
func keysOver(actual, allowed map[string]int) []string {
	var keys []string
	for key, count := range actual {
		if count > allowed[key] {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	return keys
}
