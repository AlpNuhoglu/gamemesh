import { mkdirSync, writeFileSync } from "node:fs";
import { expect, test, type Browser, type BrowserContext, type Page } from "@playwright/test";
import { waitState } from "../e2e/helpers";
import { startProxy, type Net } from "./delayproxy";

// What the server's corrections do to the runner's own character, and how
// that depends on the network (docs/latency.md, "Corrections over a
// distance"; design document, section 17).
//
// Two pages play one match against each other per network setting. Each
// page reaches the gateway through its own delaying proxy (delayproxy.ts),
// so each player has its own round trip. Both pages hold the arrow keys in
// a square: one direction for 600 ms, then a 90° turn. That is hard on the
// runner's turn limit by construction; it is not a recording of real play.
//
// Every WebSocket frame is recorded in the page with the page's own clock,
// and the developer probe (?debug=1) gives how far each clamp moved the
// client's own state. Of each half the seconds 1 to 28 count, before the
// arena starts to shrink.
//
//   E2E_BASE_URL=http://127.0.0.1:8080 npm run corrections
//
// CORRECTIONS_NETS chooses the settings, one way in milliseconds, with an
// optional ±jitter: the default is "0,22,22j5,45" (round trips of 0, 44,
// 44 with ± 5 ms on each direction, and 90 ms). One match takes about two
// minutes.

const LEG_MS = 600;
const SQUARE = ["ArrowRight", "ArrowDown", "ArrowLeft", "ArrowUp"] as const;
const WINDOW_MS = [1_000, 28_000] as const;

type Frame = [t: number, raw: string];

interface Recording {
  rx: Frame[];
  tx: Frame[];
  corrected: { t: number; moved: number }[];
  roles: string[];
  frameMs: number;
  rtt: number | null;
}

function parseNets(spec: string): { label: string; net: Net }[] {
  return spec.split(",").map((s) => {
    const m = /^(\d+)(?:j(\d+))?$/.exec(s.trim());
    if (m === null) throw new Error(`CORRECTIONS_NETS: cannot read "${s}" (want e.g. 22 or 22j5)`);
    const net = { delayMs: Number(m[1]), jitterMs: Number(m[2] ?? 0) };
    const rt = 2 * net.delayMs;
    return { label: net.delayMs === 0 ? "none" : `${rt} ms${net.jitterMs > 0 ? `, ± ${net.jitterMs} each way` : ""}`, net };
  });
}

// record wraps WebSocket before the page's own code runs.
async function record(page: Page): Promise<void> {
  await page.addInitScript(() => {
    const rec: { rx: [number, string][]; tx: [number, string][] } = { rx: [], tx: [] };
    (window as unknown as { benchRec: typeof rec }).benchRec = rec;
    const now = () => performance.timeOrigin + performance.now();
    const W = window.WebSocket;
    window.WebSocket = class extends W {
      constructor(url: string | URL, protocols?: string | string[]) {
        super(url, protocols);
        this.addEventListener("message", (e) => {
          if (typeof e.data === "string") rec.rx.push([now(), e.data]);
        });
      }
      override send(d: string | ArrayBufferLike | Blob | ArrayBufferView): void {
        if (typeof d === "string") rec.tx.push([now(), d]);
        super.send(d);
      }
    };
  });
}

// drain takes what the page has recorded so far (the probe is bounded).
async function drain(page: Page, into: Recording): Promise<void> {
  const got = await page.evaluate(() => {
    const w = window as unknown as {
      benchRec: { rx: [number, string][]; tx: [number, string][] };
      ghosttagProbe: { corrected: { t: number; moved: number }[] };
    };
    return { rx: w.benchRec.rx.splice(0), tx: w.benchRec.tx.splice(0), corrected: w.ghosttagProbe.corrected.splice(0) };
  });
  into.rx.push(...got.rx);
  into.tx.push(...got.tx);
  into.corrected.push(...got.corrected);
}

/** Keys holds the square in one page until stopped. */
class Keys {
  private running = true;
  private readonly done: Promise<void>;

  constructor(page: Page) {
    this.done = (async () => {
      let held: string | null = null;
      const hold = async (key: string, ms: number) => {
        if (held !== key) {
          if (held !== null) await page.keyboard.up(held).catch(() => {});
          await page.keyboard.down(key).catch(() => {});
          held = key;
        }
        const until = Date.now() + ms;
        while (this.running && Date.now() < until) await page.waitForTimeout(Math.min(50, until - Date.now())).catch(() => {});
      };
      // Both players start along +x, so the hunter stays its distance away
      // and nobody is caught.
      await hold("ArrowRight", LEG_MS);
      for (let i = 0; this.running; i++) await hold(SQUARE[i % 4]!, LEG_MS);
      if (held !== null) await page.keyboard.up(held).catch(() => {});
    })();
  }

  async stop(): Promise<void> {
    this.running = false;
    await this.done;
  }
}

async function frameMs(page: Page): Promise<number> {
  return page.evaluate(
    () =>
      new Promise<number>((res) => {
        const t: number[] = [];
        const f = (ts: number) => {
          t.push(ts);
          if (t.length < 61) requestAnimationFrame(f);
          else res((t[60]! - t[0]!) / 60);
        };
        requestAnimationFrame(f);
      }),
  );
}

async function overlayRtt(page: Page): Promise<number | null> {
  const text = (await page.locator("pre.debug").textContent()) ?? "";
  const m = /rtt\s+([\d.]+) ms/.exec(text);
  return m === null ? null : Number(m[1]);
}

async function play(browser: Browser, base: URL, net: Net): Promise<Recording[]> {
  const proxies = await Promise.all([startProxy(base.hostname, Number(base.port), net), startProxy(base.hostname, Number(base.port), net)]);
  const contexts: BrowserContext[] = [];
  try {
    const pages: Page[] = [];
    const recs: Recording[] = [];
    for (const p of proxies) {
      // A context of its own: its own guest, and its own proxy.
      const ctx = await browser.newContext();
      contexts.push(ctx);
      const page = await ctx.newPage();
      await record(page);
      pages.push(page);
      recs.push({ rx: [], tx: [], corrected: [], roles: [], frameMs: 0, rtt: null });
      await page.goto(`http://127.0.0.1:${p.port}/play/?debug=1`);
    }
    for (const state of ["HALF_1_ACTIVE", "HALF_2_ACTIVE"]) {
      try {
        await Promise.all(pages.map((p) => waitState(p, state, 120_000)));
      } catch (e) {
        // Say where each page stands: "it never started" is not enough to go on.
        const where = await Promise.all(pages.map(async (p) => `${await p.locator("body").getAttribute("data-state", { timeout: 2_000 }).catch(() => "?")} [${((await p.locator("pre.debug").textContent({ timeout: 2_000 }).catch(() => "")) ?? "").replace(/\s+/g, " ")}]`));
        throw new Error(`${state} was not reached with ${net.delayMs} ms each way: ${where.join(" || ")}`, { cause: e });
      }
      for (const [i, p] of pages.entries()) recs[i]!.roles.push((await p.locator("body").getAttribute("data-role")) ?? "");
      const keys = pages.map((p) => new Keys(p));
      // Until the half is over in both pages, collecting as it goes.
      for (;;) {
        await pages[0]!.waitForTimeout(5_000);
        for (const [i, p] of pages.entries()) await drain(p, recs[i]!);
        const now = await Promise.all(pages.map((p) => p.locator("body").getAttribute("data-state")));
        if (now.every((s) => s !== state)) break;
        if (state === "HALF_1_ACTIVE") for (const [i, p] of pages.entries()) recs[i]!.rtt = await overlayRtt(p);
      }
      await Promise.all(keys.map((k) => k.stop()));
    }
    await Promise.all(pages.map((p) => waitState(p, "FINISHED", 60_000).catch(() => {})));
    for (const [i, p] of pages.entries()) {
      await drain(p, recs[i]!);
      recs[i]!.frameMs = await frameMs(p);
    }
    return recs;
  } finally {
    await Promise.all(contexts.map((c) => c.close()));
    await Promise.all(proxies.map((p) => p.close()));
  }
}

interface Msg {
  t?: string;
  state?: string;
  seq?: number;
  x?: number;
  y?: number;
}

function data(raw: string): Msg {
  try {
    const m = JSON.parse(raw) as { data?: Msg };
    return m.data ?? {};
  } catch {
    return {};
  }
}

function pct(v: number[], p: number): number | null {
  if (v.length === 0) return null;
  const s = [...v].sort((a, b) => a - b);
  return Math.round(s[Math.min(s.length - 1, Math.floor(p * s.length))]! * 100) / 100;
}

interface RoleSummary {
  seconds: number;
  clamps: number;
  clampsPerMin: number;
  clampsWithSeq: number;
  movedP50: number | null;
  movedP95: number | null;
  movedMax: number | null;
  /** Packets that report a move against the direction of the one before. */
  backwardPackets: number;
  /** The length of the path the role's own packets report, in units. */
  pathUnits: number;
  /** The opponent's packets as this role's page received them, ms apart. */
  gapP50: number | null;
  gapP99: number | null;
  gapMax: number | null;
  gapsOver100: number;
}

function summarise(recs: Recording[]): Record<string, RoleSummary> {
  const acc: Record<string, { seconds: number; clamps: number; withSeq: number; moved: number[]; backward: number; path: number; gaps: number[] }> = {};
  for (const r of recs) {
    const rx = r.rx.map(([t, raw]) => [t, data(raw)] as const);
    const tx = r.tx.map(([t, raw]) => [t, data(raw)] as const);
    const snaps = rx.filter(([, d]) => d.t === "snap");
    const seen = new Set<string>();
    let half = 0;
    for (const [i, [t0, d]] of snaps.entries()) {
      if ((d.state !== "HALF_1_ACTIVE" && d.state !== "HALF_2_ACTIVE") || seen.has(d.state)) continue;
      seen.add(d.state);
      const role = r.roles[half++] ?? "";
      // A half that ends early (a capture) ends the window too.
      const end = snaps.slice(i + 1).find(([, s]) => s.state !== d.state)?.[0] ?? Infinity;
      const from = t0 + WINDOW_MS[0];
      const to = Math.min(t0 + WINDOW_MS[1], end);
      if (to <= from) continue;
      const inWin = (t: number) => t >= from && t <= to;
      const a = (acc[role] ??= { seconds: 0, clamps: 0, withSeq: 0, moved: [], backward: 0, path: 0, gaps: [] });
      a.seconds += (to - from) / 1000;
      const clamps = rx.filter(([t, m]) => m.t === "clamp" && inWin(t));
      a.clamps += clamps.length;
      a.withSeq += clamps.filter(([, m]) => m.seq !== undefined).length;
      a.moved.push(...r.corrected.filter((c) => inWin(c.t)).map((c) => c.moved));
      const pos = tx.filter(([t, m]) => m.t === "pos" && inWin(t)).map(([, m]) => m);
      for (let k = 1; k < pos.length; k++) a.path += Math.hypot(pos[k]!.x! - pos[k - 1]!.x!, pos[k]!.y! - pos[k - 1]!.y!);
      for (let k = 2; k < pos.length; k++) {
        const d1 = { x: pos[k - 1]!.x! - pos[k - 2]!.x!, y: pos[k - 1]!.y! - pos[k - 2]!.y! };
        const d2 = { x: pos[k]!.x! - pos[k - 1]!.x!, y: pos[k]!.y! - pos[k - 1]!.y! };
        const n1 = Math.hypot(d1.x, d1.y);
        const n2 = Math.hypot(d2.x, d2.y);
        if (n1 > 2 && n2 > 2 && (d1.x * d2.x + d1.y * d2.y) / (n1 * n2) < -0.3) a.backward++;
      }
      const seenPos = rx.filter(([t, m]) => m.t === "pos" && inWin(t)).map(([t]) => t);
      for (let k = 1; k < seenPos.length; k++) a.gaps.push(seenPos[k]! - seenPos[k - 1]!);
    }
  }
  const out: Record<string, RoleSummary> = {};
  for (const [role, a] of Object.entries(acc)) {
    out[role] = {
      seconds: Math.round(a.seconds * 10) / 10,
      clamps: a.clamps,
      clampsPerMin: Math.round((a.clamps * 600) / a.seconds) / 10,
      clampsWithSeq: a.withSeq,
      movedP50: pct(a.moved, 0.5),
      movedP95: pct(a.moved, 0.95),
      movedMax: pct(a.moved, 1),
      backwardPackets: a.backward,
      pathUnits: Math.round(a.path),
      gapP50: pct(a.gaps, 0.5),
      gapP99: pct(a.gaps, 0.99),
      gapMax: pct(a.gaps, 1),
      gapsOver100: a.gaps.filter((g) => g > 100).length,
    };
  }
  return out;
}

test("corrections of the runner's own character, by network", async ({ browser }) => {
  const baseURL = process.env.E2E_BASE_URL;
  expect(baseURL, "set E2E_BASE_URL to a stack whose gateway serves the built client, e.g. http://127.0.0.1:8080").toBeTruthy();
  const base = new URL(baseURL!);
  const nets = parseNets(process.env.CORRECTIONS_NETS ?? "0,22,22j5,45");

  const rows: { network: string; oneWayMs: number; jitterMs: number; frameMs: number[]; rttMs: (number | null)[]; roles: Record<string, RoleSummary> }[] = [];
  for (const { label, net } of nets) {
    const recs = await play(browser, base, net);
    // The numbers are only comparable at the display rate the document
    // states (see the latency bench).
    for (const r of recs) expect(r.frameMs, "the browser is not drawing at 60 Hz (is the machine on low battery?)").toBeLessThan(20);
    const roles = summarise(recs);
    rows.push({ network: label, oneWayMs: net.delayMs, jitterMs: net.jitterMs, frameMs: recs.map((r) => Math.round(r.frameMs * 100) / 100), rttMs: recs.map((r) => r.rtt), roles });
    const run = roles["RUNNER"];
    console.log(
      `${label.padEnd(24)} rtt ${recs.map((r) => r.rtt ?? "-").join("/")} ms | runner: ${run?.clamps ?? 0} clamps (${run?.clampsPerMin ?? 0}/min, ${run?.clampsWithSeq ?? 0} with seq), moved p50 ${run?.movedP50} p95 ${run?.movedP95} max ${run?.movedMax}, backward ${run?.backwardPackets}, ran ${run?.pathUnits} units in ${run?.seconds} s | hunter: ${roles["HUNTER"]?.clamps ?? 0} clamps`,
    );
  }
  mkdirSync("bench-out", { recursive: true });
  writeFileSync("bench-out/corrections.json", JSON.stringify({ baseURL, legMs: LEG_MS, windowMs: WINDOW_MS, rows }, null, 2));
  for (const r of rows) {
    const run = r.roles["RUNNER"];
    expect(run?.seconds ?? 0, `${r.network}: no runner time was recorded`).toBeGreaterThan(20);
    // A runner that is not corrected because it is not moving is not a result.
    expect((run?.pathUnits ?? 0) / (run?.seconds ?? 1), `${r.network}: the runner hardly moved`).toBeGreaterThan(200);
  }
});
