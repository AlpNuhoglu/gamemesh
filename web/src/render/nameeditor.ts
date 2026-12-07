// The name editor's state (section 3.7, "Oyuncu adını görür ve isterse
// değiştirir"): the line "Playing as <name>" turns into a field in place,
// Enter saves, Escape cancels. No DOM here (nameline.ts draws it), so the
// state is tested on its own.
//
// It adds no step to the way into a match: it is only ever opened by the
// player. While it is open the game lets go of the keyboard, the pointer
// and the touches, and on the searching screen the search is held (the
// player is out of the queue) until the editor closes. A match that comes
// while it is open starts, and whatever was typed is dropped.
//
// The field checks the shape the server checks (3 to 16 letters and
// digits) so that the obvious mistakes never leave the browser. Which
// names are blocked or reserved only the server knows.

import type { RenameResult } from "../net/identity";
import type { HoldResult } from "../net/matchmaking";

/** The shape of a name a player may choose (docs/api.md). */
export const NAME_SHAPE = /^[A-Za-z0-9]{3,16}$/;

/** What the player reads under the field. */
export const SAY = {
  shape: "Use 3 to 16 letters and digits.",
  invalid: "That name is not allowed. Try another one.",
  taken: "That name is taken.",
  tooOften: "You changed your name too often. Try again in an hour.",
  failed: "Could not save the name. Try again.",
  gone: "Could not save the name.",
} as const;

/** sentence is what a refused rename says; "" for a name that was saved. */
export function sentence(r: RenameResult): string {
  switch (r) {
    case "ok":
    case "ok-stale":
      return "";
    case "invalid":
      return SAY.invalid;
    case "taken":
      return SAY.taken;
    case "too-often":
      return SAY.tooOften;
    case "gone":
      return SAY.gone;
    case "failed":
      return SAY.failed;
  }
}

/** The page around the editor. */
export interface NameHost {
  /** name is the name the player plays under now. */
  name(): string;
  /** hold takes the player out of the search, if searching. */
  hold(): Promise<HoldResult>;
  /** resume looks for a match again, if the search was held. */
  resume(): void;
  /** rename saves the name: renewal and the new socket are the host's. */
  rename(name: string): Promise<RenameResult>;
}

/** Gate is a game input that can let go (input/*.ts). */
export interface Gate {
  setEnabled(on: boolean): void;
}

/**
 * closed: the line shows the name. editing: the field is open. waiting:
 * saved, and waiting for the player to be out of the queue (Cancel still
 * works). sending: the name is with the server.
 */
export type EditorPhase = "closed" | "editing" | "waiting" | "sending";

export class NameEditor {
  phase: EditorPhase = "closed";
  draft = "";
  error = "";
  /** onChange runs after every change of phase, draft or error. */
  onChange: () => void = () => {};
  private held: Promise<HoldResult> | null = null;
  // Bumped whenever the editor closes, so a save that was waiting finds out.
  private gen = 0;

  constructor(
    private readonly host: NameHost,
    private readonly inputs: Gate[],
  ) {}

  get open(): boolean {
    return this.phase !== "closed";
  }

  /** start opens the field with the name in it. */
  start(): void {
    if (this.open) return;
    this.gen++;
    this.phase = "editing";
    this.draft = this.host.name();
    this.error = "";
    for (const i of this.inputs) i.setEnabled(false);
    this.held = this.host.hold();
    this.onChange();
  }

  /** type is the field's text as the player changes it. */
  type(text: string): void {
    if (this.phase !== "editing") return;
    this.draft = text;
    this.error = "";
    this.onChange();
  }

  /**
   * save sends the name once the player is out of the queue. An unchanged
   * name closes the editor without a request; a name of the wrong shape is
   * said and never sent.
   */
  async save(): Promise<void> {
    if (this.phase !== "editing") return;
    const name = this.draft.trim();
    // Checked before the shape: a generated name may be 17 characters long.
    if (name === this.host.name()) {
      this.close(true);
      return;
    }
    if (!NAME_SHAPE.test(name)) {
      this.error = SAY.shape;
      this.onChange();
      return;
    }
    const gen = this.gen;
    this.phase = "waiting";
    this.error = "";
    this.onChange();
    const h = await this.held;
    if (gen !== this.gen) return; // cancelled, or a match came
    if (h !== "left") {
      this.close(false);
      return;
    }
    this.phase = "sending";
    this.onChange();
    const r = await this.host.rename(name);
    if (gen !== this.gen) return;
    if (r === "ok" || r === "ok-stale") {
      this.close(true);
      return;
    }
    this.phase = "editing";
    this.error = sentence(r);
    // The account is gone and the player is a new guest now: the field
    // shows the new guest's name, and the typed one is not kept for it.
    if (r === "gone") this.draft = this.host.name();
    this.onChange();
  }

  /** cancel closes the editor, unless the name is already with the server. */
  cancel(): void {
    if (this.phase === "sending" || !this.open) return;
    this.close(true);
  }

  /** matchStarted: a match came while the editor was open; it closes, and what was typed is dropped. */
  matchStarted(): void {
    if (this.open) this.close(false);
  }

  private close(resume: boolean): void {
    this.gen++;
    this.phase = "closed";
    this.draft = "";
    this.error = "";
    this.held = null;
    for (const i of this.inputs) i.setEnabled(true);
    if (resume) this.host.resume();
    this.onChange();
  }
}
