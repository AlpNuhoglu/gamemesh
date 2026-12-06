// The way into a match (section 3.7): the WebSocket is open, POST /queue
// with mode ghosttag, wait for MatchFound, join. After five seconds without
// an opponent the server gives a bot room, which arrives the same way.
//
// MatchFound is delivered at most once (section 11): if the socket was down
// when it fired, the room is cancelled after T_join and the client must
// queue again by itself. So whenever the socket comes back while the client
// waits, and every few seconds as a safety net, it asks GET /queue/status;
// a ticket that is gone without a MatchFound having arrived is queued again.
//
// While the player edits their name on the searching screen the search is
// held (section 3.7): the client leaves the queue, because saving the name
// renews the token and reopens the WebSocket, and a socket reopened while
// queued can miss its MatchFound. Leaving is settled at once after a 200; a
// 404 means the ticket was already gone, perhaps matched, so a MatchFound
// may be in flight and the hold settles only after RECHECK_MS. A MatchFound
// that arrives while held is not stale: the match starts.

import type { Api } from "./api";
import type { Identity } from "./identity";
import type { ServerMsg } from "./protocol";
import type { GameSocket, Timers } from "./socket";

export type MatchmakingState = "idle" | "waiting-socket" | "queuing" | "queued" | "held" | "matched";

/**
 * HoldResult is how a hold ended: left (out of the queue, and no MatchFound
 * can still come), matched (a match came first and has started), or
 * resumed (given up before it settled: the search goes on).
 */
export type HoldResult = "left" | "matched" | "resumed";

// Client pacing, not game rules.
const WATCHDOG_MS = 6000; // how often a waiting client checks its ticket
const RECHECK_MS = 1500; // a gone ticket's MatchFound may still be in flight
const RETRY_MS = 1000; // a failed queue call is retried after this

export class Matchmaker {
  state: MatchmakingState = "idle";
  /** onMatch: MatchFound arrived and the join was sent. */
  onMatch: (room: string, players: string[]) => void = () => {};
  /** requeues counts tickets queued again; for the developer overlay. */
  requeues = 0;
  private watchdog: unknown = null;
  private epoch = 0;
  /** The queue call in flight, if any: a DELETE must not overtake it. */
  private posting: Promise<unknown> | null = null;
  /** The DELETE in flight, if any: a new ticket must not be overtaken by it. */
  private leaving: Promise<unknown> | null = null;
  private held: { done: Promise<HoldResult>; end: (r: HoldResult) => void } | null = null;

  constructor(
    private readonly api: Api,
    private readonly identity: Identity,
    private readonly socket: GameSocket,
    private readonly timers: Timers,
  ) {}

  /** start looks for a match. */
  start(): void {
    this.epoch++;
    this.stopWatchdog();
    if (!this.socket.isOpen) {
      this.state = "waiting-socket";
      return; // onSocketOpen queues
    }
    void this.queue(this.epoch);
  }

  /** stop gives up looking (the page is in a match, or leaving). */
  stop(): void {
    this.epoch++;
    this.state = "idle";
    this.stopWatchdog();
    this.endHold("resumed");
  }

  /**
   * hold takes the player out of the queue while the name is edited. The
   * promise says how the hold ended; only after "left" may anything that
   * reopens the socket run. Out of the search (in or after a match) there
   * is nothing to hold, and it is "left" at once.
   */
  hold(): Promise<HoldResult> {
    if (this.held !== null) return this.held.done;
    const was = this.state;
    if (was !== "waiting-socket" && was !== "queuing" && was !== "queued") return Promise.resolve("left");
    this.epoch++;
    this.stopWatchdog();
    this.state = "held";
    let end!: (r: HoldResult) => void;
    const done = new Promise<HoldResult>((r) => (end = r));
    this.held = { done, end };
    // Waiting for the socket, nothing was queued.
    if (was === "waiting-socket") this.endHold("left");
    else void this.leave(this.epoch);
    return done;
  }

  /** resume ends a hold and looks for a match again. */
  resume(): void {
    if (this.state !== "held") return;
    this.epoch++;
    const epoch = this.epoch;
    this.endHold("resumed");
    const pending = this.leaving;
    if (pending === null) {
      this.start();
      return;
    }
    // The new ticket is sent once the DELETE is answered, or the DELETE
    // could reach the server after it and remove it.
    const go = () => {
      if (epoch === this.epoch && this.state === "held") this.start();
    };
    void pending.then(go, go);
  }

  /** onSocketOpen is called after every (re)connection. */
  onSocketOpen(): void {
    if (this.state === "waiting-socket") void this.queue(this.epoch);
    else if (this.state === "queued") void this.check(this.epoch);
  }

  /** handle takes the hub messages that belong to matchmaking; true if it did. */
  handle(m: ServerMsg): boolean {
    if (m.type === "MatchFound") {
      // While held the ticket may have been matched just before it was
      // left: that match is real, and starts.
      if (this.state !== "queued" && this.state !== "queuing" && this.state !== "held") return true; // not looking: stale
      this.epoch++;
      this.stopWatchdog();
      this.state = "matched";
      this.endHold("matched");
      this.socket.join(m.room);
      this.onMatch(m.room, m.players);
      return true;
    }
    if (m.type === "JoinRejected" && this.state === "matched" && m.room === this.socket.currentRoom) {
      // The room is gone (cancelled, or too old): look again.
      this.socket.leave();
      this.requeues++;
      this.start();
      return true;
    }
    return false;
  }

  private async queue(epoch: number): Promise<void> {
    this.state = "queuing";
    const call = this.identity.authed((t) => this.api.queue(t));
    this.posting = call;
    try {
      await call;
    } catch {
      if (epoch === this.epoch) this.timers.setTimeout(() => epoch === this.epoch && void this.queue(epoch), RETRY_MS);
      return;
    } finally {
      if (this.posting === call) this.posting = null;
    }
    if (epoch !== this.epoch || this.state !== "queuing") return;
    this.state = "queued";
    this.startWatchdog(epoch);
  }

  /** leave sends the DELETE of a hold, retried until it is answered. */
  private async leave(epoch: number): Promise<void> {
    const posting = this.posting;
    if (posting !== null) await posting.catch(() => undefined);
    if (epoch !== this.epoch) return;
    const call = this.identity.authed((t) => this.api.leaveQueue(t));
    this.leaving = call;
    let left: boolean;
    try {
      left = await call;
    } catch {
      // Nothing is settled, and nothing saved, until a DELETE is answered.
      if (epoch === this.epoch) this.timers.setTimeout(() => epoch === this.epoch && void this.leave(epoch), RETRY_MS);
      return;
    } finally {
      if (this.leaving === call) this.leaving = null;
    }
    if (epoch !== this.epoch) return;
    if (left) {
      this.endHold("left");
      return;
    }
    // Not queued: the ticket was matched a moment ago, or dropped. Give a
    // MatchFound in flight the moment the watchdog gives one.
    this.timers.setTimeout(() => epoch === this.epoch && this.endHold("left"), RECHECK_MS);
  }

  private endHold(r: HoldResult): void {
    const h = this.held;
    if (h === null) return;
    this.held = null;
    h.end(r);
  }

  private async check(epoch: number): Promise<void> {
    let queued: boolean;
    try {
      queued = await this.identity.authed((t) => this.api.queueStatus(t));
    } catch {
      return; // the watchdog asks again
    }
    if (queued || epoch !== this.epoch) return;
    // Gone without a MatchFound so far. Give one in flight a moment.
    this.timers.setTimeout(() => {
      if (epoch !== this.epoch || this.state !== "queued") return;
      this.requeues++;
      this.stopWatchdog();
      void this.queue(epoch);
    }, RECHECK_MS);
  }

  private startWatchdog(epoch: number): void {
    this.stopWatchdog();
    this.watchdog = this.timers.setInterval(() => {
      if (epoch === this.epoch && this.state === "queued") void this.check(epoch);
    }, WATCHDOG_MS);
  }

  private stopWatchdog(): void {
    if (this.watchdog !== null) this.timers.clearInterval(this.watchdog);
    this.watchdog = null;
  }
}
