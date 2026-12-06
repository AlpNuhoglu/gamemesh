// Start-up: identity → socket → screens. Arriving on the page starts
// matchmaking without a click (section 3.7: playing within 60 seconds,
// nothing explained).
//
// This is the only place that reads the clock and starts timers for the
// game: everything under game/ is handed the time.

import { Api } from "./net/api";
import { Identity } from "./net/identity";
import { chooseStore } from "./net/storage";
import { Matchmaker } from "./net/matchmaking";
import { isActive } from "./net/protocol";
import { GameSocket, type Timers, type WSCtor } from "./net/socket";
import { Game, type GameEvent, type View } from "./game/game";
import { Loop } from "./game/loop";
import { decided, reason } from "./game/outcome";
import { KeyboardInput } from "./input/keyboard";
import { MouseInput } from "./input/mouse";
import { TouchInput } from "./input/touch";
import { NO_INPUT, type Input } from "./input/input";
import { CanvasView, LAST_SECONDS_MS } from "./render/canvas";
import { Hud } from "./render/hud";
import { Screens } from "./render/screens";
import { Board } from "./render/board";
import { NameEditor } from "./render/nameeditor";
import type { RenameResult } from "./net/identity";
import { Cues } from "./render/cues";
import { Overlay, push } from "./debug/overlay";

const BOARD_ROWS = 5;
const RENEWAL_CHECK_MS = 60_000;
const OVERLAY_REFRESH_MS = 100;

const reducedMotion = window.matchMedia("(prefers-reduced-motion: reduce)");
const debug = new URLSearchParams(location.search).get("debug") === "1";

// ---- the page ----------------------------------------------------------

function div(cls: string, parent: HTMLElement, tag: "div" | "header" | "main" | "aside" = "div"): HTMLElement {
  const e = document.createElement(tag);
  e.className = cls;
  parent.append(e);
  return e;
}

const app = document.querySelector<HTMLDivElement>("#app")!;
const top = div("top", app, "header");
const stage = div("stage", app, "main");
const canvasEl = document.createElement("canvas");
stage.append(canvasEl);
const screenEl = div("screen", stage);
const boardEl = div("board", app, "aside");

const hud = new Hud(top);
const canvas = new CanvasView(canvasEl);
const screens = new Screens(screenEl);
const cues = new Cues(stage);
const board = new Board(boardEl);
const overlay = debug ? new Overlay(document.body) : null;

// Wide screens put the board beside the arena and the arena fills the
// stage. Upright ones (a phone) stack the top strip, the arena and the
// board, and the arena takes the width or what height the other two leave,
// so no space is left above it; the room left at the bottom is where the
// thumb rests (the stick works anywhere on the page).
const wide = window.matchMedia("(min-aspect-ratio: 5/4)");
const BOARD_RESERVE_PX = 170;
const fit = () => {
  const avail = wide.matches
    ? Math.min(stage.clientWidth, stage.clientHeight)
    : Math.min(app.clientWidth, app.clientHeight - top.offsetHeight - Math.min(boardEl.offsetHeight, BOARD_RESERVE_PX));
  canvas.resize(Math.max(120, Math.floor(avail) - 8));
};
const ro = new ResizeObserver(fit);
for (const e of [app, top, stage, boardEl]) ro.observe(e);
wide.addEventListener("change", fit);
fit();

// ---- the network -------------------------------------------------------

// ?guest=tab (local testing): this tab's own guest, in sessionStorage.
const store = chooseStore(location.search, { local: () => window.localStorage, session: () => window.sessionStorage });
document.body.dataset["store"] = store.kind;

const timers: Timers = {
  setTimeout: (f, ms) => window.setTimeout(f, ms),
  clearTimeout: (id) => window.clearTimeout(id as number),
  setInterval: (f, ms) => window.setInterval(f, ms),
  clearInterval: (id) => window.clearInterval(id as number),
};

const api = new Api((input, init) => window.fetch(input, init));
const identity = new Identity(api, store.store);
const socket = new GameSocket({
  // The browser's WebSocket, seen through the part of it the socket uses.
  WebSocket: WebSocket as unknown as WSCtor,
  url: (token) => `${location.protocol === "https:" ? "wss" : "ws"}://${location.host}/ws?token=${encodeURIComponent(token)}`,
  identity: { token: async () => (await identity.ensure(Date.now())).token, renew: () => identity.renew() },
  timers,
  random: Math.random,
  now: () => performance.now(),
});
const matchmaker = new Matchmaker(api, identity, socket, timers);

let game: Game | null = null;
let trouble = false;
let lookingNote = "";

function inMatch(): boolean {
  return game !== null && game.room.state !== "FINISHED";
}

async function refreshBoard(): Promise<void> {
  try {
    board.render(await api.board(BOARD_ROWS), identity.current()?.username ?? "");
  } catch {
    // The board is a summary; it waits for the next refresh.
  }
}

let boardTimer: number | null = null;
function refreshBoardSoon(): void {
  if (boardTimer !== null) return;
  boardTimer = window.setTimeout(() => {
    boardTimer = null;
    void refreshBoard();
  }, 500);
}

/**
 * leaveFinishedRoom: after a match the socket is still in its room, and it
 * joins it again on every new connection. The server refuses a join of a
 * finished room (JoinRejected), and a refusal makes the matchmaker queue
 * by itself; so the room is left before the socket is reopened.
 */
function leaveFinishedRoom(): void {
  if (game !== null && game.room.state === "FINISHED") socket.leave();
}

// A socket that should carry a new token but could not be reopened, being
// in a match then: it is reopened at the next chance out of a match.
let reopenDue = false;

function reopenOutOfMatch(): void {
  if (inMatch()) {
    reopenDue = true;
    return;
  }
  reopenDue = false;
  leaveFinishedRoom();
  socket.reopen();
}

/** renewNow is the first row of section 3.6: out of a match, close to expiry (or the name changed). */
async function renewNow(): Promise<void> {
  try {
    if ((await identity.renewIfDue(Date.now(), inMatch())) || reopenDue) reopenOutOfMatch();
  } catch {
    // Tried again at the next check, or on a 401 or a 1008.
  }
}

// A rename renews and reopens by itself; the minute's check stays out of
// its way rather than reopening the socket in the middle of it.
let renaming = false;

async function renewEarly(): Promise<void> {
  if (!renaming) await renewNow();
}

/**
 * rename is the last row of section 3.6's table: the name is stored, the
 * token renewed, and the WebSocket reopened with it, so the next match
 * shows the new name. The editor has already taken the player out of the
 * queue (or there was none: the match-end screen).
 */
async function rename(name: string): Promise<RenameResult> {
  renaming = true;
  try {
    // On the match-end screen: out of the finished room before anything
    // can reconnect.
    leaveFinishedRoom();
    const r = await identity.rename(name);
    if (r === "ok" || r === "gone") reopenOutOfMatch();
    // Saved, but the token still carries the old name: one more try now,
    // before the search goes on; after that, the next chance out of a
    // match (the stored identity remembers it across a reload).
    if (r === "ok-stale") await renewNow();
    if (r === "ok" || r === "ok-stale") void refreshBoard();
    return r;
  } finally {
    renaming = false;
  }
}

matchmaker.onMatch = (room) => {
  // A match that came while the name was being edited starts; the editor
  // closes and what was typed is dropped.
  names.matchStarted();
  const me = identity.current();
  if (me === null) return;
  game = new Game(me.playerId, room);
  document.body.dataset["room"] = room;
};

// data-opens counts the connections that have opened (and rejoined their
// room, if any): the browser tests wait on it rather than on time.
let opens = 0;
socket.onOpen = () => {
  document.body.dataset["opens"] = String(++opens);
  matchmaker.onSocketOpen();
};
socket.onTrouble = (t) => {
  trouble = t;
};
socket.onMessage = (m) => {
  if (matchmaker.handle(m)) return;
  if (m.type === "LeaderboardUpdated" && m.board === "ghosttag") refreshBoardSoon();
  if (m.type !== "Game" || game === null || m.room !== game.roomId) return;
  const now = performance.now();
  const before = game.room.state;
  const ev = game.onMessage(m.data, now);
  if (ev !== null) onGameEvent(game, ev, before, now);
};

function onGameEvent(g: Game, ev: GameEvent, before: string | null, now: number): void {
  switch (ev.kind) {
    case "state":
      loop.setSendInterval(isActive(ev.to) && g.cfg !== null ? g.cfg.send_ms : 0);
      if (isActive(ev.to) && (ev.from === "COUNTDOWN_1" || ev.from === "ROLE_SWAP")) halfStarts(g, now);
      break;
    case "match_end":
      loop.setSendInterval(0);
      if (before === "WAITING" || before === null) {
        // The room was cancelled before it began (the opponent never
        // joined): nothing was played, so look again.
        socket.leave();
        game = null;
        matchmaker.requeues++;
        matchmaker.start();
        return;
      }
      showEnd(g);
      refreshBoardSoon();
      break;
    case "half_end":
      halfEnds(g, now);
      break;
    case "clamp":
      if (overlay !== null) push(overlay.probe.corrected, { t: wall(), moved: g.pred.lastCorrection });
      break;
  }
}

screens.onPlayAgain = () => {
  cues.clear();
  canvas.clearEffects();
  socket.leave();
  game = null;
  delete document.body.dataset["room"];
  screens.looking("");
  void renewEarly().then(() => matchmaker.start());
};

// ---- the screens -------------------------------------------------------

function roleSentence(g: Game): string {
  const cfg = g.cfg;
  const s = cfg === null ? "" : `${cfg.trail_ms / 1000} s`;
  return g.room.myRole() === "HUNTER"
    ? `Catch the runner: you see it live, it sees only your trail, ${s} late.`
    : `Run the moment it starts: the hunter comes at once, and you see only where it was ${s} ago.`;
}

/**
 * halfStarts is the one cue at the start of a half. The runner sees the
 * hunter's trail only trail_ms in, and by then a runner who waited is
 * nearly caught, so RUN! stays up until the trail appears.
 */
function halfStarts(g: Game, now: number): void {
  const role = g.room.myRole();
  if (g.cfg === null) return;
  if (role === "RUNNER") cues.show("RUN!", "the hunter is already coming", "go", role, now, g.cfg.trail_ms);
  else if (role === "HUNTER") cues.show("CATCH!", "", "go", role, now, 1200);
}

/** halfEnds marks a capture where it happened: a burst on the runner. */
function halfEnds(g: Game, now: number): void {
  const h = g.room.halves[g.room.halves.length - 1];
  const v = g.view(now);
  if (h === undefined || v === null || h.reason !== "CAPTURE") return;
  // As RUNNER the hunter is never shown, not even now: the burst is on
  // the runner, who is drawn where the game put it.
  const runnerAt = g.room.myRole() === "RUNNER" ? v.me : v.opponent;
  if (runnerAt !== null) canvas.burst(runnerAt, "hunter", now);
}

/** halfLine is what a half came to, for the role swap screen. */
function halfLine(g: Game, half: number): string {
  const h = g.room.halves.find((x) => x.half === half);
  if (h === undefined) return "";
  const t = `${(h.dur_ms / 1000).toFixed(1)} s`;
  if (h.reason === "CAPTURE") return h.hunter === g.me ? `Caught! You got them in ${t}` : `Caught! They got you in ${t}`;
  return h.hunter === g.me ? "Time! They got away" : "Time! You got away";
}

function showEnd(g: Game): void {
  const end = g.room.end;
  if (end === null) return;
  let title: string;
  let result: "win" | "lose" | "even" = "even";
  if (end.is_draw) title = "Draw";
  else if (end.winner === "") title = "No result";
  else {
    result = end.winner === g.me ? "win" : "lose";
    title = result === "win" ? "You win" : "You lose";
  }
  const delta = end.deltas[g.me] ?? 0;
  const points = end.ranked ? `${delta >= 0 ? "+" : ""}${delta} points` : "Unranked match: no points.";
  // match_end names the winner; the two half_end messages say why.
  screens.end(title, reason(decided(g.me, g.room.halves, end)), points, result);
}

function updateScreens(g: Game | null, now: number): void {
  if (g === null) {
    if (screens.current !== "looking" && screens.current !== "end") screens.looking("");
    if (screens.current === "looking") {
      screens.looking(matchmaker.state === "matched" ? "Match found, joining…" : lookingNote);
    }
    return;
  }
  const opp = g.room.opponent();
  const oppName = opp?.name ?? "";
  switch (g.room.state) {
    case null:
    case "WAITING":
      screens.looking("Opponent found, waiting for them to join…");
      break;
    case "COUNTDOWN_1":
      screens.countdown(g.room.myRole(), roleSentence(g), g.room.remaining(now), oppName);
      break;
    case "ROLE_SWAP":
      screens.swap(g.room.myRole(), roleSentence(g), g.room.remaining(now), halfLine(g, 1));
      break;
    case "HALF_1_ACTIVE":
    case "HALF_2_ACTIVE":
      if (screens.current !== "none") screens.hide();
      break;
    case "DISCONNECT_GRACE":
      screens.grace(opp !== undefined && !opp.connected ? "Opponent disconnected, waiting for them…" : "Reconnecting…");
      break;
    case "FINISHED":
      if (screens.current !== "end") showEnd(g);
      break;
  }
}

// ---- input, the loop ---------------------------------------------------

const mouse = new MouseInput(document.documentElement);
const keyboard = new KeyboardInput(window);
const touch = new TouchInput(app, () => Math.min(64, canvasEl.clientWidth * 0.15));

// ---- the name ----------------------------------------------------------

const names = new NameEditor(
  {
    name: () => identity.current()?.username ?? "",
    hold: () => matchmaker.hold(),
    resume: () => matchmaker.resume(),
    rename,
  },
  [keyboard, mouse, touch],
);

/** drawNames draws the name line from the editor's state. */
function drawNames(): void {
  const onScreen = screens.current === "end" || (screens.current === "looking" && game === null);
  screens.nameLine({
    name: identity.current()?.username ?? "",
    editable: onScreen,
    phase: names.phase,
    draft: names.draft,
    error: names.error,
  });
  screens.lockPlayAgain(names.open);
}

let wasOpen = false;
names.onChange = () => {
  drawNames();
  // Back on the match-end screen, the keyboard is where it was: on "Play
  // again". Not in this event, though: an Enter that just saved the name
  // must not reach the button.
  if (wasOpen && !names.open) window.setTimeout(() => screens.focusPlayAgain(), 0);
  wasOpen = names.open;
};
// Drawn in the same call as the tap that opened the editor, so that the
// field's focus is inside the gesture (a phone's keyboard needs that).
screens.names.onEdit = () => names.start();
screens.names.onInput = (t) => names.type(t);
screens.names.onSave = () => void names.save();
screens.names.onCancel = () => names.cancel();

function readInput(view: View | null): { input: Input; version: number } {
  const version = mouse.version + keyboard.version + touch.version;
  const k = keyboard.read() ?? touch.read();
  if (k !== null) return { input: k, version };
  if (view !== null) {
    const c = canvas.toClient(view, view.me);
    const m = mouse.read(c.x, c.y, canvasEl.clientWidth * 0.25);
    if (m !== null) return { input: m, version };
  }
  return { input: NO_INPUT, version };
}

// The arena starts to shrink: said once per half, when it starts.
let shrinkCued = "";
function shrinkCue(g: Game, now: number): void {
  const cfg = g.cfg;
  if (cfg === null || cfg.t_shrink_ms <= 0) return;
  const key = `${g.roomId}/${g.room.half()}`;
  if (shrinkCued === key || g.room.halfElapsed(now) < cfg.t_half_ms - cfg.t_shrink_ms) return;
  shrinkCued = key;
  cues.show("The arena is shrinking", "", "warn", "", now, 1800);
}

let appliedVersion = -1;
let lastDrawn: { x: number; y: number } | null = null;
let statsAt = 0;
let shownAt = 0;
let lastIn = 0;
let lastOut = 0;
let inRate = 0;
let outRate = 0;

function wall(): number {
  return performance.timeOrigin + performance.now();
}

function frame(now: number, dtMs: number): void {
  const g = game;
  let view = g?.view(now) ?? null;
  const { input, version } = readInput(view);
  if (g !== null && g.canMove()) {
    const moved = g.frame(now, dtMs, input, (g.cfg?.send_ms ?? 0) + (socket.rtt ?? 0) / 2);
    if (overlay !== null && moved && version !== appliedVersion) {
      appliedVersion = version;
      push(overlay.probe.input, { t: wall(), x: g.pred.x, y: g.pred.y });
    }
    view = g.view(now);
  }
  const st = g?.room.state ?? null;
  const active = g !== null && isActive(st);
  const remainingMs = g !== null && st !== null && st !== "WAITING" ? g.room.remaining(now) : null;
  const lastSeconds = active && remainingMs !== null && remainingMs <= LAST_SECONDS_MS;
  canvas.draw(view, now, { remainingMs: active ? remainingMs : null, reduced: reducedMotion.matches });
  if (g !== null && active) shrinkCue(g, now);

  if (overlay !== null && view !== null) {
    const o = view.opponent ?? (view.trail[0] !== undefined ? view.trail[0] : null);
    if (o !== null && (lastDrawn === null || o.x !== lastDrawn.x || o.y !== lastDrawn.y)) {
      lastDrawn = { x: o.x, y: o.y };
      push(overlay.probe.drawn, { t: wall(), x: o.x, y: o.y, live: view.opponent !== null });
    }
  }

  document.body.dataset["state"] = st ?? "NONE";
  document.body.dataset["role"] = g?.room.myRole() ?? "";
  hud.update({
    role: g?.room.myRole() ?? "",
    remainingMs,
    half: g?.room.half() ?? 1,
    done: g?.room.halves.length ?? 0,
    name: identity.current()?.username ?? "",
    opponent: g?.room.opponent()?.name ?? "",
    note: trouble ? "reconnecting…" : "",
    urgent: lastSeconds,
  });
  updateScreens(g, now);
  drawNames();
  cues.update(now);

  // The rates are averages over a second; everything else in the overlay
  // is what it is now, refreshed a few times a second.
  if (overlay !== null && now - statsAt >= 1000) {
    const posIn = g?.posIn ?? 0;
    const posOut = g?.posOut ?? 0;
    const span = (now - statsAt) / 1000;
    inRate = Math.max(0, posIn - lastIn) / span;
    outRate = Math.max(0, posOut - lastOut) / span;
    lastIn = posIn;
    lastOut = posOut;
    statsAt = now;
  }
  if (overlay !== null && now - shownAt >= OVERLAY_REFRESH_MS) {
    shownAt = now;
    overlay.update({
      rtt: socket.rtt,
      inPerSec: inRate,
      outPerSec: outRate,
      clamps: g?.pred.clamps ?? 0,
      lastCorrection: g?.pred.lastCorrection ?? 0,
      interp: g?.interpState(now) ?? "-",
      radius: g !== null && g.cfg !== null ? g.room.radius(now) : null,
      state: `${st ?? "-"} / ${matchmaker.state}`,
      renewals: identity.renewals,
      requeues: matchmaker.requeues,
    });
  }
}

function send(now: number): void {
  const g = game;
  if (g === null) return;
  const p = g.packet(now);
  if (p === null) return;
  if (socket.send({ action: "relay", room: g.roomId, data: p }) && overlay !== null) {
    push(overlay.probe.sent, { t: wall(), x: p.x, y: p.y });
  }
}

const loop = new Loop(
  {
    now: () => performance.now(),
    raf: (cb) => window.requestAnimationFrame(cb),
    setInterval: (f, ms) => window.setInterval(f, ms),
    clearInterval: (id) => window.clearInterval(id as number),
  },
  frame,
  send,
);

// ---- start -------------------------------------------------------------

async function boot(): Promise<void> {
  screens.looking("");
  loop.start();
  void refreshBoard();
  for (let attempt = 0; ; attempt++) {
    try {
      await identity.ensure(Date.now());
      break;
    } catch {
      lookingNote = "Cannot reach the server, retrying…";
      await new Promise((r) => window.setTimeout(r, Math.min(5000, 1000 * (attempt + 1))));
    }
  }
  lookingNote = "";
  socket.connect();
  matchmaker.start();
  window.setInterval(() => void renewEarly(), RENEWAL_CHECK_MS);
}

void boot();
