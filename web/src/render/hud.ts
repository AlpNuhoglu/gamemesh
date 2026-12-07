// The top strip (section 3.4): [role badge] [00:34] [● ○], the player's
// own name and who the opponent is. Plain DOM; text changes only when it
// differs.
//
// The name is plain text here, always, in a bot match too (section 3.7); it
// is changed on the searching and match-end screens, not here.

import type { Role } from "../net/protocol";

function el<K extends keyof HTMLElementTagNameMap>(tag: K, cls: string, parent: HTMLElement): HTMLElementTagNameMap[K] {
  const e = document.createElement(tag);
  e.className = cls;
  parent.append(e);
  return e;
}

function set(e: HTMLElement, text: string): void {
  if (e.textContent !== text) e.textContent = text;
}

// Only on a change, so nothing is touched every frame.
function setClass(e: HTMLElement, cls: string): void {
  if (e.className !== cls) e.className = cls;
}

export interface HudState {
  role: Role | "";
  remainingMs: number | null;
  /** half: the half being played (1 or 2); done: halves finished. */
  half: 1 | 2;
  done: number;
  /** The player's own name. */
  name: string;
  opponent: string;
  note: string;
  /** The last seconds of a half: the clock is marked. */
  urgent: boolean;
}

export class Hud {
  private readonly badge: HTMLSpanElement;
  private readonly badgeMark: HTMLSpanElement;
  private readonly badgeText: HTMLSpanElement;
  private readonly clock: HTMLSpanElement;
  private readonly halves: HTMLSpanElement[];
  private readonly me: HTMLSpanElement;
  private readonly vs: HTMLSpanElement;
  private readonly note: HTMLSpanElement;

  constructor(root: HTMLElement) {
    this.badge = el("span", "badge", root);
    this.badgeMark = el("span", "mark", this.badge);
    this.badgeText = el("span", "", this.badge);
    this.clock = el("span", "clock", root);
    const h = el("span", "halves", root);
    this.halves = [el("span", "half", h), el("span", "half", h)];
    this.me = el("span", "self", root);
    this.vs = el("span", "vs", root);
    this.note = el("span", "note", root);
    this.update({ role: "", remainingMs: null, half: 1, done: 0, name: "", opponent: "", note: "", urgent: false });
  }

  update(s: HudState): void {
    set(this.badgeText, s.role === "" ? "GHOST TAG" : s.role);
    setClass(this.badge, `badge ${s.role.toLowerCase()}`);
    setClass(this.badgeMark, `mark ${s.role.toLowerCase()}`);
    set(this.clock, s.remainingMs === null ? "--:--" : clock(s.remainingMs));
    setClass(this.clock, s.urgent ? "clock urgent" : "clock");
    this.halves.forEach((e, i) => {
      // ● for a half played or being played, ○ for one to come.
      set(e, i + 1 <= Math.max(s.half, s.done) ? "●" : "○");
      setClass(e, i + 1 <= s.done ? "half done" : i + 1 === s.half ? "half current" : "half");
    });
    set(this.me, s.name);
    set(this.vs, s.opponent === "" ? "" : `vs ${s.opponent}`);
    set(this.note, s.note);
  }
}

export function clock(ms: number): string {
  const total = Math.ceil(Math.max(0, ms) / 1000);
  const m = Math.floor(total / 60);
  const sec = total % 60;
  return `${String(m).padStart(2, "0")}:${String(sec).padStart(2, "0")}`;
}
