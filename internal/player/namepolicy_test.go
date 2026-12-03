package player

import (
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
		// digits for letters
		"sh1t", "5h17", "b1tch", "s1kt1r", "0r0spu", "p0rn",
		// whole-name words, with and without digits around them
		"sik", "SIK", "s1k", "sik123", "123sik", "got", "amk", "AMK1", "ass", "a55", "sex", "s3x", "sex69", "nazi",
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

	// Ordinary names that contain a whole-name word are fine.
	allowed := []string{
		"Gotham", "Forgot", "Klasik", "Fizik", "Sussex", "Essex", "Peacock", "Hancock", "Grape", "Nazim",
		"Analog", "Cucumber", "Bass", "Class", "Dickens", "Picasso", "Robot", "Botanik", "Abbott", "Playerone",
		"Yours", "Model", "Roots", "Devran", "Guesthouse", "SwiftFox4821", "PatientUrchin1234", "Alp", "Zeynep42",
	}
	for _, name := range allowed {
		assert.NoError(t, checkNameAllowed(name), name)
	}

	// What the lists knowingly refuse though it is innocent, and knowingly let
	// through though it is not. Both are recorded here so that a change to
	// either is a decision, not an accident (design document, section 11).
	for _, innocent := range []string{"Scunthorpe", "Badminton", "Unofficial"} {
		assert.ErrorIs(t, checkNameAllowed(innocent), ErrNameNotAllowed, innocent)
	}
	for _, evaded := range []string{"fuuck", "fvck", "phuck", "fxuxcxk", "siqtir", "sikici", "Botx", "Adrnin", "merde", "puta"} {
		assert.NoError(t, checkNameAllowed(evaded), evaded)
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
// letter could never match. And no word is on two lists.
func TestNameListsAreWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, list := range [][]string{blockedAnywhere, reservedAnywhere, blockedWhole, reservedWhole} {
		for _, word := range list {
			assert.Regexp(t, `^[a-z]+$`, word)
			assert.GreaterOrEqual(t, len(word), chosenNameMin, "%q can never be a name", word)
			assert.False(t, seen[word], "%q is listed twice", word)
			seen[word] = true
		}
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
func TestNoGeneratedNameIsRefused(t *testing.T) {
	var pairs []string
	for _, adjective := range guestAdjectives {
		for _, animal := range guestAnimals {
			pairs = append(pairs, strings.ToLower(adjective+animal))
		}
	}
	for _, w := range pairs {
		assert.NoError(t, checkNameAllowed(w), w)
		assert.NoError(t, checkNameAllowed(w+"2689"), w) // digits that stay digits
	}

	spelledByDigits := func(s string) bool { return strings.Trim(s, "oieast") == "" }
	for _, list := range [][]string{blockedAnywhere, reservedAnywhere} {
		for _, word := range list {
			for cut := 0; cut < len(word); cut++ {
				head, tail := word[:cut], word[cut:]
				if len(tail) > 4 || !spelledByDigits(tail) {
					continue
				}
				for _, w := range pairs {
					assert.False(t, strings.HasSuffix(w, head), "%s plus digits spells %q", w, word)
				}
			}
		}
	}
	// A whole-name word is compared with the whole name. With the digits
	// dropped the name is W, checked above. With all four digits read as
	// letters it is W plus four letters, so no word may be that.
	for _, list := range [][]string{blockedWhole, reservedWhole} {
		for _, word := range list {
			if len(word) <= 4 || !spelledByDigits(word[len(word)-4:]) {
				continue
			}
			for _, w := range pairs {
				assert.NotEqual(t, word[:len(word)-4], w, "%s plus digits spells %q", w, word)
			}
		}
	}
}
