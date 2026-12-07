package player

import (
	"errors"
	"strings"
)

// The rules for a name a person chose (design document, section 9, note C).
//
// Generated guest names never pass through here: their word lists were picked
// by hand. These rules are for what someone typed, on a rename and (the
// allow-list part only) at registration.
//
// The bad words come from public lists (namelists.go). They stop far more
// than the handful of words this file once had, and they are still easy to
// get around: a letter in between, a spelling nobody listed, a language that
// is not covered. There is no tool to reset a name that got through (design
// document, section 11).

var (
	// ErrNameInvalid means a chosen name is not 3 to 16 ASCII letters and
	// digits.
	ErrNameInvalid = errors.New("a name is 3 to 16 letters and digits")
	// ErrNameNotAllowed means a name is on the blocklist or reserved.
	ErrNameNotAllowed = errors.New("that name is not allowed")
)

const (
	chosenNameMin = 3
	// chosenNameMax is for chosen names only. A generated name can be one
	// longer ("PatientUrchin1234") and the column holds 32.
	chosenNameMax = 16
)

// Reserved names. Like the bad words they come in two kinds: refused
// anywhere in a name, and refused only as the whole name because ordinary
// names contain them ("Robot", "Model", "Devran").
var (
	// reservedAnywhere make a name look like it speaks for the game.
	reservedAnywhere = []string{
		"admin", "moderator", "gamemesh", "ghosttag", "official", "yonetici",
	}
	// reservedWhole are names the game itself shows: the bot's name in a
	// match, the board's placeholder for a player without a name, the label
	// under the player's own character. And names of roles nobody has.
	//
	// The deploy's smoke test account is not here: services do not know about
	// deploy tooling. While that account exists its name is taken like any
	// other.
	reservedWhole = []string{
		"bot", "player", "you", "guest",
		"mod", "root", "system", "server", "staff", "support", "owner", "dev", "developer",
	}
)

// checkChosenName applies every rule to a name a player chose on a rename.
func checkChosenName(name string) error {
	if len(name) < chosenNameMin || len(name) > chosenNameMax {
		return ErrNameInvalid
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') {
			return ErrNameInvalid
		}
	}
	return checkNameAllowed(name)
}

// checkNameAllowed refuses a blocked or reserved name, whatever its case.
// It is the part of the rules registration shares: registration keeps its
// own shape (3 to 32).
//
// A name is read four ways, so that the plainest disguises are seen through:
// as written, with digits read as the letters they stand in for ("sh1t",
// "B0t"), and each of those with the digits around it dropped ("Bot1",
// "Player42", "amk123"). A word of an "anywhere" list is looked for in the
// first two; a word of a "whole" list is compared with all four.
//
// A bad word is also looked for in each reading with repeated letters taken
// as one ("fuuuck", "siiiktir"), where that is known to cost no ordinary
// name (namelists.go). The reserved names are not: nobody stretches "admin".
func checkNameAllowed(name string) error {
	written := strings.ToLower(name)
	lettered := lettersForDigits(written)
	bare := strings.Trim(written, "0123456789")
	bareLettered := lettersForDigits(bare)

	for _, word := range reservedAnywhere {
		if strings.Contains(written, word) || strings.Contains(lettered, word) {
			return ErrNameNotAllowed
		}
	}
	for _, reading := range [...]string{written, lettered, bare, bareLettered} {
		for _, word := range reservedWhole {
			if reading == word {
				return ErrNameNotAllowed
			}
		}
		if blockedWhole[reading] || blockedWholeSqueezed[squeeze(reading)] {
			return ErrNameNotAllowed
		}
	}
	for _, reading := range [...]string{written, lettered} {
		if containsAny(reading, blockedAnywhere) || containsAny(squeeze(reading), blockedAnywhereSqueezed) {
			return ErrNameNotAllowed
		}
	}
	return nil
}

func containsAny(s string, words []string) bool {
	for _, word := range words {
		if strings.Contains(s, word) {
			return true
		}
	}
	return false
}

// digitLetters are the digits commonly written for a letter. 2, 6, 8 and 9
// stay digits.
var digitLetters = strings.NewReplacer("0", "o", "1", "i", "3", "e", "4", "a", "5", "s", "7", "t")

func lettersForDigits(s string) string { return digitLetters.Replace(s) }
