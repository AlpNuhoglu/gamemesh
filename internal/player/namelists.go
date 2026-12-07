package player

import (
	_ "embed" // the bad-word lists are files of this package
	"strings"
)

// The bad-word lists a chosen name is checked against. They are made by
// scripts/namelists from public lists (namelists/README.md says which, and
// under what licences) and from what a person decided in namelists/hand; the
// files are committed and nothing is fetched when the service is built or
// runs.
//
// There are two tiers, as before the public lists (namepolicy.go): words
// refused anywhere in a name, and words refused only as the whole name
// because ordinary names contain them. Each tier has a second list of words
// with every run of the same letter taken as one, for names that stretch a
// word ("fuuuck"); a word is on it only if looking for it that way refuses
// no everyday word that was let through before.

//go:embed namelists/anywhere.txt
var anywhereFile string

//go:embed namelists/anywhere-squeezed.txt
var anywhereSqueezedFile string

//go:embed namelists/whole.txt
var wholeFile string

//go:embed namelists/whole-squeezed.txt
var wholeSqueezedFile string

var (
	blockedAnywhere         = listWords(anywhereFile)
	blockedAnywhereSqueezed = listWords(anywhereSqueezedFile)
	blockedWhole            = wordSet(listWords(wholeFile))
	blockedWholeSqueezed    = wordSet(listWords(wholeSqueezedFile))
)

// listWords reads a list file: one word a line, "#" lines are comments.
func listWords(file string) []string {
	var words []string
	for _, line := range strings.Split(file, "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			words = append(words, line)
		}
	}
	return words
}

func wordSet(words []string) map[string]bool {
	set := make(map[string]bool, len(words))
	for _, w := range words {
		set[w] = true
	}
	return set
}

// squeeze takes every run of the same letter as one: "fuuuck" is "fuck".
// scripts/namelists squeezes the lists' words the same way.
func squeeze(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if i == 0 || s[i] != s[i-1] {
			b.WriteByte(s[i])
		}
	}
	return b.String()
}
