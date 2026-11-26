// How a match was decided, for the end screen. match_end says who won but
// not why; the two half_end messages say whether and when each hunter
// caught, which is enough to retell the winner order of section 1.4 (the
// room's decide in internal/ghosttag/score.go):
//
//   a capture beats no capture; of two captures the faster wins;
//   otherwise the lower mean hunter pressure distance wins, and within the
//   draw tolerance it is a draw. A forfeit goes to the player who stayed.
//
// The pressure itself is not sent to the client, so a match decided on it
// is named, not measured.

import type { HalfEnd, MatchEnd } from "../net/protocol";

export type How =
  | { kind: "one_catch"; iWon: boolean; ms: number }
  | { kind: "faster_catch"; iWon: boolean; mineMs: number; theirsMs: number }
  | { kind: "pressure"; iWon: boolean; bothCaughtMs: number | null }
  | { kind: "forfeit"; iWon: boolean }
  | { kind: "draw" }
  | { kind: "no_result" };

/** catchMs is how long the hunter of a half took to catch, or null. */
function catchMs(halves: readonly HalfEnd[], hunter: string): number | null {
  const h = halves.find((x) => x.hunter === hunter && x.reason === "CAPTURE");
  return h === undefined ? null : h.dur_ms;
}

/** decided says how the match me played ended, from its half_end and match_end messages. */
export function decided(me: string, halves: readonly HalfEnd[], end: MatchEnd): How {
  if (end.is_draw) return { kind: "draw" };
  if (end.winner === "") return { kind: "no_result" };
  const iWon = end.winner === me;
  const played = new Set(halves.map((h) => h.half)).size;
  if (played < 2) return { kind: "forfeit", iWon };
  const opp = halves.find((h) => h.hunter !== me)?.hunter ?? "";
  const mine = catchMs(halves, me);
  const theirs = catchMs(halves, opp);
  if (mine !== null && theirs === null) return { kind: "one_catch", iWon, ms: mine };
  if (theirs !== null && mine === null) return { kind: "one_catch", iWon, ms: theirs };
  if (mine !== null && theirs !== null && mine !== theirs) {
    return { kind: "faster_catch", iWon, mineMs: mine, theirsMs: theirs };
  }
  return { kind: "pressure", iWon, bothCaughtMs: mine };
}

function s(ms: number): string {
  return `${(ms / 1000).toFixed(1)} s`;
}

/** reason is the one plain sentence the end screen shows under the result. */
export function reason(h: How): string {
  switch (h.kind) {
    case "one_catch":
      return h.iWon
        ? `You caught them in ${s(h.ms)}; they never caught you.`
        : `They caught you in ${s(h.ms)}; you never caught them.`;
    case "faster_catch":
      return `You caught them in ${s(h.mineMs)}, they caught you in ${s(h.theirsMs)}: the faster catch wins.`;
    case "pressure": {
      const lead = h.bothCaughtMs === null ? "Nobody was caught" : `You both caught in ${s(h.bothCaughtMs)}`;
      return h.iWon
        ? `${lead}, so it went to pressure: as hunter you stayed closer to your prey than they did.`
        : `${lead}, so it went to pressure: as hunter they stayed closer to their prey than you did.`;
    }
    case "forfeit":
      return h.iWon ? "Your opponent left the match, so it is yours." : "You left the match, so it went to your opponent.";
    case "draw":
      return "It was even: neither a catch nor the pressure set you apart.";
    case "no_result":
      return "The match was called off; it does not count.";
  }
}
