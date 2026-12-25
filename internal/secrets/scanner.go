package secrets

import (
	"bytes"
	"slices"
	"strings"

	"github.com/madelinecameron/workplace-protocols/redact"
)

// MaxLineBytes bounds how much of a single line is examined. Minified bundles,
// lock files, and embedded data arrive as one enormous line; a credential is
// not hiding at column 40000, and scanning the whole thing costs far more than
// it finds.
const MaxLineBytes = 4096

// MaxHitsPerFile bounds how many matches one file contributes. A leaked
// private key file matches on every one of its lines; the first few say
// everything the twentieth would.
const MaxHitsPerFile = 20

// binarySniff is how much of a file is examined for the NUL byte that marks it
// as binary, matching git's own heuristic.
const binarySniff = 8000

// Scan reports every rule match in content, as line numbers and rule
// identifiers. It returns no part of what it read.
//
// path selects which rules apply (the dotenv assignment rule is scoped by
// filename) and is otherwise unused.
func Scan(path string, content []byte) []Hit {
	if IsBinary(content) {
		return nil
	}

	// Each line is cut at MaxLineBytes, then the shared rules run over the
	// whole text so a key that spans lines is found.
	var text []byte
	for rest := content; len(rest) > 0; {
		line, after, _ := bytes.Cut(rest, []byte{'\n'})
		rest = after
		if len(line) > MaxLineBytes {
			line = line[:MaxLineBytes]
		}
		text = append(text, line...)
		text = append(text, '\n')
	}
	s := string(text)

	var hits []Hit
	for _, m := range redact.Find(s) {
		id := ruleFor(m.Kind, s[m.Start:m.End])
		if id == "" || id == RuleEnvAssignment && !envShaped(path) {
			continue
		}
		h := Hit{Rule: id, Line: strings.Count(s[:m.Start], "\n") + 1}
		if slices.Contains(hits, h) {
			continue
		}
		hits = append(hits, h)
		if len(hits) >= MaxHitsPerFile {
			break
		}
	}
	return hits
}

// IsBinary reports whether content should be treated as binary and left
// unscanned, using git's heuristic of a NUL byte near the start.
func IsBinary(content []byte) bool {
	head := content
	if len(head) > binarySniff {
		head = head[:binarySniff]
	}
	return bytes.IndexByte(head, 0) >= 0
}
