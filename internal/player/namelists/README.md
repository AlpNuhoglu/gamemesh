# The bad-word lists for player names

The player service refuses a chosen name that carries a bad word
(`../namepolicy.go`). The words are in the four `.txt` files here, which the
service embeds when it is built. They are made by `scripts/namelists` and
committed; nothing is downloaded when the service is built, tested or run.

| File | A name is refused if |
|---|---|
| `anywhere.txt` | it contains one of these words |
| `anywhere-squeezed.txt` | it contains one of these once every run of the same letter is taken as one (`fuuuck`) |
| `whole.txt` | it is one of these words, with or without digits around it |
| `whole-squeezed.txt` | the same, with repeated letters taken as one |

Every reading is also tried with digits read as letters (`sh1t`), as before
the public lists.

## Where the words come from

| Source | Pinned commit | Licence | Languages taken |
|---|---|---|---|
| [List of Dirty, Naughty, Obscene, and Otherwise Bad Words](https://github.com/LDNOOBW/List-of-Dirty-Naughty-Obscene-and-Otherwise-Bad-Words), © 2012–2020 Shutterstock, Inc. | `5faf2ba` | [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/) | English, Turkish, German, Spanish, French, Italian, Portuguese, Dutch, Polish |
| [turkce-kufur-karaliste](https://github.com/ooguz/turkce-kufur-karaliste) by Özcan Oğuz | `56962ae` | [CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/) | Turkish |
| `hand/anywhere.txt`, `hand/whole.txt` | this repository | | words no public list has, and the list the service had before |

The lists here are an adaptation of those two: entries were rewritten as a
name could carry them (lower case, no marks, no spaces), sorted into the two
tiers, and some were removed. Because one source is share-alike, **the files
in this directory are licensed under
[CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/)**.

Lists in scripts a name cannot carry (Russian, Arabic and so on) are not
taken. A few Russian words as they are typed in Latin letters were added by
hand.

## How a word is placed

A name has no spaces, so a word has to be looked for inside it, and most bad
words are part of ordinary ones too (`anal` in `kanal`, `sik` in `klasik`).
Each word is therefore measured against everyday words: the 50,000 most
frequent words of each of the nine languages in film subtitles
([FrequencyWords](https://github.com/hermitdave/FrequencyWords), commit
`525f9b5`; measured against only, nothing of it is copied here).

- In no everyday word: **anywhere**.
- In some: **whole name only**, unless a person read those words, found
  them to be the same word again (`fucked`), and promoted it in
  `hand/anywhere.txt`.
- Shorter than four letters: whole name only.
- Looked for with repeated letters taken as one only if that refuses no
  everyday word that was let through before (`boobs` would refuse `bobs`).

That is for English and Turkish, whose lists were read word by word. The
lists of the other seven languages carry first names and ordinary words
(`anita`, `regina`, `peter`, `pesce`); from them only what the measuring can
vouch for is taken (five letters or more, in no everyday word, not an
everyday word itself) and the rest is left out. Their strongest words were
added by hand instead.

The measuring knows 50,000 words a language and no names of people or
places, so it is a floor, not a guarantee: `hand/whole.txt` and
`hand/exclude.txt` hold what it missed and a person caught.

## Changing the lists

Never edit the four list files. Edit `hand/`:

| File | For |
|---|---|
| `hand/anywhere.txt` | a word to refuse anywhere in a name |
| `hand/whole.txt` | a word to refuse only as the whole name |
| `hand/exclude.txt` | a word of a public list that is not to be refused at all |
| `hand/nosqueeze.txt` | a word that must not be looked for with repeated letters taken as one |

then, from the repository root:

```sh
go run ./scripts/namelists -report /tmp/namelists.tsv
go test ./internal/player ./scripts/namelists
```

The report says, for every word of every source, where it was placed, why,
and which everyday words contain it. The tests include one that no name the
game itself generates is refused, and examples of names that must and must
not pass.

The downloads are cached in the user's cache directory and checked against
SHA-256 sums pinned in `scripts/namelists/main.go`, so the same commit always
builds the same lists.
