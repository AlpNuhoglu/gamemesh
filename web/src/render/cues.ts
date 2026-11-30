// Short words over the arena for the moments that matter: the start of a
// half ("RUN!"), and the events of the visual pass. One at a time; a new
// one replaces the last. It never covers the controls (no pointer events)
// and goes by itself. Time is handed in, like everywhere else.

export type CueKind = "go" | "event" | "warn";

export class Cues {
  private readonly el: HTMLDivElement;
  private readonly word: HTMLDivElement;
  private readonly sub: HTMLDivElement;
  private until = 0;

  constructor(root: HTMLElement) {
    this.el = document.createElement("div");
    this.el.className = "cue";
    this.el.setAttribute("aria-live", "polite");
    this.word = document.createElement("div");
    this.word.className = "cue-word";
    this.sub = document.createElement("div");
    this.sub.className = "cue-sub";
    this.el.append(this.word, this.sub);
    this.el.hidden = true;
    root.append(this.el);
  }

  /** show puts text up at now for ms, with an optional smaller line. */
  show(text: string, sub: string, kind: CueKind, role: string, now: number, ms: number): void {
    this.word.textContent = text;
    this.sub.textContent = sub;
    this.sub.hidden = sub === "";
    this.el.dataset["kind"] = kind;
    this.el.dataset["role"] = role.toLowerCase();
    this.el.style.setProperty("--cue-ms", `${ms}ms`);
    // Restart the animation: a cue shown twice in a row plays twice.
    this.el.hidden = true;
    this.el.classList.remove("on");
    void this.el.offsetWidth;
    this.el.hidden = false;
    this.el.classList.add("on");
    this.until = now + ms;
  }

  /** update takes the cue down once its time is over. */
  update(now: number): void {
    if (!this.el.hidden && now >= this.until) this.clear();
  }

  clear(): void {
    this.el.hidden = true;
    this.el.classList.remove("on");
  }

  get text(): string {
    return this.el.hidden ? "" : (this.word.textContent ?? "");
  }
}
