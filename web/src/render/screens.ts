// The state screens (section 3.7): looking for a match, the countdown, the
// role swap, the match end with "play again". No tutorial: the one sentence
// on the countdown and the role badge are the whole explanation.
//
// The role in a title is coloured and marked with its shape (a diamond for
// the hunter, a circle for the runner), as on the arena and in the top
// strip. A screen that appears slides in once; called again every frame
// with the same content, it changes nothing.
//
// The searching and match-end screens say whose name the player plays
// under (section 3.7): "Playing as SwiftFox4821", with the control that
// changes it (nameline.ts).

import type { Role } from "../net/protocol";
import { NameLine, type NameLineView } from "./nameline";

export type ScreenName = "looking" | "countdown" | "swap" | "grace" | "end" | "none";

export class Screens {
  private readonly box: HTMLDivElement;
  private readonly kicker: HTMLParagraphElement;
  private readonly title: HTMLHeadingElement;
  private readonly reason: HTMLParagraphElement;
  private readonly line: HTMLParagraphElement;
  private readonly big: HTMLDivElement;
  private readonly sub: HTMLParagraphElement;
  /** The name line; its callbacks are the page's. */
  readonly names = new NameLine();
  private hasName = false;
  private readonly button: HTMLButtonElement;
  private titleKey = "";
  current: ScreenName = "none";
  onPlayAgain: () => void = () => {};

  constructor(private readonly root: HTMLElement) {
    this.box = document.createElement("div");
    this.box.className = "screen-box";
    this.kicker = document.createElement("p");
    this.kicker.className = "kicker";
    this.title = document.createElement("h1");
    this.reason = document.createElement("p");
    this.reason.className = "reason";
    this.line = document.createElement("p");
    this.line.className = "line";
    this.big = document.createElement("div");
    this.big.className = "big";
    this.sub = document.createElement("p");
    this.sub.className = "sub";
    this.button = document.createElement("button");
    this.button.type = "button";
    this.button.textContent = "Play again";
    this.button.addEventListener("click", () => this.onPlayAgain());
    this.box.append(this.kicker, this.title, this.reason, this.line, this.big, this.sub, this.names.el, this.button);
    root.append(this.box);
    this.hide();
  }

  private show(name: ScreenName, s: {
    kicker?: string; title: string; role?: Role | ""; reason?: string; line?: string; big?: string; sub?: string; button?: boolean;
  }): void {
    if (name !== this.current) this.enter();
    this.current = name;
    this.root.dataset["screen"] = name;
    this.root.classList.toggle("passive", name === "grace");
    this.root.hidden = false;
    setText(this.kicker, s.kicker ?? "");
    this.setTitle(s.title, s.role ?? "");
    setText(this.reason, s.reason ?? "");
    setText(this.line, s.line ?? "");
    setText(this.big, s.big ?? "");
    setText(this.sub, s.sub ?? "");
    this.button.hidden = s.button !== true;
    this.showNames();
  }

  /** nameLine draws the name line, on the screens that have it. */
  nameLine(v: NameLineView): void {
    this.names.render(v);
    this.hasName = v.name !== "";
    this.showNames();
  }

  /** lockPlayAgain: while the name editor is open, "Play again" waits. */
  lockPlayAgain(locked: boolean): void {
    this.button.disabled = locked;
  }

  focusPlayAgain(): void {
    if (this.current === "end" && !this.button.disabled) this.button.focus();
  }

  private showNames(): void {
    this.names.el.hidden = !(this.current === "looking" || this.current === "end") || !this.hasName;
  }

  /** setTitle writes title, followed by the role (coloured, with its mark) if any. */
  private setTitle(title: string, role: Role | ""): void {
    const key = `${title}|${role}`;
    if (key === this.titleKey) return;
    this.titleKey = key;
    if (role === "") {
      this.title.textContent = title;
      return;
    }
    const r = document.createElement("span");
    r.className = `role ${role.toLowerCase()}`;
    const mark = document.createElement("span");
    mark.className = `mark ${role.toLowerCase()}`;
    mark.setAttribute("aria-hidden", "true");
    r.append(mark, role);
    this.title.replaceChildren(title, r);
  }

  /** enter plays the box's entrance (none under reduced motion, in CSS). */
  private enter(): void {
    this.box.classList.remove("enter");
    void this.box.offsetWidth;
    this.box.classList.add("enter");
  }

  looking(detail: string): void {
    this.show("looking", { title: "Looking for a match…", sub: detail });
  }

  countdown(role: Role | "", sentence: string, remainingMs: number, opponent: string): void {
    this.show("countdown", {
      title: "You are the ", role, line: sentence, big: seconds(remainingMs), sub: opponent === "" ? "" : `vs ${opponent}`,
    });
    this.root.dataset["role"] = role;
  }

  /** swap: what the half that ended came to (kicker), then the new role. */
  swap(role: Role | "", sentence: string, remainingMs: number, lastHalf: string): void {
    this.show("swap", { kicker: lastHalf, title: "Roles swap: you are the ", role, line: sentence, big: seconds(remainingMs) });
    this.root.dataset["role"] = role;
  }

  grace(text: string): void {
    this.show("grace", { title: text });
  }

  /** end: the result, how it was decided (one sentence), and the points. */
  end(title: string, reason: string, points: string, result: "win" | "lose" | "even"): void {
    this.root.dataset["result"] = result;
    this.show("end", { title, reason, line: points, button: true });
    this.button.focus();
  }

  hide(): void {
    this.current = "none";
    this.root.dataset["screen"] = "none";
    this.root.hidden = true;
  }
}

function setText(e: HTMLElement, t: string): void {
  if (e.textContent !== t) e.textContent = t;
  e.hidden = t === "";
}

function seconds(ms: number): string {
  return String(Math.max(1, Math.ceil(ms / 1000)));
}
