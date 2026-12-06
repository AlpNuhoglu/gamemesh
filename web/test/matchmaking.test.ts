import { beforeEach, describe, expect, test } from "vitest";
import { Api } from "../src/net/api";
import { Identity, STORAGE_KEY } from "../src/net/identity";
import { Matchmaker, type HoldResult } from "../src/net/matchmaking";
import { parseServer } from "../src/net/protocol";
import { GameSocket } from "../src/net/socket";
import { FakeWS, ManualTimers, MemoryKV, settle, type Call } from "./fakes";

// The queue hold of section 3.7, against a fake server whose answers the
// test releases one by one: what is sent, in what order, and how the hold
// ends.

const NOW = Date.now();

type Answer = number | "net";

/**
 * Server answers each request when the test says so. Every request waits in
 * pending until answer(path, status) releases the oldest one to that path.
 */
class Server {
  calls: Call[] = [];
  private waiting: { c: Call; resolve: (a: Answer) => void }[] = [];

  fetch = async (url: string, init?: RequestInit): Promise<Response> => {
    const headers = (init?.headers ?? {}) as Record<string, string>;
    const c: Call = { method: init?.method ?? "GET", url, body: undefined, auth: headers["Authorization"] };
    this.calls.push(c);
    const a = await new Promise<Answer>((resolve) => this.waiting.push({ c, resolve }));
    if (a === "net") throw new TypeError("network");
    const body = c.method === "GET" ? { queued: a === 200 } : a === 200 ? { status: "ok" } : { error: "not queued" };
    return new Response(JSON.stringify(body), { status: a === 200 || c.method !== "GET" ? (a as number) : 200 });
  };

  /** pending lists the requests not yet answered, as "METHOD path". */
  pending(): string[] {
    return this.waiting.map((w) => `${w.c.method} ${w.c.url}`);
  }

  async answer(what: string, a: Answer): Promise<void> {
    const i = this.waiting.findIndex((w) => `${w.c.method} ${w.c.url}` === what);
    if (i < 0) throw new Error(`nothing pending for ${what}; pending: ${this.pending().join(", ")}`);
    const [w] = this.waiting.splice(i, 1);
    w!.resolve(a);
    await settle();
  }

  said(): string[] {
    return this.calls.map((c) => `${c.method} ${c.url}`);
  }
}

const POST = "POST /api/v1/queue";
const DELETE = "DELETE /api/v1/queue";

let server: Server;
let timers: ManualTimers;
let mm: Matchmaker;
let matches: string[];

/** outcome records how a hold ended, or "open" while it has not. */
function outcome(p: Promise<HoldResult>): { now: () => HoldResult | "open" } {
  let r: HoldResult | "open" = "open";
  void p.then((x) => (r = x));
  return { now: () => r };
}

function ws(): FakeWS {
  return FakeWS.all[FakeWS.all.length - 1]!;
}

function matchFound(room: string): void {
  ws().receive({ type: "MatchFound", room, data: { room, players: ["me", "them"] } });
}

beforeEach(async () => {
  FakeWS.all = [];
  server = new Server();
  timers = new ManualTimers();
  const kv = new MemoryKV();
  kv.setItem(
    STORAGE_KEY,
    JSON.stringify({ playerId: "me", username: "SwiftFox4821", token: "tok", expiresAt: new Date(NOW + 3600_000).toISOString(), secret: "s" }),
  );
  const identity = new Identity(new Api(server.fetch), kv);
  await identity.ensure(NOW);
  const socket = new GameSocket({
    WebSocket: FakeWS,
    url: (t) => `/ws?token=${t}`,
    identity: { token: async () => "tok", renew: async () => undefined },
    timers,
    random: () => 0.5,
    now: () => 0,
  });
  mm = new Matchmaker(new Api(server.fetch), identity, socket, timers);
  matches = [];
  mm.onMatch = (room) => matches.push(room);
  socket.onOpen = () => mm.onSocketOpen();
  socket.onMessage = (m) => mm.handle(m);
  socket.connect();
  await settle();
  ws().open();
  mm.start();
  await settle();
  await server.answer(POST, 200);
  expect(mm.state).toBe("queued");
});

const joins = () => ws().sent.map((s) => JSON.parse(s)).filter((m) => m.action === "join");

test("the fake hub message is what the client reads as MatchFound", () => {
  // The tests below rely on it.
  expect(parseServer(JSON.stringify({ type: "MatchFound", room: "r", data: { room: "r", players: ["a"] } }))).toMatchObject({
    type: "MatchFound",
    room: "r",
  });
});

describe("hold", () => {
  test("200: out of the queue, settled at once", async () => {
    const h = outcome(mm.hold());
    expect(mm.state).toBe("held");
    expect(server.pending()).toEqual([DELETE]);
    expect(h.now()).toBe("open");
    await server.answer(DELETE, 200);
    // Settled without any timer having run.
    expect(h.now()).toBe("left");
    expect(timers.timeouts()).toEqual([]);
  });

  test("404 and no MatchFound: settled only once RECHECK_MS has passed", async () => {
    const h = outcome(mm.hold());
    await server.answer(DELETE, 404);
    expect(h.now()).toBe("open");
    expect(timers.timeouts()).toEqual([1500]);
    timers.fireTimeouts();
    await settle();
    expect(h.now()).toBe("left");
    expect(matches).toEqual([]);
  });

  test("404 and a late MatchFound: the match starts", async () => {
    const h = outcome(mm.hold());
    await server.answer(DELETE, 404);
    matchFound("room-late");
    await settle();
    expect(h.now()).toBe("matched");
    expect(mm.state).toBe("matched");
    expect(matches).toEqual(["room-late"]);
    expect(joins()).toEqual([{ action: "join", room: "room-late" }]);
    timers.fireTimeouts();
    await settle();
    expect(mm.state).toBe("matched");
    expect(h.now()).toBe("matched");
  });

  test("a MatchFound while the DELETE is in flight is not stale: the match starts", async () => {
    const h = outcome(mm.hold());
    matchFound("room-1");
    await settle();
    expect(h.now()).toBe("matched");
    expect(matches).toEqual(["room-1"]);
    expect(joins()).toEqual([{ action: "join", room: "room-1" }]);
    // The DELETE's answer, when it comes, changes nothing.
    await server.answer(DELETE, 404);
    timers.fireTimeouts();
    await settle();
    expect(mm.state).toBe("matched");
    expect(server.said().filter((s) => s === POST)).toHaveLength(1);
  });

  test("a failed DELETE is sent again, and nothing is settled until one is answered", async () => {
    const h = outcome(mm.hold());
    await server.answer(DELETE, "net");
    expect(h.now()).toBe("open");
    expect(timers.timeouts()).toEqual([1000]);
    timers.fireTimeouts();
    await settle();
    expect(server.pending()).toEqual([DELETE]);
    expect(h.now()).toBe("open");
    await server.answer(DELETE, 200);
    expect(h.now()).toBe("left");
  });

  test("a queue call that failed just before the hold is not sent again while held", async () => {
    // The ticket is being queued again, the call fails, and its retry is
    // waiting when the editor opens.
    mm.stop();
    mm.start();
    await settle();
    await server.answer(POST, "net");
    expect(timers.timeouts()).toEqual([1000]);
    const h = outcome(mm.hold());
    await settle();
    await server.answer(DELETE, 200);
    expect(h.now()).toBe("left");
    timers.fireTimeouts();
    await settle();
    expect(server.pending()).toEqual([]);
    expect(mm.state).toBe("held");
  });

  test("the DELETE waits for a queue call still in flight", async () => {
    // A ticket being queued: the watchdog found it gone.
    mm.stop();
    mm.start();
    await settle();
    expect(server.pending()).toEqual([POST]);
    const h = outcome(mm.hold());
    await settle();
    expect(server.pending()).toEqual([POST]);
    await server.answer(POST, 200);
    expect(server.pending()).toEqual([DELETE]);
    expect(mm.state).toBe("held");
    await server.answer(DELETE, 200);
    expect(h.now()).toBe("left");
  });

  test("the socket reopening while held does not queue", async () => {
    const h = outcome(mm.hold());
    await server.answer(DELETE, 200);
    expect(h.now()).toBe("left");
    const before = server.calls.length;
    mm.onSocketOpen();
    await settle();
    expect(server.calls.length).toBe(before);
    expect(mm.state).toBe("held");
  });
});

describe("resume", () => {
  test("after the hold settled: queued again", async () => {
    const h = outcome(mm.hold());
    await server.answer(DELETE, 200);
    expect(h.now()).toBe("left");
    mm.resume();
    await settle();
    expect(server.pending()).toEqual([POST]);
    await server.answer(POST, 200);
    expect(mm.state).toBe("queued");
  });

  test("cancelled while the DELETE is in flight: queued again only once it is answered", async () => {
    const h = outcome(mm.hold());
    mm.resume();
    await settle();
    expect(h.now()).toBe("resumed");
    expect(server.pending()).toEqual([DELETE]);
    await server.answer(DELETE, 200);
    expect(server.pending()).toEqual([POST]);
    await server.answer(POST, 200);
    expect(mm.state).toBe("queued");
  });

  test("cancelled while waiting out a 404: queued again at once, and a late MatchFound still starts the match", async () => {
    const h = outcome(mm.hold());
    await server.answer(DELETE, 404);
    mm.resume();
    await settle();
    expect(h.now()).toBe("resumed");
    expect(server.pending()).toEqual([POST]);
    matchFound("room-2");
    await settle();
    expect(matches).toEqual(["room-2"]);
  });

  test("cancelled after a failed DELETE: the retry is dropped and the search goes on", async () => {
    outcome(mm.hold());
    await server.answer(DELETE, "net");
    mm.resume();
    await settle();
    expect(server.pending()).toEqual([POST]);
    timers.fireTimeouts();
    await settle();
    expect(server.pending()).toEqual([POST]);
  });

  test("after a match came, resume does nothing", async () => {
    outcome(mm.hold());
    matchFound("room-3");
    await settle();
    const before = server.calls.length;
    mm.resume();
    await settle();
    expect(server.calls.length).toBe(before);
    expect(mm.state).toBe("matched");
  });
});

test("out of the search there is nothing to hold", async () => {
  matchFound("room-4");
  await settle();
  const before = server.calls.length;
  expect(await mm.hold()).toBe("left");
  expect(server.calls.length).toBe(before);
  expect(mm.state).toBe("matched");
});
