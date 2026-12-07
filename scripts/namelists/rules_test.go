package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestFold(t *testing.T) {
	for entry, want := range map[string]string{
		"Fuck":           "fuck",
		"amına koyayım":  "aminakoyayim",
		"SİKTİR":         "siktir",
		"göt":            "got",
		"piç":            "pic",
		"Scheiße":        "scheisse",
		"coño":           "cono",
		"cul-de-sac":     "culdesac",
		"son of a bitch": "sonofabitch",
		"a55":            "ass",
		"sh1t":           "shit",
		"  pezevenk  ":   "pezevenk",
	} {
		got, ok := fold(entry)
		assert.True(t, ok, entry)
		assert.Equal(t, want, got, entry)
	}
	for _, entry := range []string{
		"",                                   // nothing
		"ab",                                 // shorter than a name
		"a$$",                                // one letter left
		"сука",                               // Cyrillic: no Latin spelling
		"pizдa",                              // one Cyrillic letter: not "piza"
		"قحبة",                               // Arabic
		"2g1c",                               // a digit that is not read as a letter
		"abcdefghijklmnopqrstuvwxyzabcdefgh", // longer than a name
	} {
		_, ok := fold(entry)
		assert.False(t, ok, "%q", entry)
	}
}

func TestSqueeze(t *testing.T) {
	for in, want := range map[string]string{"": "", "a": "a", "fuuuck": "fuck", "boob": "bob", "butt": "but", "aabbaa": "aba", "xxx": "x"} {
		assert.Equal(t, want, squeeze(in), in)
	}
}

func hand() Hand {
	return Hand{Anywhere: map[string]bool{}, Whole: map[string]bool{}, Exclude: map[string]bool{}, NoSqueeze: map[string]bool{}}
}

func verdictOf(t *testing.T, verdicts []Verdict, word string) Verdict {
	t.Helper()
	for _, v := range verdicts {
		if v.Word == word {
			return v
		}
	}
	t.Fatalf("no verdict for %q", word)
	return Verdict{}
}

// The everyday words of every case below.
var everyday = []string{"kanal", "analiz", "klasik", "fucked", "button", "bob", "bobs", "boobytrap", "kakao", "entity", "pesce", "puta", "computadora", "eksikleri", "annals"}

func TestAReviewedListIsPlacedByMeasuring(t *testing.T) {
	sources := []Source{{Name: "en", Reviewed: true, Entries: []string{"blowjob", "anal", "fuck", "butt", "sik", "tit", "boob", "son of a bitch", "сука"}}}
	lists, verdicts := classify(sources, everyday, hand())

	// In no everyday word: anywhere.
	assert.Equal(t, []string{"blowjob", "sonofabitch"}, lists.Anywhere)
	assert.Equal(t, "inside no everyday word", verdictOf(t, verdicts, "blowjob").Why)
	// In everyday words: whole name only, and the words are reported.
	anal := verdictOf(t, verdicts, "anal")
	assert.Equal(t, "whole", anal.Tier)
	assert.Equal(t, "inside everyday words", anal.Why)
	assert.Equal(t, []string{"analiz", "kanal"}, anal.Found)
	assert.Equal(t, 2, anal.Hits)
	// "fucked" is the word again, but only a person can say so.
	assert.Equal(t, "whole", verdictOf(t, verdicts, "fuck").Tier)
	// Three letters: whole name only, though no everyday word here has "tit"
	// apart from "entity", and none has "sik" apart from "klasik".
	assert.Equal(t, "short", verdictOf(t, verdicts, "tit").Why)
	assert.Equal(t, []string{"anal", "boob", "butt", "fuck", "sik", "tit"}, lists.Whole)
	// An entry that cannot be written in a to z is not placed at all.
	assert.Len(t, verdicts, 8)
}

func TestWhatAPersonDecidedComesFirst(t *testing.T) {
	sources := []Source{{Name: "en", Reviewed: true, Entries: []string{"fuck", "blowjob", "meme", "anal"}}}
	h := hand()
	h.Anywhere["fuck"] = true // "fucked" is the same word
	h.Whole["blowjob"] = true // though nothing contains it
	h.Exclude["meme"] = true  // not a bad word
	lists, verdicts := classify(sources, everyday, h)
	assert.Equal(t, []string{"fuck"}, lists.Anywhere)
	assert.Equal(t, []string{"anal", "blowjob"}, lists.Whole)
	// "fucked" holds "fuck" as written and is refused already: looking for
	// "fuck" with repeats taken as one costs nothing more.
	assert.Equal(t, []string{"fuck"}, lists.AnywhereSqueezed)
	assert.Equal(t, "excluded", verdictOf(t, verdicts, "meme").Tier)
	for _, w := range []string{"fuck", "blowjob", "meme"} {
		assert.Equal(t, "by hand", verdictOf(t, verdicts, w).Why, w)
	}
}

// From a list nobody reviewed, only a longer word that is in no everyday
// word and is not one itself is taken; nothing of it becomes "whole name
// only", because such a list carries first names and ordinary words.
func TestAnUnreviewedListGivesOnlyWhatTheMeasuringVouchesFor(t *testing.T) {
	sources := []Source{{Name: "it", Reviewed: false, Entries: []string{"vaffanculo", "pesce", "puta", "culo", "analritter", "cazzi"}}}
	lists, verdicts := classify(sources, everyday, hand())
	assert.Equal(t, []string{"analritter", "cazzi", "vaffanculo"}, lists.Anywhere)
	assert.Empty(t, lists.Whole)
	for word, why := range map[string]string{
		"pesce": "an everyday word itself",
		"puta":  "short", // four letters: one fewer than an unreviewed list needs
		"culo":  "short",
	} {
		v := verdictOf(t, verdicts, word)
		assert.Equal(t, "left out", v.Tier, word)
		assert.Equal(t, why, v.Why, word)
	}

	// Five letters and inside an everyday word: left out, not "whole".
	sources[0].Entries = []string{"putad"}
	_, verdicts = classify(sources, append(everyday, "computador", "xputadx"), hand())
	assert.Equal(t, "inside everyday words", verdictOf(t, verdicts, "putad").Why)
	assert.Equal(t, "left out", verdictOf(t, verdicts, "putad").Tier)

	// A word in a reviewed list and an unreviewed one is reviewed.
	both := []Source{{Name: "it", Reviewed: false, Entries: []string{"culo"}}, {Name: "tr", Reviewed: true, Entries: []string{"culo"}}}
	lists, verdicts = classify(both, everyday, hand())
	assert.Equal(t, []string{"culo"}, lists.Anywhere)
	assert.Equal(t, []string{"it", "tr"}, verdictOf(t, verdicts, "culo").Sources)
}

func TestSqueezedListsHoldOnlyWhatCostsNoEverydayWord(t *testing.T) {
	sources := []Source{{Name: "en", Reviewed: true, Entries: []string{"blowjob", "boobs", "titty", "boob", "kaka", "xxx", "sikleriii", "sikleri", "anall"}}}
	h := hand()
	h.Whole["sikleri"] = true // "eksikleri"
	lists, verdicts := classify(sources, everyday, h)

	// "blowjob" squeezed is itself and in nothing: looked for squeezed.
	// "boobs" squeezed is "bobs", an everyday word: not.
	// "titty" squeezed is "tity", which "entity" contains: not.
	// "sikleriii" squeezed is "sikleri", which a person kept out of
	// "anywhere" (and which "eksikleri" contains): not.
	// "anall" squeezed is "anal", which "kanal" contains: not.
	assert.Equal(t, []string{"anall", "blowjob", "boobs", "sikleriii", "titty"}, lists.Anywhere)
	assert.Equal(t, []string{"blowjob"}, lists.AnywhereSqueezed)
	assert.Equal(t, []string{"bobs"}, verdictOf(t, verdicts, "boobs").SqueezedFound)
	assert.Equal(t, []string{"entity"}, verdictOf(t, verdicts, "titty").SqueezedFound)
	assert.Equal(t, []string{"(sikleri is not looked for anywhere)", "eksikleri"}, verdictOf(t, verdicts, "sikleriii").SqueezedFound)
	assert.Equal(t, []string{"analiz", "annals", "kanal"}, verdictOf(t, verdicts, "anall").SqueezedFound)

	// Whole name only ("boobytrap", "kakao"): "boob" squeezed is "bob", an
	// everyday word, so it is compared as written only; "kaka" squeezed is
	// itself; "xxx" squeezed is one letter, too short to be a name.
	assert.Equal(t, []string{"boob", "kaka", "sikleri", "xxx"}, lists.Whole)
	assert.Equal(t, []string{"kaka", "sikleri"}, lists.WholeSqueezed)

	// A person can keep a word from being looked for squeezed.
	h.NoSqueeze["blowjob"] = true
	h.NoSqueeze["kaka"] = true
	lists, _ = classify(sources, everyday, h)
	assert.Empty(t, lists.AnywhereSqueezed)
	assert.Equal(t, []string{"sikleri"}, lists.WholeSqueezed)
}

// A squeezed word shorter than its tier allows is not looked for.
func TestShortSqueezedWordsAreNotLookedFor(t *testing.T) {
	sources := []Source{{Name: "en", Reviewed: true, Entries: []string{"jizz", "poooop"}}}
	h := hand()
	h.Anywhere["jizz"] = true
	lists, verdicts := classify(sources, []string{"abc"}, h)
	// "jizz" squeezed is "jiz", three letters; "poooop" squeezed is "pop".
	assert.Equal(t, []string{"jizz", "poooop"}, lists.Anywhere)
	assert.Empty(t, lists.AnywhereSqueezed)
	assert.Equal(t, []string{"(jiz is too short)"}, verdictOf(t, verdicts, "jizz").SqueezedFound)
}

func TestAnywhereListsHoldNoWordAnotherFinds(t *testing.T) {
	assert.Equal(t, []string{"fuck", "shit"}, minimal([]string{"motherfucker", "fuck", "shit", "bullshit", "fuck"}))
	sources := []Source{{Name: "en", Reviewed: true, Entries: []string{"fuck", "motherfucker", "fuuuck"}}}
	lists, _ := classify(sources, []string{"abc"}, hand())
	assert.Equal(t, []string{"fuck", "fuuuck"}, lists.Anywhere)
	assert.Equal(t, []string{"fuck"}, lists.AnywhereSqueezed)
}
