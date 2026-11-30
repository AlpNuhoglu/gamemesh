package ghosttag

// How long a runner lasts against the bot hunter: the measurement behind
// the spawn points, BotHunterReaction and BotLeadMax, kept as a test.
//
// What is real: every half is played by a room (newRoom) in HALF_1_ACTIVE
// of a bot match. The bot hunter is stepped by the room's own tick
// (stepBot: the bot brain with its reaction delay and lead, through
// validateMove); the runner's packets go through handlePos, the entry
// point of a human's packets; the capture check, the shrinking arena,
// keepInArena and the end of the half by time are the room's. The spawn
// points are the room's placeAtSpawn. The settings come from Config only.
//
// What is modelled: the runner. A human runner sees the hunter only as a
// trail TrailDelay late (section 3.3), so every runner model is given the
// hunter's position through delayedSight on the bot's ring with that delay,
// never the live one, and its own validated position. One model is the
// game's own bot runner brain (botRunner, with the plan radius the room
// gives it), sending its targets as a human's packets.
//
// The noisy human's parameters (when it starts, how often it decides, how
// far off it aims, how often it hesitates) are invented. The test guards
// the shape of the outcome the owner chose; it does not predict how real
// players will do.
//
// What is not here: the network (no jitter, no loss; the runner's packet
// and the bot's step share each 40 ms tick, the packet first), the
// client's prediction and its look-ahead at the shrinking wall, and the
// half in which a human hunts the bot runner.
//
// TestTuningShape and TestTuningOldSettingsCatchAtOnce run in the normal
// suite. TestTuningGrid prints the full table, tab-separated, for a grid of
// settings (spawn points x bot reaction x bot lead x bot hunter speed)
// against every model; it runs only with GHOSTTAG_SIM=1:
//
//	GHOSTTAG_SIM=1 go test -run TestTuningGrid -v ./internal/ghosttag/
//
// GHOSTTAG_SIM_RUNS sets the halves per cell for the randomised models
// (default 400, as in the owner's reference), GHOSTTAG_SIM_OUT a file to
// write the table to as well. At the default it takes about 25 s on 14
// cores (144 settings x 6 models); without -v the table is not shown, so
// use -v or GHOSTTAG_SIM_OUT.

import (
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// steer is a runner model's decision for its packet at elapsed seconds
// into the half: the direction it wants to go (the zero vector to stand),
// from its own motion, where it sees the hunter and the arena's radius.
type steer func(me motion, seen vec, radius, elapsed float64) vec

// runnerModel is one way of playing the runner.
type runnerModel struct {
	name string
	// random says the model draws from its random source; a model that
	// does not plays the same half for every seed.
	random bool
	// bot: the game's bot runner brain plays instead of a steer.
	bot bool
	new func(cfg *Config, rng *rand.Rand) steer
}

// alongWall is the direction along the wall, a little inwards, that keeps
// going the way the runner heads; head on, the way that leads away from
// what it sees.
func alongWall(me motion, seen vec) vec {
	tg := vec{-me.pos.Y, me.pos.X}.unit()
	side := tg.dot(polar(1, me.theta))
	if math.Abs(side) < 0.2 {
		side = tg.dot(me.pos.sub(seen))
	}
	if side < 0 {
		tg = tg.scale(-1)
	}
	return tg.sub(me.pos.unit().scale(0.3)).unit()
}

// runnerModels are the models of the owner's reference simulation, and the
// game's bot runner.
func runnerModels() []runnerModel {
	return []runnerModel{
		{name: "freezes", new: func(*Config, *rand.Rand) steer {
			return func(motion, vec, float64, float64) vec { return vec{} }
		}},
		{name: "slow start", new: func(*Config, *rand.Rand) steer {
			// Reacts after a second, then runs straight away from what it sees.
			return func(me motion, seen vec, _, e float64) vec {
				if e < 1 {
					return vec{}
				}
				return me.pos.sub(seen).unit()
			}
		}},
		{name: "panics", random: true, new: func(_ *Config, rng *rand.Rand) steer {
			// Reacts after half a second, then a new random direction every
			// 0.6 to 1.2 s.
			var dir vec
			next := 0.5
			return func(_ motion, _ vec, _, e float64) vec {
				if e < 0.5 {
					return vec{}
				}
				if e >= next {
					dir = polar(1, rng.Float64()*2*math.Pi)
					next = e + 0.6 + 0.6*rng.Float64()
				}
				return dir
			}
		}},
		{name: "flees, uses the wall", new: func(cfg *Config, _ *rand.Rand) steer {
			// Reacts after 0.4 s, runs away from what it sees, along the wall
			// when near it.
			band := botTurnRadius(cfg)
			return func(me motion, seen vec, radius, e float64) vec {
				if e < 0.4 {
					return vec{}
				}
				if me.pos.norm() > radius-band {
					return alongWall(me, seen)
				}
				return me.pos.sub(seen).unit()
			}
		}},
		{name: "the game's bot runner", random: true, bot: true},
		{name: "noisy human", random: true, new: noisyHuman},
	}
}

// noisyHuman is a player who knows what to do and does it imperfectly:
// starts after 0.3 to 0.9 s, decides anew every 0.25 to 0.4 s from what it
// sees then, aims up to about 25 degrees off, and on one decision in 20
// hesitates for 0.3 s. Every number here is invented.
func noisyHuman(cfg *Config, rng *rand.Rand) steer {
	band := botTurnRadius(cfg)
	startAt := 0.3 + 0.6*rng.Float64()
	var dir vec
	next, stopUntil := 0.0, 0.0
	return func(me motion, seen vec, radius, e float64) vec {
		if e < startAt || e < stopUntil {
			return vec{}
		}
		if e >= next {
			next = e + 0.25 + 0.15*rng.Float64()
			if rng.IntN(20) == 0 {
				stopUntil = e + 0.3
				return vec{}
			}
			want := me.pos.sub(seen).unit()
			if me.pos.norm() > radius-band {
				want = alongWall(me, seen)
			}
			dir = polar(1, math.Atan2(want.Y, want.X)+(rng.Float64()+rng.Float64()-1)*0.45)
		}
		return dir
	}
}

// halfOutcome is how a half against the bot hunter ended.
type halfOutcome struct {
	caught bool
	at     time.Duration // the half time of the capture
}

// playHalf plays the first half of a bot match, the bot hunting, with the
// runner played by m, and reports how it ended. The same seed plays the
// same half. It reports a failure with Errorf, not Fatalf: it runs on the
// goroutines of playHalves.
func playHalf(t testing.TB, cfg Config, m runnerModel, seed uint64) halfOutcome {
	r := newRoom(&cfg, "tuning", []string{"human"}, "bot", discard{}, discardCounts{}, rand.New(rand.NewPCG(seed, 1)), t0)
	r.setPresence(t0, "human", true)
	start := t0.Add(cfg.TCountdown)
	r.tick(start)
	if r.state != stateHalf1 || r.bot.role != roleHunter {
		t.Errorf("seed %d: the half did not start with the bot hunting (state %s)", seed, r.state)
		return halfOutcome{}
	}
	human, bot := r.byID["human"], r.bot
	rng := rand.New(rand.NewPCG(seed, 2))
	var dir steer
	brain := botRunner{cfg: &cfg, rng: rng}
	if !m.bot {
		dir = m.new(&cfg, rng)
	}
	hunterSpawn := spawnPoint(&cfg, roleHunter)
	for i := int64(1); r.state == stateHalf1; i++ {
		now := start.Add(time.Duration(i) * cfg.Tick)
		radius, elapsed := r.radius(now), r.elapsed(now)
		see := delayedSight(&bot.hist, now, cfg.TrailDelay, hunterSpawn) // what a human runner is shown
		var raw vec
		if m.bot {
			raw = brain.next(human.mot, now, botPlanRadius(&cfg, elapsed), see)
		} else if d := dir(human.mot, see(0), radius, elapsed.Seconds()); d != (vec{}) {
			raw = human.mot.pos.add(d.unit().scale(cfg.VRunner * cfg.Tick.Seconds()))
		} else {
			raw = human.mot.pos
		}
		r.handlePos(now, human.id, posPacket{seq: i, raw: raw}, now)
		if r.state != stateHalf1 {
			break
		}
		r.tick(now)
		if i > int64(cfg.THalf/cfg.Tick)+10 {
			t.Errorf("seed %d: the half did not end", seed)
			return halfOutcome{}
		}
	}
	if bot.tally.captured {
		return halfOutcome{caught: true, at: time.Duration(bot.tally.captureMs) * time.Millisecond}
	}
	return halfOutcome{}
}

// playHalves plays the halves of seeds 1..n, in parallel, in seed order.
func playHalves(t testing.TB, cfg Config, m runnerModel, n int) []halfOutcome {
	out := make([]halfOutcome, n)
	var wg sync.WaitGroup
	next := make(chan int)
	for w := 0; w < runtime.GOMAXPROCS(0); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for s := range next {
				out[s] = playHalf(t, cfg, m, uint64(s+1))
			}
		}()
	}
	for s := 0; s < n; s++ {
		next <- s
	}
	close(next)
	wg.Wait()
	return out
}

// shape is the outcome of many halves: the median capture time (a half
// without one counts as longer than any), and the shares caught in the
// first 5 s, from 5 to 30 s, from 30 s on, and never.
type shape struct {
	median                  time.Duration // -1: more than half were never caught
	early, mid, late, never float64
}

func shapeOf(outs []halfOutcome) shape {
	var s shape
	var times []time.Duration
	for _, o := range outs {
		switch {
		case !o.caught:
			s.never++
			times = append(times, math.MaxInt64)
		case o.at < 5*time.Second:
			s.early++
		case o.at < 30*time.Second:
			s.mid++
		default:
			s.late++
		}
		if o.caught {
			times = append(times, o.at)
		}
	}
	n := float64(len(outs))
	s.early, s.mid, s.late, s.never = s.early/n, s.mid/n, s.late/n, s.never/n
	sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
	s.median = times[len(times)/2]
	if s.median == math.MaxInt64 {
		s.median = -1
	}
	return s
}

func (s shape) String() string {
	med := "45+"
	if s.median >= 0 {
		med = fmt.Sprintf("%.1f", s.median.Seconds())
	}
	pc := func(f float64) string { return strconv.Itoa(int(math.Round(f * 100))) }
	return strings.Join([]string{med, pc(s.early), pc(s.mid), pc(s.late), pc(s.never)}, "\t")
}

// shapeHalves is the number of noisy-human halves the regression tests play:
// enough that the sampling noise of a share is about 1 percentage point
// (at 200 it was about 3, and the shape moved visibly between seed sets).
const shapeHalves = 1000

func modelNamed(t testing.TB, name string) runnerModel {
	for _, m := range runnerModels() {
		if m.name == name {
			return m
		}
	}
	t.Fatalf("no model %q", name)
	return runnerModel{}
}

// TestTuningShape guards the outcome the owner chose for a noisy human
// running from the bot hunter with the defaults: few caught in the
// opening, most caught in the middle of the half, some never. Bands, not
// exact numbers: a change that moves them is a change of the game's
// difficulty and needs the owner, not a new band.
func TestTuningShape(t *testing.T) {
	s := shapeOf(playHalves(t, DefaultConfig(), modelNamed(t, "noisy human"), shapeHalves))
	t.Logf("noisy human, defaults, %d halves: median %v, <5 s %.1f %%, 5-30 s %.1f %%, 30-45 s %.1f %%, never %.1f %%",
		shapeHalves, s.median, 100*s.early, 100*s.mid, 100*s.late, 100*s.never)
	assert.LessOrEqual(t, s.early, 0.25, "at most a quarter caught in the first 5 s")
	assert.GreaterOrEqual(t, s.median, 8*time.Second, "median capture at least 8 s")
	assert.LessOrEqual(t, s.median, 30*time.Second, "median capture at most 30 s")
	assert.NotEqual(t, time.Duration(-1), s.median, "most are caught")
	assert.GreaterOrEqual(t, s.never, 0.05, "at least 5 %% never caught")
	assert.LessOrEqual(t, s.never, 0.35, "at most 35 %% never caught")
}

// oldSettings are the settings before the tuning: the runner at (+225, 0),
// the hunter at (−225, 0), no reaction delay, a lead of 1 s.
func oldSettings() Config {
	c := DefaultConfig()
	c.RunnerSpawnX, c.HunterSpawnX = 225, -225
	c.BotHunterReaction = 0
	c.BotLeadMax = time.Second
	return c
}

// TestTuningOldSettingsCatchAtOnce: under the old settings the same
// simulation catches nearly every noisy human in the first 5 s. That is the
// problem the tuning fixes; if this fails, the simulation no longer shows
// it and TestTuningShape guards nothing.
func TestTuningOldSettingsCatchAtOnce(t *testing.T) {
	s := shapeOf(playHalves(t, oldSettings(), modelNamed(t, "noisy human"), shapeHalves))
	t.Logf("noisy human, old settings, %d halves: median %v, <5 s %.1f %%, never %.1f %%", shapeHalves, s.median, 100*s.early, 100*s.never)
	assert.GreaterOrEqual(t, s.early, 0.90, "at least 90 %% caught in the first 5 s")
	// The owner's measurement was about 3 s in; from the centre with the
	// old bot it is about 4.3 s, so this also tells the old spawn points
	// from the new ones.
	assert.LessOrEqual(t, s.median, 4*time.Second, "caught about 3 s in")
}

// TestTuningRunnerSeesTheTrail: a runner model is shown the hunter
// TrailDelay late: on its spawn point for the first TrailDelay of the half,
// although the bot hunter is moving, and after that where the bot was
// TrailDelay before. A slow bot hunter coming straight at a runner that
// stands makes that position exact: it has moved VHunter·Tick on every
// tick from the one that began the half.
func TestTuningRunnerSeesTheTrail(t *testing.T) {
	cfg := DefaultConfig()
	cfg.VHunter = 60 // 414 units to cover: about 7 s
	spawn := spawnPoint(&cfg, roleHunter)
	type look struct {
		at   time.Duration
		seen vec
	}
	var looks []look
	watcher := runnerModel{name: "watcher", new: func(*Config, *rand.Rand) steer {
		return func(_ motion, seen vec, _, e float64) vec {
			looks = append(looks, look{time.Duration(math.Round(e*1000)) * time.Millisecond, seen})
			return vec{}
		}
	}}
	out := playHalf(t, cfg, watcher, 1)
	require.True(t, out.caught)
	require.Greater(t, out.at, cfg.TrailDelay+time.Second)
	late := 0
	for _, l := range looks {
		if l.at < cfg.TrailDelay {
			require.Equal(t, spawn, l.seen, "at %v, before TrailDelay", l.at)
			continue
		}
		late++
		// At TrailDelay it sees the bot after its first step, at the tick
		// that began the half.
		want := spawn.X + cfg.VHunter*(l.at-cfg.TrailDelay+cfg.Tick).Seconds()
		require.InDelta(t, want, l.seen.X, 1e-6, "at %v", l.at)
		require.InDelta(t, 0, l.seen.Y, 1e-9, "at %v", l.at)
	}
	assert.Greater(t, late, 25, "a second and more of the trail was checked")
}

// TestTuningIsDeterministic: a seed plays the same half every time, for
// every model, and different seeds play different halves of a random one.
func TestTuningIsDeterministic(t *testing.T) {
	cfg := DefaultConfig()
	for _, m := range runnerModels() {
		for seed := uint64(1); seed <= 3; seed++ {
			assert.Equal(t, playHalf(t, cfg, m, seed), playHalf(t, cfg, m, seed), "%s, seed %d", m.name, seed)
		}
	}
	h := modelNamed(t, "noisy human")
	seen := map[halfOutcome]bool{}
	for seed := uint64(1); seed <= 10; seed++ {
		seen[playHalf(t, cfg, h, seed)] = true
	}
	assert.Greater(t, len(seen), 3, "the seeds play different halves")
}

// TestTuningGrid prints the table of the file's header. Every cell is the
// shape of shapeOf: median capture in seconds (45+: most never caught),
// then the percent caught in the first 5 s, from 5 to 30 s, from 30 s, and
// never.
func TestTuningGrid(t *testing.T) {
	longTests(t)
	runs := 400
	if v := os.Getenv("GHOSTTAG_SIM_RUNS"); v != "" {
		n, err := strconv.Atoi(v)
		require.NoError(t, err, "GHOSTTAG_SIM_RUNS")
		require.Positive(t, n, "GHOSTTAG_SIM_RUNS")
		runs = n
	}
	models := runnerModels()
	var b strings.Builder
	b.WriteString("spawn\trunner_x\thunter_x\treaction_ms\tlead_s\tv_hunter")
	for _, m := range models {
		for _, col := range []string{"median_s", "lt5s_pc", "5to30s_pc", "30to45s_pc", "never_pc"} {
			fmt.Fprintf(&b, "\t%s %s", m.name, col)
		}
	}
	b.WriteString("\n")
	base := DefaultConfig()
	for _, sp := range []struct {
		name           string
		runner, hunter float64
	}{{"as it was", 225, -225}, {"centre", 0, -450}} {
		for _, speed := range []float64{1, 0.9, 0.8} {
			for _, reaction := range []int{0, 150, 250, 350, 500, 750} {
				for _, lead := range []float64{1, 0.5, 0.25, 0} {
					cfg := DefaultConfig()
					cfg.RunnerSpawnX, cfg.HunterSpawnX = sp.runner, sp.hunter
					cfg.BotHunterReaction = ms(reaction)
					cfg.BotLeadMax = time.Duration(lead * float64(time.Second))
					cfg.VHunter = base.VHunter * speed
					fmt.Fprintf(&b, "%s\t%g\t%g\t%d\t%.2f\t%g", sp.name, sp.runner, sp.hunter, reaction, lead, cfg.VHunter)
					for _, m := range models {
						n := runs
						if !m.random {
							n = 1 // every seed plays the same half
						}
						fmt.Fprintf(&b, "\t%s", shapeOf(playHalves(t, cfg, m, n)))
					}
					b.WriteString("\n")
				}
			}
		}
	}
	fmt.Print(b.String())
	if path := os.Getenv("GHOSTTAG_SIM_OUT"); path != "" {
		require.NoError(t, os.WriteFile(path, []byte(b.String()), 0o600))
	}
}
