package main

// KR004 of the standard (strict-code-rules): a name says what something is for, never how
// it works. Applies to functions, types and file names; a file split to get under 300 lines is
// named after the behaviour it holds, never core_1, part2 or utils.

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

var (
	mechanicVerbs = map[string]bool{"process": true, "execute": true, "run": true, "handle": true, "do": true, "perform": true}
	emptyNouns    = map[string]bool{
		"data": true, "info": true, "stuff": true, "misc": true, "temp": true, "tmp": true,
		"obj": true, "helper": true, "helpers": true, "util": true, "utils": true, "manager": true,
	}
	// pieceNouns only say a file is a piece of something bigger.
	pieceNouns = map[string]bool{
		"core": true, "common": true, "shared": true, "part": true, "split": true, "chunk": true,
		"piece": true, "section": true,
	}
	wordBoundary   = regexp.MustCompile(`[^A-Za-z0-9]+|([a-z0-9])([A-Z])`)
	numberedSuffix = regexp.MustCompile(`[_\-.]\d+$`)
	// Test entry points describe a scenario; the go tool fixes their prefixes.
	exemptNamePrefixes = []string{"Test", "Benchmark", "Fuzz", "Example"}
)

type namedAt struct {
	name string
	line int
}

func namesOfFunction(named namedAt) []finding {
	for _, prefix := range exemptNamePrefixes {
		if strings.HasPrefix(named.name, prefix) {
			return nil
		}
	}
	words := splitWords(named.name)
	generic := emptyNounsIn(words)
	if len(words) > 0 && mechanicVerbs[words[0]] {
		generic = append(generic, words[0])
	}
	return mechanicsFinding(named, generic)
}

// namesOfType leaves a leading verb alone: a type RunRecord names a pipeline run.
func namesOfType(named namedAt) []finding {
	return mechanicsFinding(named, emptyNounsIn(splitWords(named.name)))
}

func nameOfFile(filePath string) []finding {
	stem := strings.TrimSuffix(strings.TrimSuffix(path.Base(filePath), ".go"), "_test")
	words := splitWords(stem)
	meaningful := 0
	for _, word := range words {
		if !emptyNouns[word] && !pieceNouns[word] && strings.Trim(word, "0123456789") != "" {
			meaningful++
		}
	}
	if !numberedSuffix.MatchString(stem) && (meaningful > 0 || len(words) == 0) {
		return nil
	}
	message := fmt.Sprintf("file %s: name the behaviour it holds, not a piece number or a generic noun", stem)
	return []finding{{line: 1, rule: "KR004", message: message}}
}

// splitWords turns run_tool, runTool and RunTool all into run, tool.
func splitWords(name string) []string {
	return strings.Fields(strings.ToLower(wordBoundary.ReplaceAllString(name, "$1 $2")))
}

func emptyNounsIn(words []string) []string {
	var found []string
	for _, word := range words {
		if emptyNouns[word] {
			found = append(found, word)
		}
	}
	return found
}

func mechanicsFinding(named namedAt, generic []string) []finding {
	if len(generic) == 0 {
		return nil
	}
	message := fmt.Sprintf("%s: %s names mechanics, not intent", named.name, strings.Join(generic, ", "))
	return []finding{{line: named.line, rule: "KR004", message: message}}
}
