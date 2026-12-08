package main

// A finding is silenced only by a comment that names its rule and gives a reason, on the reported
// line or the line above it: `// strict-rules: ignore KR002 <why>`.

import (
	"regexp"
	"slices"
)

var suppression = regexp.MustCompile(`strict-rules: ignore (KR\d{3})[ \t]+\S`)

func withoutSilenced(findings []finding, lines []string) []finding {
	return slices.DeleteFunc(findings, func(found finding) bool { return isSilenced(found, lines) })
}

func isSilenced(found finding, lines []string) bool {
	nearby := lines[max(found.line-2, 0):min(found.line, len(lines))]
	return slices.ContainsFunc(nearby, func(text string) bool { return silences(text, found.rule) })
}

func silences(text, rule string) bool {
	return slices.ContainsFunc(suppression.FindAllStringSubmatch(text, -1), func(match []string) bool {
		return match[1] == rule
	})
}
