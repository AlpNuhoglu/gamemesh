import { expect, test } from "vitest";
import vectors from "../../internal/ghosttag/testdata/validate_vectors.json";
import { Game } from "../src/game/game";
import { validateMove, wrapPi, type MoveResult, type Prev, type Vec } from "../src/game/predict";
import { parseCfg, type Clamp, type Snap } from "../src/net/protocol";

// The runner's corrections, in a model (design document, sections 17 and
// 18). The client is the real Game; the server is the validation formula
// applied to its packets as they arrive, with a clamp at most every 400 ms;
// the network is a delay. Time is simulated one millisecond at a time, so a
// packet carries the last frame before it and a clamp lands when it arrives.
//
// Two things are shown. With the server's turn allowance, a client that
// turns frame by frame is not corrected at all. And when it is corrected
// anyway (here: by a server without the allowance), the replay keeps the
// correction from costing the distance run during a round trip.
//
// It is a model of the mechanism, not a measurement of the game: the
// measurement with a browser and the real server is in docs/latency.md. It
// is also one key pattern. A turn every 600 ms meets the send timer and the
// clamp limit the same way every time; with other intervals the replay
// leaves larger corrections (design document, section 17), because the
// server can really be that far behind when it sends the clamp.

const cfg = parseCfg(vectors.cfg)!;
const CLAMP_INTERVAL_MS = 400; // the server's ClampInterval
const TURN_SLACK_MAX = vectors.turn_slack_max; // the server's TurnSlackMax

const start: Snap = {
  t: "snap", state: "HALF_1_ACTIVE", sts: 0, rem_ms: cfg.t_half_ms, r: cfg.r0, cfg,
  players: [
    { id: "me", name: "Me", role: "RUNNER", connected: true, x: 0, y: 0, theta: 0 },
    { id: "them", name: "Them", role: "HUNTER", connected: true, x: -450, y: 0, theta: 0 },
  ],
};

interface Result {
  clamps: number;
  /** How far each clamp moved the character, sorted. */
  pulls: number[];
  /** Packets that report a move against the direction of the one before. */
  backward: number;
}

// The rule as it was before the turn allowance and the linear turn cost,
// for the runner: the turn limited by the step's own time, and the turn
// penalty a factor on the speed. It stands in for the side that has not
// been deployed yet while the other already has.
function oldRule(prev: Prev, raw: Vec, dtMs: number): MoveResult {
  const dx = raw.x - prev.x;
  const dy = raw.y - prev.y;
  const dist = Math.hypot(dx, dy);
  const dt = Math.max(0, Math.min(cfg.dt_max_ms, dtMs)) / 1000;
  if (dist < cfg.move_eps) {
    return { pos: { x: prev.x, y: prev.y }, theta: prev.theta, slack: Math.min(cfg.slack_max, prev.slack + cfg.v_runner * dt), turnSlack: 0, clamped: false };
  }
  const limit = cfg.omega_max * dt;
  const turn = Math.max(-limit, Math.min(limit, wrapPi(Math.atan2(dy, dx) - prev.theta)));
  const theta = wrapPi(prev.theta + turn);
  const budget = cfg.v_runner * (1 - (cfg.alpha * Math.abs(turn)) / Math.PI) * dt;
  const step = Math.min(dist, budget + prev.slack);
  const pos = { x: prev.x + step * Math.cos(theta), y: prev.y + step * Math.sin(theta) };
  const slack = Math.max(0, Math.min(cfg.slack_max, prev.slack + budget - step));
  return { pos, theta, slack, turnSlack: 0, clamped: Math.hypot(pos.x - raw.x, pos.y - raw.y) > 1e-6 };
}

interface Setup {
  /** The delay in each direction. */
  oneWayMs: number;
  /** False is a server from before the clamp carried seq. */
  namesPacket?: boolean;
  /** The server's turn allowance; 0 is a server from before it had one. */
  turnSlackMax?: number;
  /** The runner turns by 90° this often. */
  legMs?: number;
  frameMs?: number;
  /** A client from before the rule changed (it does replay). */
  oldClient?: boolean;
  /** A server from before the rule changed. */
  oldServer?: boolean;
}

// run plays 28 s of a runner on the keyboard: full speed, a 90° turn every
// legMs (at 600 ms a square of 156 units, inside the arena).
function run({ oneWayMs, namesPacket = true, turnSlackMax = TURN_SLACK_MAX, legMs = 600, frameMs = 1000 / 60, oldClient = false, oldServer = false }: Setup): Result {
  const seconds = 28;
  const g = new Game("me", "room");
  g.onMessage(start, 0);
  if (oldClient) {
    // The old client's step: the old rule per frame, with no slack.
    g.pred.step = function (c, input, dtMs) {
      const len = (Math.min(1, Math.max(0, input.throttle)) * c.v_runner * Math.max(0, Math.min(c.dt_max_ms, dtMs))) / 1000;
      const res = oldRule({ x: this.x, y: this.y, theta: this.theta, slack: 0 }, { x: this.x + input.dx * len, y: this.y + input.dy * len }, dtMs);
      const moved = res.pos.x !== this.x || res.pos.y !== this.y;
      this.x = res.pos.x;
      this.y = res.pos.y;
      this.theta = res.theta;
      return moved;
    };
  }
  let server: Prev | null = null;
  let lastArrival = 0;
  let lastClamp = -Infinity;
  const up: { at: number; seq: number; x: number; y: number }[] = [];
  const down: { at: number; msg: Clamp }[] = [];
  const res: Result = { clamps: 0, pulls: [], backward: 0 };
  let nextSend = cfg.send_ms;
  let nextFrame = frameMs;
  let lastFrame = 0;
  let p1: { x: number; y: number } | null = null;
  let p2: { x: number; y: number } | null = null;

  for (let ms = 1; ms <= seconds * 1000; ms++) {
    while (down.length > 0 && down[0]!.at <= ms) {
      const was = { x: g.pred.x, y: g.pred.y };
      g.onMessage(down.shift()!.msg, ms);
      res.pulls.push(Math.hypot(g.pred.x - was.x, g.pred.y - was.y));
      res.clamps++;
    }
    while (nextSend <= ms) {
      const pk = g.packet(nextSend)!;
      up.push({ at: nextSend + oneWayMs, seq: pk.seq, x: pk.x, y: pk.y });
      if (p1 !== null && p2 !== null) {
        const a = { x: p1.x - p2.x, y: p1.y - p2.y };
        const b = { x: pk.x - p1.x, y: pk.y - p1.y };
        const na = Math.hypot(a.x, a.y);
        const nb = Math.hypot(b.x, b.y);
        if (na > 2 && nb > 2 && (a.x * b.x + a.y * b.y) / (na * nb) < -0.3) res.backward++;
      }
      p2 = p1;
      p1 = { x: pk.x, y: pk.y };
      nextSend += cfg.send_ms;
    }
    while (nextFrame <= ms) {
      const dir = (Math.floor(nextFrame / legMs) * Math.PI) / 2;
      g.frame(nextFrame, nextFrame - lastFrame, { dx: Math.cos(dir), dy: Math.sin(dir), throttle: 1 });
      lastFrame = nextFrame;
      nextFrame += frameMs;
    }
    while (up.length > 0 && up[0]!.at <= ms) {
      const pk = up.shift()!;
      if (server === null) {
        server = { x: pk.x, y: pk.y, theta: 0, slack: cfg.slack_max, turnSlack: turnSlackMax };
      } else {
        const v: MoveResult = oldServer ? oldRule(server, pk, pk.at - lastArrival) : validateMove(cfg, server, pk, pk.at - lastArrival, "RUNNER", cfg.r0, turnSlackMax);
        server = { x: v.pos.x, y: v.pos.y, theta: v.theta, slack: v.slack, turnSlack: v.turnSlack };
        if (v.clamped && pk.at - lastClamp >= CLAMP_INTERVAL_MS) {
          lastClamp = pk.at;
          const msg: Clamp = { t: "clamp", x: round(server.x, 100), y: round(server.y, 100), theta: round(server.theta, 10000) };
          if (namesPacket) msg.seq = pk.seq;
          down.push({ at: pk.at + oneWayMs, msg });
        }
      }
      lastArrival = pk.at;
    }
  }
  res.pulls.sort((a, b) => a - b);
  return res;
}

function round(v: number, k: number): number {
  return Math.round(v * k) / k;
}

function p95(a: number[]): number {
  return a[Math.min(a.length - 1, Math.floor(0.95 * a.length))]!;
}

test("with the server's turn allowance a client that turns per frame is not corrected", () => {
  for (const oneWayMs of [0, 22, 45]) {
    for (const legMs of [450, 600, 709]) {
      for (const frameMs of [1000 / 60, 1000 / 144]) {
        const r = run({ oneWayMs, legMs, frameMs });
        expect(r.clamps, `${2 * oneWayMs} ms round trip, a turn every ${legMs} ms, ${Math.round(1000 / frameMs)} Hz`).toBe(0);
      }
    }
  }
});

test("without the allowance the same runner is corrected about twice a second (the control)", () => {
  // If this stops holding, the model no longer shows the problem and the
  // test above proves nothing.
  for (const oneWayMs of [0, 22, 45]) expect(run({ oneWayMs, turnSlackMax: 0 }).clamps).toBeGreaterThan(40);
});

test("a correction costs a few units with the replay, whatever the round trip", () => {
  for (const oneWayMs of [22, 45]) {
    const r = run({ oneWayMs, turnSlackMax: 0 });
    expect(r.clamps).toBeGreaterThan(40);
    expect(p95(r.pulls)).toBeLessThan(6);
    expect(r.backward).toBe(0);
  }
});

test("without the replay the same correction costs the round trip (the control)", () => {
  const near = run({ oneWayMs: 22, turnSlackMax: 0, namesPacket: false });
  expect(near.clamps).toBeGreaterThan(40);
  expect(p95(near.pulls)).toBeGreaterThan(12);
  const far = run({ oneWayMs: 45, turnSlackMax: 0, namesPacket: false });
  expect(p95(far.pulls)).toBeGreaterThan(30);
  expect(far.backward).toBeGreaterThan(20);
});

test("while only one side is deployed the runner is no worse off than before", () => {
  // A deploy rolls the server and the page out one after the other, and a
  // page that is already open keeps its old code. Measured against both
  // sides old, which is what was live before.
  for (const oneWayMs of [0, 22, 45]) {
    const before = run({ oneWayMs, oldClient: true, oldServer: true });
    expect(before.clamps).toBeGreaterThan(40);
    for (const mixed of [run({ oneWayMs, oldClient: true }), run({ oneWayMs, oldServer: true })]) {
      expect(mixed.clamps).toBeLessThanOrEqual(before.clamps);
      expect(sum(mixed.pulls)).toBeLessThanOrEqual(sum(before.pulls));
      expect(mixed.backward).toBeLessThanOrEqual(before.backward);
    }
  }
});

function sum(a: number[]): number {
  return a.reduce((x, y) => x + y, 0);
}
