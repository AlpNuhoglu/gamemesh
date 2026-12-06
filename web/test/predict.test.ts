import { describe, expect, test } from "vitest";
import vectors from "../../internal/ghosttag/testdata/validate_vectors.json";
import { turnCost, validateMove, wrapPi, Predictor, type Step } from "../src/game/predict";
import { parseCfg, type Role } from "../src/net/protocol";

// The golden vectors of the movement validation (section 3.5): the Go side
// generates them from its own validateMove; this runs every case through the
// TypeScript port and compares every number.

const cfg = parseCfg(vectors.cfg);
const TOL = 1e-9;

describe("golden vectors", () => {
  test("the vector file's cfg has every snap.cfg field", () => {
    expect(cfg).not.toBeNull();
    expect(vectors.cases.length).toBeGreaterThan(40);
  });

  for (const c of vectors.cases) {
    test(c.name, () => {
      // The allowance's cap is the file's own: it is not in snap.cfg.
      const prev = { ...c.in.prev, turnSlack: c.in.prev.turn_slack };
      const out = validateMove(cfg!, prev, c.in.raw, c.in.dt_ms, c.in.role as Role, c.in.r, vectors.turn_slack_max);
      expect(Math.abs(out.pos.x - c.out.pos.x)).toBeLessThanOrEqual(TOL);
      expect(Math.abs(out.pos.y - c.out.pos.y)).toBeLessThanOrEqual(TOL);
      expect(Math.abs(out.theta - c.out.theta)).toBeLessThanOrEqual(TOL);
      expect(Math.abs(out.slack - c.out.slack)).toBeLessThanOrEqual(TOL);
      expect(Math.abs(out.turnSlack - c.out.turn_slack)).toBeLessThanOrEqual(TOL);
      expect(out.clamped).toBe(c.out.clamped);
    });
  }
});

describe("wrapPi", () => {
  test("rounds half to even like math.Remainder", () => {
    expect(wrapPi(Math.PI)).toBeCloseTo(Math.PI, 12);
    expect(wrapPi(3 * Math.PI)).toBeCloseTo(-Math.PI, 12);
    expect(wrapPi(-Math.PI)).toBeCloseTo(-Math.PI, 12);
    expect(wrapPi(2 * Math.PI + 0.5)).toBeCloseTo(0.5, 12);
  });
});

describe("Predictor", () => {
  test("predicts with no slack: a step is at most the speed times the time", () => {
    const p = new Predictor();
    p.reset(0, 0, 0);
    // Full throttle straight ahead for one dt_max: the distance is v * dt and
    // no slack is added on top.
    p.step(cfg!, { dx: 1, dy: 0, throttle: 1 }, 40, "HUNTER", cfg!.r0);
    expect(p.x).toBeCloseTo((cfg!.v_hunter * 40) / 1000, 9);
    p.step(cfg!, { dx: 1, dy: 0, throttle: 1 }, 40, "HUNTER", cfg!.r0);
    expect(p.x).toBeCloseTo((2 * cfg!.v_hunter * 40) / 1000, 9);
  });

  test("predicts with no slack: a turning runner pays for the turn in distance", () => {
    // A hard turn: the request is v * dt long, every radian turned costs
    // turnCost units of it, and with no slack the step is what is left. The
    // cost per radian is the same in a 40 ms step and in a 60 Hz frame.
    expect(turnCost(cfg!)).toBeCloseTo((260 * 0.45 * 0.04) / Math.PI, 12);
    for (const dtMs of [40, 1000 / 60]) {
      const p = new Predictor();
      p.reset(0, 0, 0);
      p.step(cfg!, { dx: 0, dy: 1, throttle: 1 }, dtMs, "RUNNER", cfg!.r0);
      const turn = (cfg!.omega_max * dtMs) / 1000;
      expect(Math.hypot(p.x, p.y)).toBeCloseTo((cfg!.v_runner * dtMs) / 1000 - turnCost(cfg!) * turn, 9);
      expect(p.theta).toBeCloseTo(turn, 9);
    }
  });

  test("predicts with no turn allowance: a turn is never more than the time allows", () => {
    // The server keeps unused turn for a later packet; the client does not
    // count on it, however long it has been running straight.
    const p = new Predictor();
    p.reset(0, 0, 0);
    for (let i = 0; i < 10; i++) p.step(cfg!, { dx: 1, dy: 0, throttle: 1 }, 40, "RUNNER", cfg!.r0);
    p.step(cfg!, { dx: 0, dy: 1, throttle: 1 }, 40, "RUNNER", cfg!.r0);
    expect(p.theta).toBeCloseTo(cfg!.omega_max * 0.04, 12);
  });

  test("a clamp moves the state at once and the drawing smoothly", () => {
    const p = new Predictor();
    p.reset(10, 0, 0);
    p.correct(0, 0, 0, 1000);
    expect(p.x).toBe(0);
    // Right at the clamp the drawing is still where it was: no teleport.
    expect(p.drawn(1000).x).toBeCloseTo(10, 9);
    const mid = p.drawn(1050).x;
    expect(mid).toBeGreaterThan(0);
    expect(mid).toBeLessThan(10);
    expect(p.drawn(5000).x).toBe(0);
  });

  // A runner turning hard: what each step does depends on the heading the
  // one before left, so the order of the steps and the place they start
  // from both show in the result.
  const turning: Step[] = [
    { input: { dx: 0, dy: 1, throttle: 1 }, dtMs: 16, role: "RUNNER", r: cfg!.r0 },
    { input: { dx: 0, dy: 1, throttle: 1 }, dtMs: 17, role: "RUNNER", r: cfg!.r0 },
    { input: { dx: -1, dy: 0, throttle: 0.5 }, dtMs: 33, role: "RUNNER", r: cfg!.r0 },
  ];

  test("a clamp with steps: they are taken again from the server's position, in order", () => {
    const p = new Predictor();
    p.reset(50, 50, 1);
    p.correct(10, -4, 0.2, 1000, cfg!, turning);

    const want = new Predictor();
    want.reset(10, -4, 0.2);
    for (const s of turning) want.step(cfg!, s.input, s.dtMs, s.role, s.r);
    expect([p.x, p.y, p.theta]).toEqual([want.x, want.y, want.theta]);
    // The steps moved it: this is not the server's position.
    expect(Math.hypot(p.x - 10, p.y + 4)).toBeGreaterThan(5);
    // In the other order the same steps end somewhere else.
    const reversed = new Predictor();
    reversed.reset(10, -4, 0.2);
    for (const s of [...turning].reverse()) reversed.step(cfg!, s.input, s.dtMs, s.role, s.r);
    expect(Math.hypot(p.x - reversed.x, p.y - reversed.y)).toBeGreaterThan(0.01);
  });

  test("a clamp with steps: the drawing starts where it was and ends on the replayed state", () => {
    const p = new Predictor();
    p.reset(50, 50, 1);
    p.correct(10, -4, 0.2, 1000, cfg!, turning);
    expect(p.drawn(1000).x).toBeCloseTo(50, 9);
    expect(p.drawn(1000).y).toBeCloseTo(50, 9);
    expect(p.drawn(5000)).toEqual({ x: p.x, y: p.y });
  });

  test("a clamp with steps: the correction is how far the state ended from where it was", () => {
    const p = new Predictor();
    p.reset(0, 0, 0);
    const ahead: Step = { input: { dx: 1, dy: 0, throttle: 1 }, dtMs: 40, role: "HUNTER", r: cfg!.r0 };
    p.step(cfg!, ahead.input, ahead.dtMs, ahead.role, ahead.r);
    // The server agrees with where the step started: after the replay the
    // character is where it already was.
    p.correct(0, 0, 0, 1000, cfg!, [ahead]);
    expect(p.x).toBeCloseTo((cfg!.v_hunter * 40) / 1000, 9);
    expect(p.lastCorrection).toBeCloseTo(0, 9);
    // Without the step it is moved back by the whole step.
    p.correct(0, 0, 0, 2000);
    expect(p.lastCorrection).toBeCloseTo((cfg!.v_hunter * 40) / 1000, 9);
  });
});
