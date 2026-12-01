package ghosttag

import (
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The bot's acceptance criterion (section 1.5) is bot_clamp == 0 over whole
// bot matches with regular and irregular ticks. TestBotMatchHasNoClamp plays
// each case at one tick phase; whether the bot runner reaches the shrinking
// wall a fraction too late depends on where the ticks fall, so the cases
// here are played from many start offsets.

// The human's behaviours of TestBotMatchHasNoClamp.
type humanPlay int

const (
	humanStill humanPlay = iota // never sends
	humanChase                  // in the second half, chases the bot's position at top speed
	humanWall                   // in the first half, circles just inside the wall
)

func (p humanPlay) String() string { return [...]string{"still", "chase", "wall"}[p] }

// clampGaps are the tick patterns: steady, uneven, very uneven.
var clampGaps = [][]time.Duration{{ms(40)}, {ms(25), ms(55)}, {ms(10), ms(70)}}

func gapsName(g []time.Duration) string {
	var parts []string
	for _, d := range g {
		parts = append(parts, fmt.Sprint(d.Milliseconds()))
	}
	return strings.Join(parts, "-") + " ms"
}

// botClamps plays a whole bot match with cfg, its ticks offset from the
// half's start by offset and then spaced by gaps in turn, against the human
// behaviour given, and returns the bot clamps of each half.
func botClamps(t *testing.T, cfg Config, gaps []time.Duration, offset time.Duration, play humanPlay) (half1, half2 int) {
	t.Helper()
	h, now := botMatch(t, cfg)
	human := h.r.byID["human"]
	now = now.Add(offset)
	for i := 0; !h.r.finished(); i++ {
		now = now.Add(gaps[i%len(gaps)])
		switch {
		case play == humanChase && h.r.state == stateHalf2:
			h.send(now, human, h.r.bot.mot.pos.X, h.r.bot.mot.pos.Y)
		case play == humanWall && h.r.state == stateHalf1:
			p := human.mot.pos
			a := math.Atan2(p.Y, p.X) + 0.06
			edge := h.r.radius(now) - 5
			h.send(now, human, edge*math.Cos(a), edge*math.Sin(a))
		}
		st, before := h.r.state, h.obs[EventBotClamp]
		h.r.tick(now)
		if n := h.obs[EventBotClamp] - before; st == stateHalf1 {
			half1 += n
		} else {
			half2 += n
		}
		require.Less(t, i, 10000, "the match did not end")
	}
	return half1, half2
}

// TestBotPlanRadius: the bot runner plans with R(t) a quarter turn and a
// tick ahead; before that look-ahead reaches the shrink it is R0, as R(t)
// is, so nothing changes there.
func TestBotPlanRadius(t *testing.T) {
	c := DefaultConfig()
	ahead := botLookAhead(&c)
	quarter := math.Pi / (2 * 4.2) // s
	assert.Equal(t, time.Duration(quarter*float64(time.Second))+ms(40), ahead)
	assert.InDelta(t, 414, float64(ahead.Milliseconds()), 1)

	shrink := c.THalf - c.TShrink
	for _, e := range []time.Duration{0, time.Second, 20 * time.Second, shrink - ahead} {
		assert.Equal(t, c.R0, botPlanRadius(&c, e), "at %v", e)
		assert.Equal(t, arenaRadius(&c, e), botPlanRadius(&c, e), "at %v", e)
	}
	for _, e := range []time.Duration{shrink - ahead + ms(1), shrink, shrink + 5*time.Second, c.THalf - ahead} {
		assert.Equal(t, arenaRadius(&c, e+ahead), botPlanRadius(&c, e), "at %v", e)
		assert.Less(t, botPlanRadius(&c, e), arenaRadius(&c, e), "at %v", e)
	}
	assert.Equal(t, c.RMin, botPlanRadius(&c, c.THalf))

	still := DefaultConfig()
	still.RMin = still.R0 // no shrink
	for e := time.Duration(0); e <= still.THalf; e += time.Second {
		assert.Equal(t, still.R0, botPlanRadius(&still, e))
	}
}

// span is the offsets from a to b, both included.
func span(a, b int) []int {
	var out []int
	for o := a; o <= b; o++ {
		out = append(out, o)
	}
	return out
}

// botClampPhases are the start offsets (ms) at which TestBotClampScan found
// the bot runner clamped, in the second half, before it planned with
// botPlanRadius: with the runner spawning in the centre and the bot hunter
// reacting at once with a lead of 1 s (span(93, 127) of the wall case), and
// with the defaults (the still case is the same; the other offsets of the
// wall case).
var botClampPhases = []struct {
	gaps    []time.Duration
	play    humanPlay
	offsets []int
}{
	{[]time.Duration{ms(25), ms(55)}, humanStill, append(span(15, 39), span(95, 119)...)},
	{[]time.Duration{ms(25), ms(55)}, humanWall, append(span(93, 127), 11, 15, 26, 31, 70, 91, 150)},
}

// TestBotMatchHasNoClampAtAnyPhase plays the start offsets at which the bot
// runner used to be clamped: none is clamped now. The full scan, every
// offset of 0 to 159 ms, is TestBotClampScan.
func TestBotMatchHasNoClampAtAnyPhase(t *testing.T) {
	for _, tc := range botClampPhases {
		for _, o := range tc.offsets {
			t.Run(fmt.Sprintf("%s %s %dms", gapsName(tc.gaps), tc.play, o), func(t *testing.T) {
				t.Parallel()
				h1, h2 := botClamps(t, DefaultConfig(), tc.gaps, ms(o), tc.play)
				assert.Zero(t, h1+h2, "%d clamps in half 1, %d in half 2", h1, h2)
			})
		}
	}
}

// longTests is the switch for the long measurements of this package, the
// full bot clamp scan below and the tuning grid of tuning_test.go: set
// GHOSTTAG_SIM=1.
func longTests(t *testing.T) {
	t.Helper()
	if os.Getenv("GHOSTTAG_SIM") == "" {
		t.Skip("a long measurement, skipped unless GHOSTTAG_SIM=1")
	}
}

// TestBotClampScan plays every tick pattern and human behaviour from every
// start offset of 0 to 159 ms with DefaultConfig and prints, per cell, the
// offsets at which the bot was clamped; it fails on any clamp. About 1.2 s
// on 14 cores, 17 s with -race:
//
//	GHOSTTAG_SIM=1 go test -run TestBotClampScan -v ./internal/ghosttag/
func TestBotClampScan(t *testing.T) {
	longTests(t)
	const offsets = 160
	plays := []humanPlay{humanStill, humanChase, humanWall}
	type cell struct{ h1, h2 [offsets]int }
	cells := make([]cell, len(clampGaps)*len(plays))
	t.Run("matches", func(t *testing.T) {
		for gi, gaps := range clampGaps {
			for pi, play := range plays {
				c := &cells[gi*len(plays)+pi]
				t.Run(fmt.Sprintf("%s %s", gapsName(gaps), play), func(t *testing.T) {
					t.Parallel()
					for o := 0; o < offsets; o++ {
						c.h1[o], c.h2[o] = botClamps(t, DefaultConfig(), gaps, ms(o), play)
					}
				})
			}
		}
	})
	total := 0
	fmt.Println("gaps\thuman\tphases_clamped\tclamps_half1\tclamps_half2\toffsets_ms")
	for gi, gaps := range clampGaps {
		for pi, play := range plays {
			c := cells[gi*len(plays)+pi]
			n, c1, c2 := 0, 0, 0
			var at []string
			for o := 0; o < offsets; o++ {
				c1, c2 = c1+c.h1[o], c2+c.h2[o]
				if c.h1[o]+c.h2[o] > 0 {
					n++
					at = append(at, fmt.Sprint(o))
				}
			}
			total += c1 + c2
			fmt.Printf("%s\t%s\t%d/%d\t%d\t%d\t%s\n", gapsName(gaps), play, n, offsets, c1, c2, strings.Join(at, ","))
		}
	}
	assert.Zero(t, total, "bot clamps over the scan")
}
