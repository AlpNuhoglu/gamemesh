import { describe, expect, test } from "vitest";
import { decided, reason } from "../src/game/outcome";
import type { HalfEnd, MatchEnd } from "../src/net/protocol";

// The end screen's "how it was decided", one test per row of the winner
// order (section 1.4), from the point of view of "me".

const ME = "p-me";
const OPP = "p-opp";

function half(n: number, hunter: string, caughtMs: number | null): HalfEnd {
  return {
    t: "half_end", half: n, reason: caughtMs === null ? "TIMEOUT" : "CAPTURE",
    dur_ms: caughtMs ?? 45000, hunter, runner: hunter === ME ? OPP : ME,
  };
}

function end(winner: string, isDraw = false): MatchEnd {
  return { t: "match_end", winner, is_draw: isDraw, ranked: true, deltas: {} };
}

describe("a capture in one half only", () => {
  test("I caught, they did not: I won by my catch", () => {
    const h = decided(ME, [half(1, OPP, null), half(2, ME, 12300)], end(ME));
    expect(h).toEqual({ kind: "one_catch", iWon: true, ms: 12300 });
    expect(reason(h)).toBe("You caught them in 12.3 s; they never caught you.");
  });

  test("they caught, I did not: they won by their catch", () => {
    const h = decided(ME, [half(1, OPP, 4100), half(2, ME, null)], end(OPP));
    expect(h).toEqual({ kind: "one_catch", iWon: false, ms: 4100 });
    expect(reason(h)).toBe("They caught you in 4.1 s; you never caught them.");
  });
});

describe("a capture in both halves", () => {
  test("the faster catch wins, and both times are shown", () => {
    const h = decided(ME, [half(1, ME, 9000), half(2, OPP, 20100)], end(ME));
    expect(h).toEqual({ kind: "faster_catch", iWon: true, mineMs: 9000, theirsMs: 20100 });
    expect(reason(h)).toBe("You caught them in 9.0 s, they caught you in 20.1 s: the faster catch wins.");
  });

  test("the loser is told the same two times, own first", () => {
    const h = decided(ME, [half(1, ME, 30000), half(2, OPP, 7000)], end(OPP));
    expect(h).toEqual({ kind: "faster_catch", iWon: false, mineMs: 30000, theirsMs: 7000 });
  });

  test("two catches at the same time go to pressure", () => {
    const h = decided(ME, [half(1, ME, 5000), half(2, OPP, 5000)], end(OPP));
    expect(h).toEqual({ kind: "pressure", iWon: false, bothCaughtMs: 5000 });
    expect(reason(h)).toBe(
      "You both caught in 5.0 s, so it went to pressure: as hunter they stayed closer to their prey than you did.",
    );
  });
});

describe("no capture", () => {
  test("a winner without a catch won on pressure", () => {
    const h = decided(ME, [half(1, OPP, null), half(2, ME, null)], end(ME));
    expect(h).toEqual({ kind: "pressure", iWon: true, bothCaughtMs: null });
    expect(reason(h)).toBe(
      "Nobody was caught, so it went to pressure: as hunter you stayed closer to your prey than they did.",
    );
  });

  test("a draw was even", () => {
    const h = decided(ME, [half(1, OPP, null), half(2, ME, null)], end("", true));
    expect(h).toEqual({ kind: "draw" });
    expect(reason(h)).toBe("It was even: neither a catch nor the pressure set you apart.");
  });
});

describe("fewer than two halves", () => {
  test("a winner after one half: the other player left", () => {
    const h = decided(ME, [half(1, ME, null)], end(ME));
    expect(h).toEqual({ kind: "forfeit", iWon: true });
    expect(reason(h)).toBe("Your opponent left the match, so it is yours.");
  });

  test("a winner before any half ended: also a forfeit, here mine", () => {
    const h = decided(ME, [], end(OPP));
    expect(h).toEqual({ kind: "forfeit", iWon: false });
  });

  test("the same half told twice is still one half", () => {
    const h = decided(ME, [half(1, ME, 3000), half(1, ME, 3000)], end(ME));
    expect(h.kind).toBe("forfeit");
  });

  test("no winner and no draw: called off", () => {
    expect(decided(ME, [half(1, ME, null)], end(""))).toEqual({ kind: "no_result" });
  });
});
