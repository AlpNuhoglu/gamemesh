import { expect, test } from "vitest";
import vectors from "../../internal/ghosttag/testdata/validate_vectors.json";
import { Game } from "../src/game/game";
import { validateMove, type Prev } from "../src/game/predict";
import { parseCfg, type Clamp, type Snap } from "../src/net/protocol";

// What the replay is for (design document, section 17): a runner who turns
// hard is corrected about twice a second whatever the network, and each
// correction used to cost the distance run during one round trip. Here the
// client is the real Game; the server is the validation formula applied to
// its packets as they arrive, with a clamp at most every 400 ms; the network
// is a delay. Time is simulated one millisecond at a time, so a packet
// carries the last frame before it and a clamp lands when it arrives.
//
// It is a model of the mechanism, not a measurement of the game: the
// measurement with a browser and the real server is in docs/latency.md. It
// is also one key pattern. A turn every 600 ms meets the send timer and the
// clamp limit the same way every time; with other intervals the replay
// leaves larger corrections (design document, section 17), because the
// server can really be that far behind when it sends the clamp.

const cfg = parseCfg(vectors.cfg)!;
const CLAMP_INTERVAL_MS = 400; // the server's ClampInterval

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

// run plays `seconds` of a runner on the keyboard at 60 Hz: full speed, a
// 90° turn every 600 ms (a square of 156 units, inside the arena). oneWayMs
// is the delay in each direction. namesPacket is the server of today; false
// is a server from before the clamp carried seq.
function run(oneWayMs: number, namesPacket: boolean, seconds = 28): Result {
  const g = new Game("me", "room");
  g.onMessage(start, 0);
  const frameMs = 1000 / 60;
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
      const dir = (Math.floor(nextFrame / 600) * Math.PI) / 2;
      g.frame(nextFrame, nextFrame - lastFrame, { dx: Math.cos(dir), dy: Math.sin(dir), throttle: 1 });
      lastFrame = nextFrame;
      nextFrame += frameMs;
    }
    while (up.length > 0 && up[0]!.at <= ms) {
      const pk = up.shift()!;
      if (server === null) {
        server = { x: pk.x, y: pk.y, theta: 0, slack: cfg.slack_max };
      } else {
        const v = validateMove(cfg, server, pk, pk.at - lastArrival, "RUNNER", cfg.r0);
        server = { x: v.pos.x, y: v.pos.y, theta: v.theta, slack: v.slack };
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

test("with the replay a correction costs a few units, whatever the round trip", () => {
  for (const oneWayMs of [22, 45]) {
    const r = run(oneWayMs, true);
    // The corrections are still there: the replay does not remove them.
    expect(r.clamps).toBeGreaterThan(40);
    expect(p95(r.pulls)).toBeLessThan(6);
    expect(r.backward).toBe(0);
  }
});

test("without it the same runner is pulled back by the round trip (the control)", () => {
  // If these stop holding, the model no longer shows the problem and the
  // test above proves nothing.
  const near = run(22, false);
  expect(near.clamps).toBeGreaterThan(40);
  expect(p95(near.pulls)).toBeGreaterThan(12);
  const far = run(45, false);
  expect(p95(far.pulls)).toBeGreaterThan(30);
  expect(far.backward).toBeGreaterThan(20);
});
