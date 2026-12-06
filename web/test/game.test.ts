import { expect, test } from "vitest";
import vectors from "../../internal/ghosttag/testdata/validate_vectors.json";
import { Game } from "../src/game/game";
import { parseCfg, type Role, type RoomState, type Snap } from "../src/net/protocol";

// A match as the client plays it, driven by messages and times the test
// chooses.

const cfg = parseCfg(vectors.cfg)!;

function snap(state: RoomState, myRole: Role, remMs: number): Snap {
  const other: Role = myRole === "HUNTER" ? "RUNNER" : "HUNTER";
  const at = (r: Role) => (r === "HUNTER" ? { x: -225, y: 0, theta: 0 } : { x: 225, y: 0, theta: Math.PI });
  return {
    t: "snap", state, sts: 0, rem_ms: remMs, r: cfg.r0, cfg,
    players: [
      { id: "me", name: "Me", role: myRole, connected: true, ...at(myRole) },
      { id: "them", name: "Them", role: other, connected: true, ...at(other) },
    ],
  };
}

function pos(sts: number, x: number, y = 0) {
  return { t: "pos" as const, from: "them", sts, x, y, vx: 0, vy: 0 };
}

test("as RUNNER the hunter is never drawn live, only from trail_ms ago", () => {
  const g = new Game("me", "room");
  g.onMessage(snap("COUNTDOWN_1", "RUNNER", 2000), 0);
  expect(g.view(0)!.opponent).toBeNull(); // not even standing on its spawn
  g.onMessage(snap("HALF_1_ACTIVE", "RUNNER", cfg.t_half_ms), 2000);
  // The hunter moves +x one unit per 40 ms packet.
  for (let i = 1; i <= 100; i++) g.onMessage(pos(2000 + i * 40, -225 + i), 2000 + i * 40);
  const now = 2000 + 100 * 40;
  const v = g.view(now)!;
  expect(v.opponent).toBeNull();
  // The head is the hunter of trail_ms ago, not the newest packet (-125).
  expect(v.trail[0]!.x).toBeCloseTo(-225 + (now - cfg.trail_ms - 2000) / 40, 9);
  expect(v.hunterAt).toMatchObject({ x: v.trail[0]!.x, y: v.trail[0]!.y });
});

test("as RUNNER, before trail_ms into the half the hunter shows on its spawn point", () => {
  const g = new Game("me", "room");
  g.onMessage(snap("COUNTDOWN_1", "RUNNER", 2000), 0);
  g.onMessage(snap("HALF_1_ACTIVE", "RUNNER", cfg.t_half_ms), 2000);
  g.onMessage(pos(2040, -200), 2040);
  // 500 ms into the half: the hunter of 1500 ms before the half, at spawn.
  expect(g.view(2500)!.trail[0]).toMatchObject({ x: -225, y: 0 });
});

test("as HUNTER the runner is drawn live, interp_ms behind", () => {
  const g = new Game("me", "room");
  g.onMessage(snap("HALF_1_ACTIVE", "HUNTER", cfg.t_half_ms), 0);
  g.onMessage({ ...pos(1000, 225), from: "them" }, 1000);
  g.onMessage({ ...pos(1040, 235), from: "them" }, 1040);
  const v = g.view(1040 + cfg.interp_ms - 20)!; // render time 1020: half way
  expect(v.trail).toEqual([]);
  expect(v.opponent!.x).toBeCloseTo(230, 9);
  expect(v.opponent!.mode).toBe("interp");
});

test("own movement only in a half; packets carry an increasing seq", () => {
  const g = new Game("me", "room");
  g.onMessage(snap("COUNTDOWN_1", "HUNTER", 2000), 0);
  expect(g.frame(10, 16, { dx: 1, dy: 0, throttle: 1 })).toBe(false);
  expect(g.packet(10)).toBeNull();
  g.onMessage(snap("HALF_1_ACTIVE", "HUNTER", cfg.t_half_ms), 2000);
  expect(g.frame(2016, 16, { dx: 1, dy: 0, throttle: 1 })).toBe(true);
  const a = g.packet(2040)!;
  const b = g.packet(2080)!;
  expect(a.x).toBeCloseTo(-225 + (cfg.v_hunter * 16) / 1000, 9);
  expect(b.seq).toBe(a.seq + 1);
});

test("a clamp corrects the state, and the drawing glides", () => {
  const g = new Game("me", "room");
  g.onMessage(snap("HALF_1_ACTIVE", "HUNTER", cfg.t_half_ms), 0);
  g.onMessage({ t: "clamp", x: -200, y: 10, theta: 0 }, 100);
  expect(g.pred.x).toBe(-200);
  expect(g.view(100)!.me.x).toBeCloseTo(-225, 9);
});

// The replay after a clamp (section 3.1). The hunter runs along +x from its
// spawn point, one step per 16 ms frame; a packet reports the steps taken
// before it.
const right = { dx: 1, dy: 0, throttle: 1 };
const stride = (cfg.v_hunter * 16) / 1000;

function running(): { g: Game; a: number; b: number } {
  const g = new Game("me", "room");
  g.onMessage(snap("HALF_1_ACTIVE", "HUNTER", cfg.t_half_ms), 0);
  g.frame(16, 16, right);
  g.frame(32, 16, right);
  const a = g.packet(40)!.seq; // reports two steps
  g.frame(48, 16, right);
  g.frame(64, 16, right);
  g.frame(80, 16, right);
  const b = g.packet(80)!.seq; // reports five
  g.frame(96, 16, right); // the sixth is in no packet yet
  return { g, a, b };
}

test("a clamp that names a packet: the steps taken after that packet are replayed onto it", () => {
  // The server has the character 7 to the side after the first packet: the
  // four steps since are taken again from there.
  let { g, a, b } = running();
  g.onMessage({ t: "clamp", seq: a, x: -300, y: 7, theta: 0 }, 100);
  expect(g.pred.x).toBeCloseTo(-300 + 4 * stride, 9);
  expect(g.pred.y).toBeCloseTo(7, 9);

  // After the second packet: only the step no packet has reported.
  ({ g, a, b } = running());
  g.onMessage({ t: "clamp", seq: b, x: -300, y: 7, theta: 0 }, 100);
  expect(g.pred.x).toBeCloseTo(-300 + stride, 9);

  // A packet from before everything: all six.
  ({ g, a, b } = running());
  g.onMessage({ t: "clamp", seq: a - 1, x: -300, y: 7, theta: 0 }, 100);
  expect(g.pred.x).toBeCloseTo(-300 + 6 * stride, 9);
});

test("the replay takes each step with the input it had", () => {
  const g = new Game("me", "room");
  g.onMessage(snap("HALF_1_ACTIVE", "HUNTER", cfg.t_half_ms), 0);
  const first = g.packet(10)!.seq;
  // The controls hand over one object and change it from frame to frame.
  const held = { dx: 1, dy: 0, throttle: 1 };
  g.frame(16, 16, held);
  held.dx = 0;
  held.dy = 1;
  g.frame(32, 16, held);
  g.onMessage({ t: "clamp", seq: first, x: -300, y: 7, theta: 0 }, 100);
  expect(g.pred.x).toBeCloseTo(-300 + stride, 9);
  expect(g.pred.y).toBeCloseTo(7 + stride, 9);
});

test("the replay takes each step in the arena it was taken in", () => {
  // 40 s into the half the arena is 353 units and shrinking. The character
  // runs into its edge, kept inside the radius of half a second later
  // (leadMs); replayed from where it started, it ends where it was.
  const g = new Game("me", "room");
  const s = snap("HALF_1_ACTIVE", "HUNTER", 5000);
  s.players[0] = { ...s.players[0]!, x: -340, y: 0 };
  g.onMessage(s, 0);
  const first = g.packet(10)!.seq;
  for (let t = 16; t <= 160; t += 16) g.frame(t, 16, { dx: -1, dy: 0, throttle: 1 }, 500);
  const edge = g.pred.x;
  expect(edge).toBeCloseTo(-g.room.radius(160 + 500), 9);
  g.onMessage({ t: "clamp", seq: first, x: -340, y: 0, theta: Math.PI }, 200);
  expect(g.pred.x).toBeCloseTo(edge, 9);
  expect(g.pred.lastCorrection).toBeCloseTo(0, 9);
});

test("a clamp that names no packet is the position alone", () => {
  const { g } = running();
  g.onMessage({ t: "clamp", x: -300, y: 7, theta: 0 }, 100);
  expect([g.pred.x, g.pred.y]).toEqual([-300, 7]);
});

test("the replay reaches back one second", () => {
  const g = new Game("me", "room");
  g.onMessage(snap("HALF_1_ACTIVE", "HUNTER", cfg.t_half_ms), 0);
  const first = g.packet(10)!.seq;
  // Two seconds of steps, 20 ms apart, and no packet after the first.
  for (let t = 20; t <= 2000; t += 20) g.frame(t, 20, right);
  g.onMessage({ t: "clamp", seq: first, x: -400, y: 0, theta: 0 }, 2000);
  // The steps taken from 1000 to 2000 ms: 51 of the 100.
  expect(g.pred.x).toBeCloseTo(-400 + (51 * cfg.v_hunter * 20) / 1000, 9);
});

test("a new half starts with no steps to replay", () => {
  const { g, a } = running();
  g.onMessage(snap("ROLE_SWAP", "RUNNER", 3000), 200);
  g.onMessage(snap("HALF_2_ACTIVE", "RUNNER", cfg.t_half_ms), 3200);
  g.onMessage({ t: "clamp", seq: a - 1, x: 100, y: 7, theta: 0 }, 3300);
  expect([g.pred.x, g.pred.y]).toEqual([100, 7]);
});

test("back from DISCONNECT_GRACE the steps from before it are not replayed", () => {
  const { g, a } = running();
  g.onMessage(snap("DISCONNECT_GRACE", "HUNTER", 40000), 200);
  g.onMessage(snap("HALF_1_ACTIVE", "HUNTER", 40000), 1200);
  expect([g.pred.x, g.pred.y]).toEqual([-225, 0]); // where the server anchors
  g.onMessage({ t: "clamp", seq: a - 1, x: -300, y: 7, theta: 0 }, 1300);
  expect([g.pred.x, g.pred.y]).toEqual([-300, 7]);
});

test("the arena shrinks with the half's clock", () => {
  const g = new Game("me", "room");
  g.onMessage(snap("HALF_1_ACTIVE", "HUNTER", cfg.t_half_ms), 0);
  expect(g.view(cfg.t_half_ms - cfg.t_shrink_ms)!.radius).toBe(cfg.r0);
  expect(g.view(cfg.t_half_ms)!.radius).toBeCloseTo(cfg.r_min, 9);
});
