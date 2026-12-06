package ghosttag

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The runner's turn limit with no floor on the time step (section 1.2,
// step 1), its allowance and the cost of a turn (steps 2 and 3), and the
// micro-movement rule.

// turnAtMax sends a runner rate packets in one second from an established
// motion, each asking for a point far off at a right angle to its heading,
// so every packet asks for more turn than it is allowed. It returns the
// total turn and the path length travelled.
func turnAtMax(t *testing.T, c *Config, rate int, slack float64) (turned, travelled float64) {
	t.Helper()
	m := motion{pos: vec{}, theta: 0, ts: t0, hasPrev: true, slack: slack}
	for k := 1; k <= rate; k++ {
		raw := m.pos.add(polar(1000, m.theta+math.Pi/2))
		next, _, err := validateMove(c, m, roleRunner, raw, t0.Add(time.Duration(k)*time.Second/time.Duration(rate)), noArena)
		require.NoError(t, err)
		turned += wrapPi(next.theta - m.theta)
		travelled += next.pos.dist(m.pos)
		m = next
	}
	return turned, travelled
}

// TestRunnerTurnPerSecondIsRateIndependent is the owner's acceptance
// criterion: from an established motion, the runner's largest turn in one
// second is exactly ω_max (4.2 rad) at 10, 25, 60 and 120 packets a second.
// The real intervals of a second add up to a second; with the old 20 ms
// floor it was 5.04 rad at 60 Hz and 10.08 at 120 Hz.
func TestRunnerTurnPerSecondIsRateIndependent(t *testing.T) {
	c := DefaultConfig()
	for _, rate := range []int{10, 25, 60, 120} {
		turned, _ := turnAtMax(t, &c, rate, c.SlackMax)
		t.Logf("runner, %3d Hz: %.4f rad turned in 1 s", rate, turned)
		assert.InDelta(t, c.OmegaMax, turned, 1e-9, "%d Hz", rate)
	}
}

// TestMicroMovementDoesNotTurnTheRunner: a runner heading along +x gets a
// packet 5e-4 away at a right angle, then 10 ms later a real step straight
// ahead. The first is standing still: no heading is derived from it, so the
// real step needs no turn and is not clipped. Deriving a heading from the
// noise would have thrown θ by 0.168 rad and clipped the real step, which
// may turn only 0.042 rad back in 10 ms.
func TestMicroMovementDoesNotTurnTheRunner(t *testing.T) {
	c := DefaultConfig()
	m := motion{pos: vec{}, theta: 0, ts: t0, hasPrev: true, slack: c.SlackMax}

	m, clipped, err := validateMove(&c, m, roleRunner, vec{0, 5e-4}, t0.Add(ms(40)), 500)
	require.NoError(t, err)
	assert.False(t, clipped)
	assert.Equal(t, vec{}, m.pos)
	assert.Equal(t, 0.0, m.theta)
	assert.Equal(t, t0.Add(ms(40)), m.ts)

	m, clipped, err = validateMove(&c, m, roleRunner, vec{10, 0}, t0.Add(ms(50)), 500)
	require.NoError(t, err)
	assert.False(t, clipped, "the real step is not turn-clipped")
	assert.Equal(t, 0.0, m.theta)
	assert.InDelta(t, 10, m.pos.X, 1e-12)
}

// TestMicroMovementThreshold: a displacement just over ε_hareket is
// processed normally, heading and all; what falls under it does not
// accumulate, because each request is an absolute position measured from
// the validated one.
func TestMicroMovementThreshold(t *testing.T) {
	c := DefaultConfig()
	m := motion{pos: vec{}, theta: 0, ts: t0, hasPrev: true, slack: c.SlackMax}

	next, _, err := validateMove(&c, m, roleRunner, vec{0, 1.1e-3}, t0.Add(ms(40)), 500)
	require.NoError(t, err)
	assert.InDelta(t, 4.2*0.04, next.theta, 1e-12, "a heading is derived, turn-limited")
	assert.InDelta(t, 1.1e-3, next.pos.norm(), 1e-12)

	// 4e-4 and 8e-4 from the start are ignored; 1.2e-3 is not.
	for i, x := range []float64{4e-4, 8e-4, 1.2e-3} {
		m, _, err = validateMove(&c, m, roleHunter, vec{x, 0}, t0.Add(time.Duration(i+1)*ms(40)), 500)
		require.NoError(t, err)
	}
	assert.InDelta(t, 1.2e-3, m.pos.X, 1e-15)
}

// TestRepeatedMicroMovementsAreNotClamps: a client jittering under ε_hareket
// around its position is neither moved nor told about a correction, and no
// clamp is counted.
func TestRepeatedMicroMovementsAreNotClamps(t *testing.T) {
	h := twoPlayers(t)
	start := h.started()
	p := h.runner()
	h.walk(start.Add(ms(40)), p, vec{225, 100}, 3)
	anchor := p.mot.pos
	clamps, told := h.obs[EventClamp], len(h.out.ofType("clamp"))

	for k := 1; k <= 20; k++ {
		jitter := polar(9e-4, float64(k))
		// 500 ms apart, past the clamp message interval, so a correction
		// would be told every time.
		h.send(start.Add(time.Second+time.Duration(k)*ms(500)), p, anchor.X+jitter.X, anchor.Y+jitter.Y)
	}

	assert.Equal(t, anchor, p.mot.pos)
	assert.Equal(t, clamps, h.obs[EventClamp])
	assert.Len(t, h.out.ofType("clamp"), told)
}

// TestMeasureBunchedTurn measures what a bunch of packets costs a runner
// whose turn allowance is empty (section 11): the allowance covers a tick
// and a half of turn, and a longer bunch still ends like this. A client runner turns at the maximum
// rate at 25 Hz: each position is one step of V_izin·0.04 along a heading
// ω_max·0.04 further round. Its packets 1-3 arrive as an 80 ms gap and then
// three 1 ms apart, then packets 4-6 arrive on time. The values asserted are
// the ones measured, so a change to the rule shows here.
func TestMeasureBunchedTurn(t *testing.T) {
	c := DefaultConfig()
	turn := c.OmegaMax * 0.04
	step := c.VRunner*0.04 - turnCost(&c)*turn
	client := []vec{{}}
	heading := 0.0
	for k := 1; k <= 6; k++ {
		heading += turn
		client = append(client, client[k-1].add(polar(step, heading)))
	}
	arrive := []time.Duration{0, ms(80), ms(81), ms(82), ms(160), ms(200), ms(240)}

	m := motion{pos: vec{}, theta: 0, ts: t0, hasPrev: true, slack: c.SlackMax}
	var off []float64
	clips := 0
	for k := 1; k <= 6; k++ {
		next, clipped, err := validateMove(&c, m, roleRunner, client[k], t0.Add(arrive[k]), noArena)
		require.NoError(t, err)
		if clipped {
			clips++
		}
		m = next
		off = append(off, m.pos.dist(client[k]))
		t.Logf("packet %d at %3d ms: clipped %-5v, %.4f units from the request, heading %.4f (client %.4f)",
			k, arrive[k]/time.Millisecond, clipped, off[k-1], m.theta, float64(k)*turn)
	}
	assert.Equal(t, 0.0, off[0], "the first, after the gap, is not clipped")
	assert.Positive(t, off[2], "the third of the bunch is clipped")
	t.Logf("clipped packets: %d of 6; off by %.4f after the bunch, %.4f after three on-time packets", clips, off[2], off[5])
}

// TestRunnerDistanceWhileTurningIsRateIndependent: a runner turning at the
// maximum rate travels the same distance in one second at every packet
// rate, with no slack to blur it: V − k·ω_max, where k is the cost of a
// radian (253.74 units). While the penalty was a factor on the speed of
// one step it depended on the rate, 260·(1 − α·ω_max/(π·rate)): 244.36 at
// 10 Hz, 253.74 at 25 Hz, 257.39 at 60 Hz, 258.70 at 120 Hz. A client that
// drew at 60 Hz and sent at 25 Hz therefore moved further in a turn than
// the server allowed its packets.
func TestRunnerDistanceWhileTurningIsRateIndependent(t *testing.T) {
	c := DefaultConfig()
	want := c.VRunner - turnCost(&c)*c.OmegaMax
	assert.InDelta(t, 253.74, want, 0.005)
	for _, rate := range []int{10, 25, 60, 120} {
		_, travelled := turnAtMax(t, &c, rate, 0)
		t.Logf("runner turning at the maximum, %3d Hz: %.2f units in 1 s", rate, travelled)
		assert.InDelta(t, want, travelled, 1e-9, "%d Hz", rate)
	}
}

// TestTurnAllowanceBoundsEveryWindow: with the allowance full, the largest
// turn in one second is ω_max + TurnSlackMax at every packet rate, and no
// more: the allowance is spent once and refills only with turn budget that
// goes unused, which a runner turning flat out never has.
func TestTurnAllowanceBoundsEveryWindow(t *testing.T) {
	c := DefaultConfig()
	for _, rate := range []int{10, 25, 60, 120} {
		m := motion{pos: vec{}, theta: 0, ts: t0, hasPrev: true, slack: c.SlackMax, turnSlack: c.TurnSlackMax}
		turned := 0.0
		for k := 1; k <= rate; k++ {
			raw := m.pos.add(polar(1000, m.theta+math.Pi/2))
			next, _, err := validateMove(&c, m, roleRunner, raw, t0.Add(time.Duration(k)*time.Second/time.Duration(rate)), noArena)
			require.NoError(t, err)
			turned += wrapPi(next.theta - m.theta)
			m = next
		}
		assert.InDelta(t, c.OmegaMax+c.TurnSlackMax, turned, 1e-9, "%d Hz", rate)
		assert.InDelta(t, 0, m.turnSlack, 1e-12, "%d Hz: nothing is left", rate)
	}
}

// TestTurnAllowanceFillsWithTimeOnly: a runner going straight is left the
// turn it did not use, up to the cap; packets that take no time add
// nothing, however many there are; standing still fills it too.
func TestTurnAllowanceFillsWithTimeOnly(t *testing.T) {
	c := DefaultConfig()
	m := motion{pos: vec{}, theta: 0, ts: t0, hasPrev: true}
	step := func(d time.Duration, raw vec) {
		t.Helper()
		next, _, err := validateMove(&c, m, roleRunner, raw, m.ts.Add(d), noArena)
		require.NoError(t, err)
		m = next
	}
	step(ms(40), vec{5, 0})
	assert.InDelta(t, c.OmegaMax*0.04, m.turnSlack, 1e-12, "one tick of unused turn")
	step(ms(40), vec{10, 0})
	assert.InDelta(t, c.TurnSlackMax, m.turnSlack, 1e-12, "capped")

	m.turnSlack = 0
	for k := 1; k <= 50; k++ {
		step(0, vec{10 + float64(k)*0.01, 0})
	}
	assert.Equal(t, 0.0, m.turnSlack, "fifty packets in no time earn no turn")

	step(ms(20), m.pos) // standing still
	assert.InDelta(t, c.OmegaMax*0.02, m.turnSlack, 1e-12)
	step(ms(200), m.pos)
	assert.InDelta(t, c.TurnSlackMax, m.turnSlack, 1e-12, "capped while standing too")
}

// framesToPackets plays a client the way the browser does: it moves once
// per frame with the validation's own rule and no slack or allowance of its
// own, and reports its position every tick. The server validates each
// report over the time since the last one. It returns how many reports were
// clipped and the server's motion at the end. The runner runs flat out and
// turns by a right angle every 600 ms.
func framesToPackets(t *testing.T, c *Config, frame time.Duration, seconds int) (clipped int, server motion) {
	t.Helper()
	client := motion{pos: vec{}, theta: 0, ts: t0, hasPrev: true}
	server = motion{pos: vec{}, theta: 0, ts: t0, hasPrev: true, slack: c.SlackMax, turnSlack: c.TurnSlackMax}
	nextSend := t0.Add(c.Tick)
	for now := t0.Add(frame); now.Before(t0.Add(time.Duration(seconds) * time.Second)); now = now.Add(frame) {
		for !nextSend.After(now.Add(-frame)) {
			m, clip, err := validateMove(c, server, roleRunner, client.pos, nextSend, noArena)
			require.NoError(t, err)
			if clip {
				clipped++
			}
			server = m
			nextSend = nextSend.Add(c.Tick)
		}
		dir := float64(now.Sub(t0)/(600*time.Millisecond)) * math.Pi / 2
		raw := client.pos.add(polar(c.VRunner*frame.Seconds(), dir))
		m, _, err := validateMove(c, motion{pos: client.pos, theta: client.theta, ts: client.ts, hasPrev: true}, roleRunner, raw, now, noArena)
		require.NoError(t, err)
		client = m
	}
	return clipped, server
}

// TestFramesAndPacketsAgree is what the allowance and the linear turn cost
// are for (section 18): a client that turns frame by frame and reports
// every 40 ms is not corrected, at any frame rate, and does not eat into
// the slack. Before, a packet that carried three frames asked for more turn
// than 40 ms allowed, and the turn penalty of a 40 ms packet was larger
// than that of its frames added up, which drained the slack and then
// clipped every turning packet.
func TestFramesAndPacketsAgree(t *testing.T) {
	c := DefaultConfig()
	for _, hz := range []int{30, 60, 120, 144} {
		frame := time.Second / time.Duration(hz)
		clipped, server := framesToPackets(t, &c, frame, 20)
		assert.Zero(t, clipped, "%d Hz: packets clipped", hz)
		// A packet may carry one frame more than its 40 ms and borrow that
		// frame's distance until the next one carries one fewer: the slack
		// swings by a frame's worth and does not run down.
		assert.Greater(t, server.slack, c.SlackMax-c.VRunner*frame.Seconds()-1e-6, "%d Hz: the slack is not being used up", hz)
	}
}

// turnHard runs p along +x for two packets (the first packet of a half may
// face anywhere) and then asks twice for a point at a right angle,
// which turns it flat out. It ends 160 ms after start.
func turnHard(h *harness, start time.Time, p *player) {
	h.walk(start.Add(ms(40)), p, vec{400, 0}, 2)
	h.walk(start.Add(ms(120)), p, vec{p.mot.pos.X, 400}, 2)
}

// TestTurnAllowanceIsFullAtSpawnAndAtTheSecondHalf: like the slack, the
// allowance starts every half full, whatever was left of it.
func TestTurnAllowanceIsFullAtSpawnAndAtTheSecondHalf(t *testing.T) {
	h := twoPlayers(t)
	start := h.started()
	for _, p := range h.r.players {
		assert.Equal(t, h.cfg.TurnSlackMax, p.mot.turnSlack, p.id)
	}
	runner := h.runner()
	turnHard(h, start, runner)
	require.Zero(t, runner.mot.turnSlack, "a hard turn spends it")

	h.r.tick(start.Add(h.cfg.THalf + h.cfg.TRoleSwap))
	require.Equal(t, stateHalf2, h.r.state)
	for _, p := range h.r.players {
		assert.Equal(t, h.cfg.TurnSlackMax, p.mot.turnSlack, p.id)
	}
}

// TestTurnAllowanceIsNotRefilledByADisconnect: dropping and coming back
// gives no turn for free, as it gives no distance.
func TestTurnAllowanceIsNotRefilledByADisconnect(t *testing.T) {
	h := twoPlayers(t)
	start := h.started()
	runner := h.runner()
	turnHard(h, start, runner)
	require.Zero(t, runner.mot.turnSlack)

	h.dropFor(runner.id, start.Add(ms(200)), 2*time.Second)
	require.True(t, h.r.active())
	assert.Zero(t, runner.mot.turnSlack)
}
