// Command namelists builds the bad-word lists the player service checks a
// chosen name against (internal/player/namelists), from public lists pinned
// to a commit and from what a person decided (hand/*.txt). See README.md in
// that directory for the sources and their licences.
//
//	go run ./scripts/namelists -report /tmp/namelists.tsv
//
// The public lists and the everyday words they are measured against are
// downloaded once into the cache directory; each is checked against a pinned
// SHA-256, so the same commit of this tool always builds the same lists.
// Nothing here runs in a build, a test or a service: the lists it writes are
// committed.
package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// pinned is a file of a public repository at one commit.
type pinned struct {
	name   string
	url    string
	sha256 string
}

const (
	ldnoobw = "https://raw.githubusercontent.com/LDNOOBW/List-of-Dirty-Naughty-Obscene-and-Otherwise-Bad-Words/5faf2ba42d7b1c0977169ec3611df25a3c08eb13/"
	ooguz   = "https://raw.githubusercontent.com/ooguz/turkce-kufur-karaliste/56962ae66c3160871e1b9a4ba70f94c90e5a64e5/"
	freq    = "https://raw.githubusercontent.com/hermitdave/FrequencyWords/525f9b560de45753a5ea01069454e72e9aa541c6/content/2018/"
)

// The lists. A person reviewed English and Turkish; the others are placed
// by measuring alone, with a longer shortest word (rules.go).
var lists = []struct {
	pinned
	reviewed bool
}{
	{pinned{"ldnoobw-en", ldnoobw + "en", "af851ecef1d5f212caba17339b12ac39cc2fef7d78c74876f67237644fcee8bd"}, true},
	{pinned{"ldnoobw-tr", ldnoobw + "tr", "6c7ae03baee0f3fdc22eed169030567669005dad9a1923e0b571c4bd4f2f2ab5"}, true},
	{pinned{"ooguz-tr", ooguz + "karaliste.txt", "0f5a05f52c414e07be8d67b1010979a901a974f573c7d47430f3cb5d3eace20b"}, true},
	{pinned{"ldnoobw-de", ldnoobw + "de", "ebe44d7772897390e27f7bec412fdcdf0efc294e4db157f8487c4cd8d4fabd55"}, false},
	{pinned{"ldnoobw-es", ldnoobw + "es", "073334261cc2e7c08339faefd2f19f9623e8240a0ac18fe2a26c368b897496ce"}, false},
	{pinned{"ldnoobw-fr", ldnoobw + "fr", "79763a705e08256b393952852bb63aa903f4485e0ef02f70735f5e50efff213c"}, false},
	{pinned{"ldnoobw-it", ldnoobw + "it", "d413f41018d58aa79d2c4809d0161f29ffd5652c4dc34c5b7b9ade680ee5599a"}, false},
	{pinned{"ldnoobw-pt", ldnoobw + "pt", "05ef524b0bb7f83f87257f6ec4dabf70e16b8bb6930f769fb93deaf608ff196d"}, false},
	{pinned{"ldnoobw-nl", ldnoobw + "nl", "8298ba0cdc3ca9a1989c349b8ad0148e4504c2804f2f2fb6c2f52bfb39c5ae71"}, false},
	{pinned{"ldnoobw-pl", ldnoobw + "pl", "98cf824e3692255645c5a72d5913f26fd4f20930f725683b4c96bb312ca5d9b3"}, false},
}

// The everyday words: the 50,000 most frequent words of each language in
// film subtitles. They are measured against and never copied.
var everydayWords = []pinned{
	{"everyday-en", freq + "en/en_50k.txt", "5351ff405b1126ef555791dd4d9798a48e3e9a501a9fc481a9da957752cfb458"},
	{"everyday-tr", freq + "tr/tr_50k.txt", "480192844e7fdfe9591bbf0b9cfbb96ed5751cfbba7024fd45d8cb7508e07d5c"},
	{"everyday-de", freq + "de/de_50k.txt", "d9e50546fd7e8b6fe6542a2b33c51d1331092b2a3916ec09f80d97856068705b"},
	{"everyday-es", freq + "es/es_50k.txt", "dcff3ad4316192f4dc4ff7d26e637c6ff314ef1ca0f3f720c5649018a71056c0"},
	{"everyday-fr", freq + "fr/fr_50k.txt", "f81f7c570b6433764da99aa30f4dfb08d81c5926301377b709af23a13b1f9596"},
	{"everyday-it", freq + "it/it_50k.txt", "bb96cdcb56d28342c1e909db6b2525448b7767136b7e86a2ccc649a1be66fc19"},
	{"everyday-pt", freq + "pt/pt_50k.txt", "f97704382f97273ff59488b1885e7ac90d20f81fd92e5fbad3e3ce43633f495c"},
	{"everyday-nl", freq + "nl/nl_50k.txt", "099bd0c27b514d54284360ad9ce2b4ef7b6903b22e848b67ab10f6aa2adb4baa"},
	{"everyday-pl", freq + "pl/pl_50k.txt", "50bf8d30d1ed4f5cedceb3e40e74d793ec6bec0f16d9f3dd0a2c9e313402e10f"},
}

func main() {
	out := flag.String("out", "internal/player/namelists", "the directory of the lists and of hand/")
	cache := flag.String("cache", "", "where downloads are kept (default: the user's cache directory)")
	report := flag.String("report", "", "write how every word was placed to this file (tab-separated)")
	flag.Parse()
	if err := run(*out, *cache, *report); err != nil {
		fmt.Fprintln(os.Stderr, "namelists:", err)
		os.Exit(1)
	}
}

func run(out, cache, report string) error {
	if cache == "" {
		dir, err := os.UserCacheDir()
		if err != nil {
			return err
		}
		cache = filepath.Join(dir, "gamemesh-namelists")
	}
	if err := os.MkdirAll(cache, 0o750); err != nil {
		return err
	}

	hand := Hand{}
	for name, into := range map[string]*map[string]bool{
		"anywhere.txt": &hand.Anywhere, "whole.txt": &hand.Whole, "exclude.txt": &hand.Exclude, "nosqueeze.txt": &hand.NoSqueeze,
	} {
		words, err := readHand(filepath.Join(out, "hand", name))
		if err != nil {
			return err
		}
		*into = words
	}
	for w := range hand.Anywhere {
		if hand.Whole[w] || hand.Exclude[w] {
			return fmt.Errorf("hand: %q is in anywhere.txt and in another file", w)
		}
	}
	for w := range hand.Whole {
		if hand.Exclude[w] {
			return fmt.Errorf("hand: %q is in whole.txt and in exclude.txt", w)
		}
	}

	// What a person added is a list of its own, reviewed by definition.
	sources := []Source{{Name: "hand", Reviewed: true, Entries: append(sortedKeys(hand.Anywhere), sortedKeys(hand.Whole)...)}}
	for _, l := range lists {
		lines, err := fetchLines(cache, l.pinned)
		if err != nil {
			return err
		}
		sources = append(sources, Source{Name: l.name, Reviewed: l.reviewed, Entries: lines})
	}
	var everyday []string
	for _, e := range everydayWords {
		lines, err := fetchLines(cache, e)
		if err != nil {
			return err
		}
		for _, line := range lines {
			// "word count"
			if w, ok := fold(strings.Fields(line)[0]); ok {
				everyday = append(everyday, w)
			}
		}
	}

	built, verdicts := classify(sources, everyday, hand)
	for name, words := range map[string][]string{
		"anywhere.txt": built.Anywhere, "anywhere-squeezed.txt": built.AnywhereSqueezed,
		"whole.txt": built.Whole, "whole-squeezed.txt": built.WholeSqueezed,
	} {
		if err := writeList(filepath.Join(out, name), words); err != nil {
			return err
		}
	}
	fmt.Printf("anywhere %d (squeezed %d), whole %d (squeezed %d), from %d words placed\n",
		len(built.Anywhere), len(built.AnywhereSqueezed), len(built.Whole), len(built.WholeSqueezed), len(verdicts))
	if report == "" {
		return nil
	}
	return writeReport(report, verdicts)
}

// fetchLines returns the non-empty lines of a pinned file, downloading it
// into the cache if it is not there. A file that does not have the pinned
// SHA-256 is an error, whether it was just downloaded or was in the cache.
func fetchLines(cache string, p pinned) ([]string, error) {
	path := filepath.Join(cache, p.name+".txt")
	data, err := os.ReadFile(path) //nolint:gosec // G304: a file of this tool's own cache
	if err != nil {
		if data, err = download(p.url); err != nil {
			return nil, fmt.Errorf("%s: %w", p.name, err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			return nil, err
		}
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != p.sha256 {
		return nil, fmt.Errorf("%s: SHA-256 is %s, pinned is %q (%s)", p.name, got, p.sha256, path)
	}
	var lines []string
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		if line := strings.TrimSpace(sc.Text()); line != "" {
			lines = append(lines, line)
		}
	}
	return lines, sc.Err()
}

func download(url string) ([]byte, error) {
	client := http.Client{Timeout: time.Minute}
	resp, err := client.Get(url) //nolint:gosec // G107: one of the pinned addresses above
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 16<<20))
}

// readHand reads a file of hand/: one word a line, already as a name would
// carry it (a to z), with an optional "# why" after it.
func readHand(path string) (map[string]bool, error) {
	data, err := os.ReadFile(path) //nolint:gosec // G304: a file of the repository
	if err != nil {
		return nil, err
	}
	words := map[string]bool{}
	for n, line := range strings.Split(string(data), "\n") {
		word, _, _ := strings.Cut(line, "#")
		if word = strings.TrimSpace(word); word == "" {
			continue
		}
		if folded, ok := fold(word); !ok || folded != word {
			return nil, fmt.Errorf("%s:%d: %q is not a word of %d to %d letters a to z", path, n+1, word, minWord, maxWord)
		}
		if words[word] {
			return nil, fmt.Errorf("%s:%d: %q is there twice", path, n+1, word)
		}
		words[word] = true
	}
	return words, nil
}

const listHeader = `# Made by scripts/namelists from public lists and hand/*.txt. Do not edit:
# change hand/*.txt and run the tool again. Sources and licences: README.md.
`

func writeList(path string, words []string) error {
	return os.WriteFile(path, []byte(listHeader+strings.Join(words, "\n")+"\n"), 0o600)
}

func writeReport(path string, verdicts []Verdict) error {
	var b strings.Builder
	b.WriteString("word\ttier\twhy\treviewed\teveryday\tsources\thits\tfound\tsqueezed\tsqueezed_found\n")
	for _, v := range verdicts {
		fmt.Fprintf(&b, "%s\t%s\t%s\t%t\t%t\t%s\t%d\t%s\t%t\t%s\n", v.Word, v.Tier, v.Why, v.Reviewed, v.Everyday,
			strings.Join(v.Sources, ","), v.Hits, strings.Join(v.Found, ","), v.Squeezed, strings.Join(v.SqueezedFound, ","))
	}
	return os.WriteFile(path, []byte(b.String()), 0o600)
}
