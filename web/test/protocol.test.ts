import { expect, test } from "vitest";
import { parseGame } from "../src/net/protocol";

// The clamp message on the wire (section 6). seq was added on 2026-12-06:
// the client has to read it from a server that sends it and do without it
// from one that does not.

test("a clamp carries the packet it belongs to", () => {
  expect(parseGame({ t: "clamp", seq: 142, x: 118, y: -44, theta: 1.52 })).toEqual({
    t: "clamp", seq: 142, x: 118, y: -44, theta: 1.52,
  });
  // Packet 0 is a packet like any other.
  expect(parseGame({ t: "clamp", seq: 0, x: 1, y: 2, theta: 0 })).toMatchObject({ seq: 0 });
});

test("a clamp without seq is still a clamp, and names no packet", () => {
  const m = parseGame({ t: "clamp", x: 118, y: -44, theta: 1.52 });
  expect(m).toEqual({ t: "clamp", x: 118, y: -44, theta: 1.52 });
  expect(m).not.toHaveProperty("seq");
  // A seq that is not a number names no packet either.
  expect(parseGame({ t: "clamp", seq: "142", x: 1, y: 2, theta: 0 })).not.toHaveProperty("seq");
  expect(parseGame({ t: "clamp", seq: null, x: 1, y: 2, theta: 0 })).not.toHaveProperty("seq");
});

test("a clamp without a position is not read", () => {
  expect(parseGame({ t: "clamp", seq: 3, x: 1, theta: 0 })).toBeNull();
});
