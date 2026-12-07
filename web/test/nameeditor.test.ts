import { afterAll, beforeAll, beforeEach, describe, expect, test } from "vitest";
import type { RenameResult } from "../src/net/identity";
import type { HoldResult } from "../src/net/matchmaking";
import { NameEditor, SAY, type Gate, type NameHost } from "../src/render/nameeditor";
import { KeyboardInput } from "../src/input/keyboard";
import { MouseInput } from "../src/input/mouse";
import { TouchInput } from "../src/input/touch";
import { settle } from "./fakes";

// The name editor's state against a fake page: what it asks of the page
// (hold, rename, resume), what it says, and what it does to the game's
// inputs.

/** Host is a page whose hold and rename the test answers. */
class Host implements NameHost {
  current = "SwiftFox4821";
  holds = 0;
  resumes = 0;
  renames: string[] = [];
  private holdAnswer: ((r: HoldResult) => void) | null = null;
  private renameAnswer: ((r: RenameResult) => void) | null = null;

  name(): string {
    return this.current;
  }
  hold(): Promise<HoldResult> {
    this.holds++;
    return new Promise((r) => (this.holdAnswer = r));
  }
  resume(): void {
    this.resumes++;
  }
  rename(name: string): Promise<RenameResult> {
    this.renames.push(name);
    return new Promise((r) => (this.renameAnswer = r));
  }
  async held(r: HoldResult): Promise<void> {
    this.holdAnswer!(r);
    await settle();
  }
  async renamed(r: RenameResult): Promise<void> {
    this.renameAnswer!(r);
    await settle();
  }
}

class Recorder implements Gate {
  on = true;
  setEnabled(on: boolean): void {
    this.on = on;
  }
}

let host: Host;
let gate: Recorder;
let ed: NameEditor;

beforeEach(() => {
  host = new Host();
  gate = new Recorder();
  ed = new NameEditor(host, [gate]);
});

/** saveAs types name, saves, and lets the hold settle as "left". */
async function saveAs(name: string): Promise<void> {
  ed.type(name);
  void ed.save();
  await settle();
  await host.held("left");
}

describe("opening", () => {
  test("the field holds the name, the search is held, the game's inputs let go", () => {
    ed.start();
    expect(ed.phase).toBe("editing");
    expect(ed.draft).toBe("SwiftFox4821");
    expect(host.holds).toBe(1);
    expect(gate.on).toBe(false);
  });

  test("opening twice holds once", () => {
    ed.start();
    ed.start();
    expect(host.holds).toBe(1);
  });
});

describe("the sentences", () => {
  const shapes = ["ab", "a b c", "seventeenletters1", "Çağrı", "name_1", ""];
  for (const bad of shapes) {
    test(`"${bad}": the shape is said in the field, nothing is sent`, async () => {
      ed.start();
      ed.type(bad);
      await ed.save();
      expect(ed.error).toBe("Use 3 to 16 letters and digits.");
      expect(ed.phase).toBe("editing");
      await host.held("left");
      expect(host.renames).toEqual([]);
    });
  }

  const refusals: [RenameResult, string][] = [
    ["invalid", "That name is not allowed. Try another one."],
    ["taken", "That name is taken."],
    ["too-often", "You changed your name too often. Try again in an hour."],
    ["failed", "Could not save the name. Try again."],
  ];
  for (const [r, said] of refusals) {
    test(`${r}: "${said}", and the field stays open with what was typed`, async () => {
      ed.start();
      await saveAs("Trinity");
      expect(ed.phase).toBe("sending");
      await host.renamed(r);
      expect(ed.error).toBe(said);
      expect(ed.phase).toBe("editing");
      expect(ed.draft).toBe("Trinity");
      expect(host.resumes).toBe(0);
      expect(gate.on).toBe(false);
    });
  }

  test("typing again clears the sentence", async () => {
    ed.start();
    ed.type("ab");
    await ed.save();
    expect(ed.error).toBe(SAY.shape);
    ed.type("abc");
    expect(ed.error).toBe("");
  });

  test('the account is gone: "Could not save the name.", and the field shows the new guest\'s name', async () => {
    ed.start();
    await saveAs("Trinity");
    host.current = "Guest7";
    await host.renamed("gone");
    expect(ed.error).toBe("Could not save the name.");
    expect(ed.draft).toBe("Guest7");
    expect(ed.phase).toBe("editing");
  });
});

describe("saving", () => {
  test("nothing is sent until the player is out of the queue", async () => {
    ed.start();
    ed.type("Trinity");
    void ed.save();
    await settle();
    expect(ed.phase).toBe("waiting");
    expect(host.renames).toEqual([]);
    await host.held("left");
    expect(host.renames).toEqual(["Trinity"]);
  });

  test("saving again while the first save is under way sends nothing more", async () => {
    ed.start();
    ed.type("Trinity");
    void ed.save();
    await settle();
    void ed.save(); // waiting for the hold
    await settle();
    await host.held("left");
    expect(host.renames).toEqual(["Trinity"]);
    void ed.save(); // the name is with the server
    await settle();
    expect(host.renames).toEqual(["Trinity"]);
    expect(ed.phase).toBe("sending");
  });

  test("saved: the editor closes, the search goes on, the game takes its inputs back", async () => {
    ed.start();
    await saveAs("Trinity");
    await host.renamed("ok");
    expect(ed.phase).toBe("closed");
    expect(host.resumes).toBe(1);
    expect(gate.on).toBe(true);
  });

  test("saved without a renewal closes the same way", async () => {
    ed.start();
    await saveAs("Trinity");
    await host.renamed("ok-stale");
    expect(ed.phase).toBe("closed");
    expect(host.resumes).toBe(1);
  });

  test("an unchanged name, even a generated one longer than 16, closes without a request", async () => {
    host.current = "PatientUrchin1234";
    ed.start();
    await ed.save();
    expect(ed.phase).toBe("closed");
    expect(ed.error).toBe("");
    expect(host.renames).toEqual([]);
    expect(host.resumes).toBe(1);
  });

  test("the name is sent without surrounding spaces", async () => {
    ed.start();
    await saveAs("  Trinity ");
    expect(host.renames).toEqual(["Trinity"]);
  });

  test("Cancel while the name is with the server does nothing", async () => {
    ed.start();
    await saveAs("Trinity");
    ed.cancel();
    expect(ed.phase).toBe("sending");
    expect(host.resumes).toBe(0);
  });
});

describe("closing without saving", () => {
  test("cancel: closed, the search goes on, the game takes its inputs back", () => {
    ed.start();
    ed.type("Trinity");
    ed.cancel();
    expect(ed.phase).toBe("closed");
    expect(host.resumes).toBe(1);
    expect(gate.on).toBe(true);
    expect(host.renames).toEqual([]);
  });

  test("cancel while waiting for the queue: the name is never sent", async () => {
    ed.start();
    ed.type("Trinity");
    void ed.save();
    await settle();
    ed.cancel();
    expect(ed.phase).toBe("closed");
    await host.held("resumed");
    expect(host.renames).toEqual([]);
  });

  test("a match while waiting: closed, typed name dropped, nothing sent, no resume", async () => {
    ed.start();
    ed.type("Trinity");
    void ed.save();
    await settle();
    ed.matchStarted();
    await host.held("matched");
    expect(ed.phase).toBe("closed");
    expect(ed.draft).toBe("");
    expect(host.renames).toEqual([]);
    expect(host.resumes).toBe(0);
    expect(gate.on).toBe(true);
  });

  test("a match while editing: closed, the game takes its inputs back", () => {
    ed.start();
    ed.type("Trin");
    ed.matchStarted();
    expect(ed.phase).toBe("closed");
    expect(gate.on).toBe(true);
    expect(host.resumes).toBe(0);
  });
});

// The real inputs behind the gate: a key or a touch reaches the game only
// while the editor is closed.
describe("the game's inputs", () => {
  const g = globalThis as Record<string, unknown>;
  const had = { document: g["document"], Element: g["Element"] };
  beforeAll(() => {
    // TouchInput draws its stick: the least of a document it needs.
    g["document"] = { createElement: () => ({ className: "", style: {} }), body: { append: () => {} } };
    g["Element"] = class {};
  });
  afterAll(() => {
    g["document"] = had.document;
    g["Element"] = had.Element;
  });

  function key(target: EventTarget, type: string, code: string): Event {
    const e = new Event(type, { cancelable: true });
    Object.defineProperty(e, "code", { value: code });
    target.dispatchEvent(e);
    return e;
  }

  function pointer(target: EventTarget, type: string, kind: string, x: number, y: number): Event {
    const e = new Event(type, { cancelable: true });
    Object.defineProperties(e, {
      pointerType: { value: kind },
      pointerId: { value: 7 },
      clientX: { value: x },
      clientY: { value: y },
    });
    target.dispatchEvent(e);
    return e;
  }

  test("keyboard: while open the letters are not taken and the character does not move; closed, they are", () => {
    const win = new EventTarget();
    const kb = new KeyboardInput(win as unknown as Window);
    const editor = new NameEditor(host, [kb]);
    editor.start();
    const typed = key(win, "keydown", "KeyW");
    expect(typed.defaultPrevented).toBe(false);
    expect(kb.read()).toBeNull();
    key(win, "keyup", "KeyW");
    editor.cancel();
    const played = key(win, "keydown", "KeyW");
    expect(played.defaultPrevented).toBe(true);
    expect(kb.read()).toEqual({ dx: 0, dy: -1, throttle: 1 });
  });

  test("keyboard: a key held when the editor opens is let go", () => {
    const win = new EventTarget();
    const kb = new KeyboardInput(win as unknown as Window);
    const editor = new NameEditor(host, [kb]);
    key(win, "keydown", "KeyD");
    expect(kb.read()).not.toBeNull();
    editor.start();
    expect(kb.read()).toBeNull();
  });

  test("touch: while open a touch is the page's (a field can be focused); closed, it is the stick's", () => {
    const app = new EventTarget();
    const touch = new TouchInput(app as unknown as HTMLElement, () => 50);
    const editor = new NameEditor(host, [touch]);
    editor.start();
    const tap = pointer(app, "pointerdown", "touch", 10, 10);
    expect(tap.defaultPrevented).toBe(false);
    expect(touch.read()).toBeNull();
    pointer(app, "pointerup", "touch", 10, 10);
    editor.matchStarted();
    const stick = pointer(app, "pointerdown", "touch", 10, 10);
    expect(stick.defaultPrevented).toBe(true);
    pointer(app, "pointermove", "touch", 60, 10);
    expect(touch.read()).toEqual({ dx: 1, dy: 0, throttle: 1 });
  });

  test("touch: a finger on the stick when the editor opens is let go", () => {
    const app = new EventTarget();
    const touch = new TouchInput(app as unknown as HTMLElement, () => 50);
    const editor = new NameEditor(host, [touch]);
    pointer(app, "pointerdown", "touch", 10, 10);
    pointer(app, "pointermove", "touch", 60, 10);
    expect(touch.read()).not.toBeNull();
    editor.start();
    expect(touch.read()).toBeNull();
  });

  test("mouse: no steering while open; closed, the pointer steers again", () => {
    const el = new EventTarget();
    const mouse = new MouseInput(el as unknown as HTMLElement);
    const editor = new NameEditor(host, [mouse]);
    pointer(el, "pointermove", "mouse", 100, 0);
    editor.start();
    expect(mouse.read(0, 0, 50)).toBeNull();
    editor.cancel();
    expect(mouse.read(0, 0, 50)).toEqual({ dx: 1, dy: 0, throttle: 1 });
  });
});
