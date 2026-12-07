package main

import (
	"sort"
	"strings"
	"unicode"
)

// The rules that turn public bad-word lists into the four lists the player
// service checks a name against (internal/player/namelists). They are pure:
// main.go does the reading and writing.
//
// A name has no spaces, so a word has to be looked for inside it, and most
// bad words are also part of ordinary ones ("anal" in "kanal", "sik" in
// "klasik"). So every word is measured against everyday words first:
//
//   - found in none of them: refused anywhere in a name;
//   - found in some: refused only as the whole name, unless a person read
//     the words it was found in and promoted it (hand/anywhere.txt);
//   - too short to be told apart from a syllable: whole name only.
//
// That holds for a list a person reviewed word by word. The lists of the
// other languages carry first names and ordinary words ("anita", "regina",
// "peter", "pesce"), and nobody took those out; from them only what the
// measuring can vouch for is taken, a longer word that is in no everyday
// word and is not one itself, and the rest is left out. Their strongest
// words come in by hand instead (hand/anywhere.txt, hand/whole.txt).
//
// The same measuring decides whether a word is also looked for with
// repeated letters taken as one ("fuuuck"): only if that refuses no
// everyday word that was let through before.

// minAnywhere is the shortest word that may be refused anywhere in a name:
// four letters in a language whose list a person reviewed, five otherwise.
const (
	minAnywhereReviewed = 4
	minAnywhereOther    = 5
	// minWord and maxWord are the lengths a name can have (3 to 32 at
	// registration): a word outside them can never be or fit in a name.
	minWord = 3
	maxWord = 32
	// A squeezed word is as long as an unsqueezed one of its tier has to
	// be, or it is not looked for: "xxx" squeezed is "x", which is what is
	// left of the name "4x4" once the digits around it are dropped.
	minSqueezedAnywhere = minAnywhereReviewed
	minSqueezedWhole    = minWord
)

// latin spells the letters of the lists' languages without their marks, as
// a name without them would. A letter that is not here and not a to z has no
// such spelling (Cyrillic, Arabic), and its entry is left out.
var latin = map[rune]string{
	'ı': "i", 'ş': "s", 'ç': "c", 'ğ': "g", 'ö': "o", 'ü': "u",
	'â': "a", 'î': "i", 'û': "u", 'ê': "e", 'ô': "o",
	'á': "a", 'à': "a", 'ä': "a", 'ã': "a", 'å': "a", 'ą': "a",
	'é': "e", 'è': "e", 'ë': "e", 'ę': "e",
	'í': "i", 'ì': "i", 'ï': "i",
	'ó': "o", 'ò': "o", 'õ': "o", 'ø': "o",
	'ú': "u", 'ù': "u",
	'ñ': "n", 'ń': "n", 'ł': "l", 'ś': "s", 'ź': "z", 'ż': "z", 'ć': "c",
	'ý': "y", 'ÿ': "y", 'ß': "ss", 'œ': "oe", 'æ': "ae",
}

// digitLetters are the letters the player service reads digits as
// (internal/player/namepolicy.go).
var digitLetters = strings.NewReplacer("0", "o", "1", "i", "3", "e", "4", "a", "5", "s", "7", "t")

// fold writes an entry as a name could carry it: lower case, without marks,
// spaces or punctuation ("amına koyayım" is "aminakoyayim"), digits read as
// letters. ok is false for an entry that cannot be written in a to z.
func fold(entry string) (word string, ok bool) {
	// "İ" lower-cases to "i" and a combining dot; the dot is dropped below.
	var b strings.Builder
	for _, r := range strings.ToLower(strings.ReplaceAll(entry, "İ", "i")) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case latin[r] != "":
			b.WriteString(latin[r])
		case unicode.IsLetter(r):
			return "", false
		}
	}
	word = digitLetters.Replace(b.String())
	for i := 0; i < len(word); i++ {
		if word[i] < 'a' || word[i] > 'z' {
			return "", false // a digit that is not read as a letter
		}
	}
	return word, len(word) >= minWord && len(word) <= maxWord
}

// squeeze takes every run of the same letter as one: "fuuuck" and "fuck"
// both become "fuck", "boob" stays, "boobs" stays, "butt" becomes "but".
func squeeze(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if i == 0 || s[i] != s[i-1] {
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// Source is one public list. Reviewed means a person read the everyday words
// its entries were found in.
type Source struct {
	Name     string
	Reviewed bool
	Entries  []string
}

// Hand is what a person decided, and overrides the measuring.
type Hand struct {
	// Anywhere: refused anywhere in a name although everyday words contain
	// it, because those words are the same word again ("fucked").
	Anywhere map[string]bool
	// Whole: refused only as the whole name, whatever the measuring says.
	Whole map[string]bool
	// Exclude: not a bad word, or far more often an ordinary one.
	Exclude map[string]bool
	// NoSqueeze: looked for as written only, never with repeated letters
	// taken as one.
	NoSqueeze map[string]bool
}

// Lists are the four lists of internal/player/namelists.
type Lists struct {
	Anywhere, AnywhereSqueezed, Whole, WholeSqueezed []string
}

// Verdict is how one word was placed, for the report a person reviews.
type Verdict struct {
	Word     string
	Sources  []string
	Reviewed bool
	// Tier is "anywhere", "whole", "excluded" (by hand) or "left out" (an
	// unreviewed list's word the measuring cannot vouch for).
	Tier string
	// Why says which rule placed it.
	Why string
	// Found are everyday words that contain the word (up to a few).
	Found []string
	// Hits is how many everyday words contain it.
	Hits int
	// Everyday says the word is an everyday word itself.
	Everyday bool
	// Squeezed says the word is also looked for with repeats taken as one;
	// SqueezedFound are the everyday words that would have cost.
	Squeezed      bool
	SqueezedFound []string
}

const examples = 6

// classify places every entry of sources. everyday are ordinary words of the
// lists' languages, already folded.
func classify(sources []Source, everyday []string, hand Hand) (Lists, []Verdict) {
	type origin struct {
		sources  []string
		reviewed bool
	}
	words := map[string]*origin{}
	for _, s := range sources {
		for _, e := range s.Entries {
			w, ok := fold(e)
			if !ok {
				continue
			}
			o := words[w]
			if o == nil {
				o = &origin{}
				words[w] = o
			}
			if len(o.sources) == 0 || o.sources[len(o.sources)-1] != s.Name {
				o.sources = append(o.sources, s.Name)
			}
			o.reviewed = o.reviewed || s.Reviewed
		}
	}

	// The everyday words that contain each word, as written and squeezed.
	found := map[string][]string{}
	squeezedOf := map[string][]string{} // squeezed form -> the words with it
	for w := range words {
		squeezedOf[squeeze(w)] = append(squeezedOf[squeeze(w)], w)
	}
	costs := map[string][]string{}     // word -> everyday words only its squeezed form is in
	sameSqueeze := map[string]string{} // word -> an everyday word that squeezes to the same
	isEveryday := map[string]bool{}
	for _, e := range unique(everyday) {
		isEveryday[e] = true
		for i := 0; i < len(e); i++ {
			for j := i + minWord; j <= len(e); j++ {
				if part := e[i:j]; words[part] != nil && part != e {
					found[part] = append(found[part], e)
				}
			}
		}
		se := squeeze(e)
		for i := 0; i < len(se); i++ {
			for j := i + 1; j <= len(se); j++ {
				for _, w := range squeezedOf[se[i:j]] {
					if !strings.Contains(e, w) {
						costs[w] = append(costs[w], e)
					}
					if i == 0 && j == len(se) && e != w {
						sameSqueeze[w] = e
					}
				}
			}
		}
	}

	var lists Lists
	var verdicts []Verdict
	// notAnywhere are the squeezed forms of the words that were not placed
	// in "anywhere": a stretched spelling of one of them ("sikleriii" of
	// "sikleri", which "eksikleri" contains) must not bring it back there.
	notAnywhere := map[string]bool{}
	for _, w := range sortedKeys(words) {
		o := words[w]
		v := Verdict{Word: w, Sources: o.sources, Reviewed: o.reviewed, Hits: len(found[w]), Found: head(found[w]), Everyday: isEveryday[w]}
		shortest := minAnywhereOther
		if o.reviewed {
			shortest = minAnywhereReviewed
		}
		switch {
		case hand.Exclude[w]:
			v.Tier, v.Why = "excluded", "by hand"
		case hand.Whole[w]:
			v.Tier, v.Why = "whole", "by hand"
		case hand.Anywhere[w]:
			v.Tier, v.Why = "anywhere", "by hand"
		case !o.reviewed && len(w) < shortest:
			v.Tier, v.Why = "left out", "short"
		case !o.reviewed && len(found[w]) > 0:
			v.Tier, v.Why = "left out", "inside everyday words"
		case !o.reviewed && isEveryday[w]:
			v.Tier, v.Why = "left out", "an everyday word itself"
		case len(w) < shortest:
			v.Tier, v.Why = "whole", "short"
		case len(found[w]) > 0:
			v.Tier, v.Why = "whole", "inside everyday words"
		default:
			v.Tier, v.Why = "anywhere", "inside no everyday word"
		}
		if v.Tier != "anywhere" {
			notAnywhere[squeeze(w)] = true
		}
		verdicts = append(verdicts, v)
	}
	for i := range verdicts {
		v := &verdicts[i]
		w := v.Word
		switch v.Tier {
		case "anywhere":
			lists.Anywhere = append(lists.Anywhere, w)
			v.SqueezedFound = head(costs[w])
			if notAnywhere[squeeze(w)] {
				v.SqueezedFound = append([]string{"(" + squeeze(w) + " is not looked for anywhere)"}, v.SqueezedFound...)
			}
			if len(squeeze(w)) < minSqueezedAnywhere {
				v.SqueezedFound = append([]string{"(" + squeeze(w) + " is too short)"}, v.SqueezedFound...)
			}
			if v.Squeezed = len(v.SqueezedFound) == 0 && !hand.NoSqueeze[w]; v.Squeezed {
				lists.AnywhereSqueezed = append(lists.AnywhereSqueezed, squeeze(w))
			}
		case "whole":
			lists.Whole = append(lists.Whole, w)
			if same := sameSqueeze[w]; same != "" {
				v.SqueezedFound = []string{same}
			}
			if len(squeeze(w)) < minSqueezedWhole {
				v.SqueezedFound = append(v.SqueezedFound, "("+squeeze(w)+" is too short)")
			}
			if v.Squeezed = len(v.SqueezedFound) == 0 && !hand.NoSqueeze[w]; v.Squeezed {
				lists.WholeSqueezed = append(lists.WholeSqueezed, squeeze(w))
			}
		}
	}
	lists.Anywhere = minimal(lists.Anywhere)
	lists.AnywhereSqueezed = minimal(lists.AnywhereSqueezed)
	lists.Whole = unique(lists.Whole)
	lists.WholeSqueezed = unique(lists.WholeSqueezed)
	return lists, verdicts
}

// minimal drops every word that contains another of the list: looked for
// anywhere, the shorter one already finds it ("motherfucker", "fuck").
func minimal(list []string) []string {
	list = unique(list)
	var out []string
	for _, w := range list {
		covered := false
		for _, other := range list {
			if other != w && strings.Contains(w, other) {
				covered = true
				break
			}
		}
		if !covered {
			out = append(out, w)
		}
	}
	return out
}

func unique(list []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, w := range list {
		if !seen[w] {
			seen[w] = true
			out = append(out, w)
		}
	}
	sort.Strings(out)
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func head(list []string) []string {
	if len(list) > examples {
		return list[:examples]
	}
	return list
}
