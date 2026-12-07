package player

import (
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestChosenNameShape(t *testing.T) {
	for _, name := range []string{"abc", "Abc123", "SwiftFox", "x1y", "0123456789abcdef", "ABCDEFGHIJKLMNOP", "Cagri", "Klasik", "Robot", "Botanik", "Playerone", "Gotham"} {
		assert.NoError(t, checkChosenName(name), name)
	}
	for _, name := range []string{
		"", "a", "ab", // too short
		"0123456789abcdefg", // 17
		"PatientUrchin1234", // a generated name's length is not a chosen name's
		"has space", "under_score", "dash-ed", "dot.ted", "semi;colon", "tab\tbed", "new\nline",
		"Çağrı", "ışık", "naïve", "Ünal", // letters outside ASCII
		"abс",      // the last letter is Cyrillic
		"abc\x00",  // a NUL
		"<script>", // markup
		"a b", " ab", "ab ",
	} {
		assert.ErrorIs(t, checkChosenName(name), ErrNameInvalid, "%q", name)
	}
}

func TestBlockedAndReservedNames(t *testing.T) {
	refused := []string{
		// anywhere, any case
		"fuck", "FUCK", "FuCk", "xXfuckXx", "fuck123", "123fuck", "motherfucker",
		"orospu", "OROSPU", "orospucocugu", "siktir", "SIKTIRGIT", "pezevenk99",
		// from the public lists, English and Turkish
		"blowjob", "xXbastardXx", "gangbang99", "TheCocksucker", "jerkoff", "neonazi", "wetback",
		"gerizekali", "kerhane", "pezevengi", "amcik", "xXyarrakXx", "hassiktir", "aminakoyim", "gotveren", "otuzbirci",
		// the strong words of the other languages
		"kurwa", "Scheisse", "putain", "vaffanculo", "hijodeputa", "gilipollas", "godverdomme", "caralho", "xXputainXx", "blyat",
		// digits for letters
		"sh1t", "5h17", "b1tch", "s1kt1r", "0r0spu", "p0rn", "kurw4", "b4st4rd",
		// a letter stretched, and that with digits for letters
		"fuuck", "fuuuuck", "shiiit", "biiitch", "siiiktir", "orrrospu", "kuurwa", "fuuuck1", "sh1iit",
		// whole-name words, with and without digits around them
		"sik", "SIK", "s1k", "sik123", "123sik", "got", "amk", "AMK1", "ass", "a55", "sex", "s3x", "sex69", "nazi",
		"puta", "Puta1", "anal", "butt", "boob", "kaka", "sikici", "aptal", "culo", "dupa", "suka", "cyka", "rapist", "merde", "Merde7",
		// a whole-name word stretched
		"puuta", "kaaaka", "aptaaal",
		// both disguises at once: digits for letters, and digits around
		"b0t1", "pl4yer7", "s1k99", "7Y0U7",
		// the names the game shows
		"Bot", "bot", "BOT", "B0t", "bot1", "Bot2026", "Player", "PLAYER", "player42", "pl4yer", "you", "You", "Y0U", "guest",
		// names that look like they speak for the game
		"admin", "Admin", "ADMIN", "TheAdmin", "adm1n", "admin123", "Administrator", "moderator", "GameMeshTeam", "GhostTagOfficial", "0fficial", "yonetici",
		"mod", "Mod1", "root", "system", "staff", "support", "owner", "dev", "developer",
	}
	for _, name := range refused {
		assert.ErrorIs(t, checkNameAllowed(name), ErrNameNotAllowed, "%q", name)
	}

	allowed := []string{
		// Ordinary names that contain a whole-name word.
		"Gotham", "Forgot", "Klasik", "Fizik", "Sussex", "Essex", "Peacock", "Hancock", "Grape", "Nazim",
		"Analog", "Cucumber", "Bass", "Class", "Dickens", "Picasso", "Robot", "Botanik", "Abbott", "Playerone",
		"Yours", "Model", "Roots", "Devran", "Guesthouse", "SwiftFox4821", "PatientUrchin1234", "Alp", "Zeynep42",
		// What the public lists would refuse if their words were looked for
		// anywhere, measured: the reason there are two tiers.
		"Button", "Cocktail", "Analysis", "Kanal", "Analiz", "Computadora", "Therapist", "Terapist", "Sikinti", "Yakisikli",
		"Baslayarak", "Adamlar", "Examination", "Traveled", "Okyanus", "Eksikleri", "Klasikte", "Saksofon", "Bayrak",
		// Stretching is not looked for where it would refuse an ordinary word.
		"Bob", "Bobs", "Entity", "Identity", "Fagot", "Bastaard",
		// First names and ordinary words the public lists carry, taken out by
		// hand or never taken from a list nobody reviewed.
		"Peter", "Anita", "Regina", "Mona", "Johny", "Amina", "Anas", "Ana", "Emi", "Pinto", "Gerber",
		"Hardcore", "Domination", "Meme", "Dolu", "Kasar", "Duduk", "Pesce", "Bitte", "Inferno", "Lolita",
		// What is left of these once the digits around them are dropped is one
		// letter, which a squeezed "xxx" or "kkk" would be.
		"4x4", "10k", "1x01",
		// Everyday words of one language that hold a strong word of another.
		"Zomerdag", "Immerdar", "Zakochuje", "DueBacini", "Escupidor",
	}
	for _, name := range allowed {
		assert.NoError(t, checkNameAllowed(name), name)
	}

	// What the lists knowingly refuse though it is innocent, and knowingly let
	// through though it is not. Both are recorded here so that a change to
	// either is a decision, not an accident (design document, section 11).
	for _, innocent := range []string{"Scunthorpe", "Badminton", "Unofficial", "Penisilin", "Sahitler", "Karmasiktir", "Sniggers", "Shiitake", "Mishit", "Yamashita", "Penisola"} {
		assert.ErrorIs(t, checkNameAllowed(innocent), ErrNameNotAllowed, innocent)
	}
	for _, evaded := range []string{"fvck", "phuck", "fxuxcxk", "siqtir", "xXputaXx", "xXmerdeXx", "MrAnal", "Botx", "Adrnin", "yarrrrak", "booob", "xxxx"} {
		assert.NoError(t, checkNameAllowed(evaded), evaded)
	}
}

// The words the service refused before the public lists are still refused:
// the public lists were added to them, not put in their place. ("rapist" is
// the one that changed tier, for "therapist".)
func TestTheOldListsAreStillRefused(t *testing.T) {
	anywhere := []string{
		"fuck", "shit", "bitch", "cunt", "nigger", "nigga", "faggot", "whore",
		"slut", "pussy", "penis", "vagina", "asshole", "dickhead",
		"hitler", "porn", "retard", "dildo", "wanker",
		"orospu", "siktir", "sikeyim", "sikerim", "sikik", "sikis", "yarrak",
		"dalyarak", "amcik", "aminako", "pezevenk", "gavat", "kahpe", "ibne",
		"gotveren", "serefsiz", "kaltak", "yavsak",
	}
	for _, word := range anywhere {
		assert.ErrorIs(t, checkNameAllowed("xx"+word+"xx"), ErrNameNotAllowed, word)
	}
	whole := []string{
		"ass", "sex", "cum", "fag", "dick", "cock", "tits", "anal", "rape",
		"nazi", "kkk", "twat", "piss", "wank", "rapist",
		"sik", "got", "pic", "amk", "amq", "yarak", "pust", "tasak", "anani",
	}
	for _, word := range whole {
		assert.ErrorIs(t, checkNameAllowed(word), ErrNameNotAllowed, word)
		assert.ErrorIs(t, checkNameAllowed(word+"42"), ErrNameNotAllowed, word)
	}
}

// A chosen name goes through both parts.
func TestChosenNameIsCheckedAgainstTheLists(t *testing.T) {
	assert.ErrorIs(t, checkChosenName("fuck"), ErrNameNotAllowed)
	assert.ErrorIs(t, checkChosenName("Bot"), ErrNameNotAllowed)
	assert.ErrorIs(t, checkChosenName("Admin1"), ErrNameNotAllowed)
}

// The lists are compared with lower-cased names, so an entry with an
// upper-case letter, a digit that is read as a letter, or anything but a
// letter could never match. No word is on two lists, and a list of words
// looked for anywhere holds no word that another of its words already finds.
func TestNameListsAreWellFormed(t *testing.T) {
	whole := sortedWords(blockedWhole)
	wholeSqueezed := sortedWords(blockedWholeSqueezed)
	seen := map[string]bool{}
	for _, list := range [][]string{blockedAnywhere, reservedAnywhere, whole, reservedWhole} {
		for _, word := range list {
			assert.Regexp(t, `^[a-z]+$`, word)
			assert.GreaterOrEqual(t, len(word), chosenNameMin, "%q can never be a name", word)
			assert.False(t, seen[word], "%q is listed twice", word)
			seen[word] = true
		}
	}
	for _, list := range [][]string{blockedAnywhere, blockedAnywhereSqueezed} {
		for _, word := range list {
			for _, other := range list {
				assert.False(t, word != other && strings.Contains(word, other), "%q is found by %q already", word, other)
			}
		}
	}
	for _, list := range [][]string{blockedAnywhereSqueezed, wholeSqueezed} {
		for _, word := range list {
			assert.Regexp(t, `^[a-z]+$`, word)
			assert.Equal(t, squeeze(word), word, "a squeezed list holds squeezed words")
		}
	}
	// A word looked for anywhere is four letters or more: a shorter one is a
	// syllable of ordinary names.
	for _, word := range blockedAnywhere {
		assert.GreaterOrEqual(t, len(word), 4, word)
	}

	// The files are there and are the lists scripts/namelists made, not a
	// stub: the numbers move when the lists are rebuilt, the order of
	// magnitude does not.
	assert.Greater(t, len(blockedAnywhere), 500)
	assert.Greater(t, len(blockedAnywhereSqueezed), 500)
	assert.Greater(t, len(whole), 150)
	assert.Greater(t, len(wholeSqueezed), 100)
}

func sortedWords(set map[string]bool) []string {
	words := make([]string, 0, len(set))
	for w := range set {
		words = append(words, w)
	}
	sort.Strings(words)
	return words
}

func TestSqueeze(t *testing.T) {
	for in, want := range map[string]string{
		"": "", "a": "a", "aa": "a", "fuuuck": "fuck", "fuck": "fuck", "boob": "bob", "butt": "but",
		"aabbaa": "aba", "s1iik": "s1ik", "MM": "M",
	} {
		assert.Equal(t, want, squeeze(in), in)
	}
}

// The server must not make a name its own rules refuse. No generated name
// ("SwiftFox4821") is blocked or reserved, in any of the readings.
//
// All 23 million names are covered without making them. The letters of a
// name are its two words, W; the digits come last. So:
//   - as written, a word can only be found inside W, and with the digits
//     dropped the name is W: both are checked for every W;
//   - with the digits read as letters, a word could also run from the end of
//     W into the digits, or lie inside them. For every way of cutting a word
//     in two where the second part could be spelled by up to four digits,
//     no W may end with the first part.
//
// The same holds with repeated letters taken as one: the squeezed name is
// the squeezed W followed by at most four letters the digits spell, so the
// squeezed lists are checked against the squeezed W in the same way.
func TestNoGeneratedNameIsRefused(t *testing.T) {
	var pairs, squeezedPairs []string
	for _, adjective := range guestAdjectives {
		for _, animal := range guestAnimals {
			w := strings.ToLower(adjective + animal)
			pairs = append(pairs, w)
			squeezedPairs = append(squeezedPairs, squeeze(w))
		}
	}
	for _, w := range pairs {
		assert.NoError(t, checkNameAllowed(w), w)
		assert.NoError(t, checkNameAllowed(w+"2689"), w) // digits that stay digits
	}

	spelledByDigits := func(s string) bool { return strings.Trim(s, "oieast") == "" }
	anywhere := func(words, names []string) {
		for _, word := range words {
			for cut := 0; cut < len(word); cut++ {
				head, tail := word[:cut], word[cut:]
				if len(tail) > 4 || !spelledByDigits(tail) {
					continue
				}
				for _, w := range names {
					if strings.HasSuffix(w, head) {
						t.Errorf("%s plus digits spells %q", w, word)
						break
					}
				}
			}
		}
	}
	anywhere(blockedAnywhere, pairs)
	anywhere(reservedAnywhere, pairs)
	anywhere(blockedAnywhereSqueezed, squeezedPairs)

	// A whole-name word is compared with the whole name. With the digits
	// dropped the name is W, checked above. With the digits read as letters
	// it is W plus up to four letters (four as written, fewer squeezed), so
	// no word may be that.
	whole := func(words, names []string) {
		for _, word := range words {
			for _, w := range names {
				if rest, ok := strings.CutPrefix(word, w); ok && len(rest) <= 4 && spelledByDigits(rest) {
					t.Errorf("%s plus digits spells %q", w, word)
				}
			}
		}
	}
	whole(sortedWords(blockedWhole), pairs)
	whole(reservedWhole, pairs)
	whole(sortedWords(blockedWholeSqueezed), squeezedPairs)
}
