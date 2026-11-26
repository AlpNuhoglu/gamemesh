// The arena on one square canvas (section 3.4): the arena, the two
// characters, the capture ring around the hunter, and, as RUNNER, the
// hunter's fading trail instead of the hunter.
//
// The roles differ in shape as well as colour: the hunter is a diamond, the
// runner a circle. Characters are drawn exactly where the game modules put
// them (prediction, interpolation, trail); the effects (a burst at a
// capture, the last seconds' number) are drawn on top and move nothing.

import type { View } from "../game/game";
import type { Vec } from "../game/predict";
import { TAIL_MS } from "../game/trail";
import { alpha, readTheme, type Theme } from "./theme";

/** UI durations and sizes: presentation only. */
const BURST_MS = 900;
/** The last seconds of a half, which the arena and the clock mark. */
export const LAST_SECONDS_MS = 5000;
const LABEL_PX = 12;

export interface DrawExtra {
  /** What is left of an active half, or null outside one. */
  remainingMs: number | null;
  reduced: boolean;
}

interface Burst {
  x: number;
  y: number;
  color: "hunter" | "runner";
  t0: number;
}

export class CanvasView {
  private readonly ctx: CanvasRenderingContext2D;
  private side = 0;
  private scale = 1;
  private theme: Theme | null = null;
  private bursts: Burst[] = [];

  constructor(readonly el: HTMLCanvasElement) {
    const ctx = el.getContext("2d");
    if (ctx === null) throw new Error("no 2d context");
    this.ctx = ctx;
  }

  /** resize makes the canvas side CSS pixels square. */
  resize(side: number): void {
    const dpr = window.devicePixelRatio || 1;
    if (side === this.side && this.el.width === Math.round(side * dpr)) return;
    this.side = side;
    this.el.style.width = this.el.style.height = `${side}px`;
    this.el.width = this.el.height = Math.round(side * dpr);
    this.ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
  }

  /** toClient is where an arena point is on the page, in client pixels. */
  toClient(view: View, p: Vec): Vec {
    const r = this.el.getBoundingClientRect();
    const s = this.unitPx(view);
    return { x: r.left + r.width / 2 + p.x * s, y: r.top + r.height / 2 + p.y * s };
  }

  /** unitPx is CSS pixels per arena unit. */
  unitPx(view: View): number {
    return this.side / 2 / (view.cfg.r0 * 1.04);
  }

  /** burst marks a capture at an arena point, from now. */
  burst(p: Vec, color: "hunter" | "runner", now: number): void {
    this.bursts.push({ x: p.x, y: p.y, color, t0: now });
  }

  clearEffects(): void {
    this.bursts = [];
  }

  draw(view: View | null, now: number, extra: DrawExtra): void {
    const ctx = this.ctx;
    const side = this.side;
    const C = (this.theme ??= readTheme());
    ctx.fillStyle = C.bg;
    ctx.fillRect(0, 0, side, side);
    if (view === null) return;
    const cfg = view.cfg;
    const s = (this.scale = this.unitPx(view));
    const cx = side / 2;
    const cy = side / 2;
    const X = (x: number) => cx + x * s;
    const Y = (y: number) => cy + y * s;
    const body = cfg.d_capture * 0.4; // drawn radius; D_capture is ~2.5 of it (section 8)
    const bodyPx = body * s;
    const shrinking = view.radius < cfg.r0;

    // The arena: the starting circle dim, the current R(t) lit, a few faint
    // rings inside so movement reads against something.
    circle(ctx, cx, cy, cfg.r0 * s, C.surface, null);
    const g = ctx.createRadialGradient(cx, cy, 0, cx, cy, view.radius * s);
    g.addColorStop(0, "#1b2540");
    g.addColorStop(1, "#141c31");
    circle(ctx, cx, cy, view.radius * s, g, null);
    for (const f of [0.25, 0.5, 0.75]) {
      if (cfg.r0 * f < view.radius) circle(ctx, cx, cy, cfg.r0 * f * s, null, alpha(C.line, 0.55), 1);
    }
    if (shrinking) {
      // Where it started, and where it stops shrinking.
      ctx.setLineDash([3, 6]);
      circle(ctx, cx, cy, cfg.r0 * s, null, alpha(C.warn, 0.3), 1);
      circle(ctx, cx, cy, cfg.r_min * s, null, alpha(C.warn, 0.35), 1);
      ctx.setLineDash([]);
    }
    circle(ctx, cx, cy, view.radius * s, null, shrinking ? C.warn : "#5d6e9e", shrinking ? 3 : 2);

    // The last seconds of a half, large and faint behind everything.
    if (extra.remainingMs !== null && extra.remainingMs > 0 && extra.remainingMs <= LAST_SECONDS_MS) {
      const n = Math.ceil(extra.remainingMs / 1000);
      ctx.fillStyle = alpha(C.warn, 0.16);
      ctx.font = `900 ${Math.round(side * 0.34)}px system-ui, sans-serif`;
      ctx.textAlign = "center";
      ctx.textBaseline = "middle";
      ctx.fillText(String(n), cx, cy);
      ctx.textBaseline = "alphabetic";
    }

    // The capture ring around the hunter, where the hunter is drawn.
    if (view.hunterAt !== null) {
      ctx.setLineDash([4, 5]);
      circle(ctx, X(view.hunterAt.x), Y(view.hunterAt.y), cfg.d_capture * s, null, alpha(C.hunter, 0.7), 1.5);
      ctx.setLineDash([]);
    }

    // As RUNNER: the hunter's trail. Its head is where the hunter was
    // trail_ms ago, drawn as a hollow ghost of the hunter's diamond; the
    // tail behind it thins and fades.
    if (view.trail.length > 0) {
      ctx.lineCap = "round";
      ctx.strokeStyle = C.hunter;
      for (let i = view.trail.length - 1; i >= 1; i--) {
        const a = view.trail[i]!;
        const b = view.trail[i - 1]!;
        const k = Math.max(0, 1 - a.age / TAIL_MS);
        ctx.globalAlpha = k * 0.7;
        ctx.lineWidth = Math.max(1, bodyPx * (0.3 + 0.9 * k));
        ctx.beginPath();
        ctx.moveTo(X(a.x), Y(a.y));
        ctx.lineTo(X(b.x), Y(b.y));
        ctx.stroke();
      }
      ctx.globalAlpha = 1;
      const h = view.trail[0]!;
      shape(ctx, X(h.x), Y(h.y), bodyPx, "HUNTER", alpha(C.hunter, 0.28), null, 0);
      ctx.setLineDash([3, 3]);
      shape(ctx, X(h.x), Y(h.y), bodyPx, "HUNTER", null, C.hunter, 2);
      ctx.setLineDash([]);
      label(ctx, X(h.x), Y(h.y) + bodyPx * 1.3 + LABEL_PX + 2, `${cfg.trail_ms / 1000} s ago`, C.hunter);
    }

    // The opponent, live (as HUNTER, or outside a half).
    if (view.opponent !== null) {
      const o = view.opponent;
      shape(ctx, X(o.x), Y(o.y), bodyPx, o.role, roleColor(C, o.role), null, 0);
      label(ctx, X(o.x), Y(o.y) + bodyPx * 1.3 + LABEL_PX + 2, o.name || "opponent", C.muted);
    }

    // The own character: its shape, a white outline, and its heading.
    const m = view.me;
    shape(ctx, X(m.x), Y(m.y), bodyPx, m.role, roleColor(C, m.role), C.fg, 2);
    ctx.strokeStyle = C.fg;
    ctx.lineWidth = 2;
    ctx.lineCap = "round";
    ctx.beginPath();
    ctx.moveTo(X(m.x), Y(m.y));
    ctx.lineTo(X(m.x) + Math.cos(m.theta) * bodyPx * 1.8, Y(m.y) + Math.sin(m.theta) * bodyPx * 1.8);
    ctx.stroke();
    label(ctx, X(m.x), Y(m.y) + bodyPx * 1.3 + LABEL_PX + 2, "you", C.fg);

    this.drawBursts(now, s, cx, cy, cfg.d_capture, C, extra.reduced);
  }

  private drawBursts(now: number, s: number, cx: number, cy: number, dCapture: number, C: Theme, reduced: boolean): void {
    if (this.bursts.length === 0) return;
    this.bursts = this.bursts.filter((b) => now - b.t0 < BURST_MS && now >= b.t0);
    const ctx = this.ctx;
    for (const b of this.bursts) {
      const f = (now - b.t0) / BURST_MS;
      const color = b.color === "hunter" ? C.hunter : C.runner;
      const x = cx + b.x * s;
      const y = cy + b.y * s;
      if (reduced) {
        // No growing rings: the capture circle, fading where it happened.
        circle(ctx, x, y, dCapture * s, null, alpha(color, 1 - f), 3);
        continue;
      }
      for (const lag of [0, 0.25]) {
        const g = Math.max(0, f - lag) / (1 - lag);
        if (g <= 0) continue;
        const ease = 1 - (1 - g) * (1 - g);
        circle(ctx, x, y, dCapture * s * (0.6 + 2.4 * ease), null, alpha(color, (1 - g) * 0.9), 4 * (1 - g) + 1);
      }
    }
  }

  /** lastScale is the scale of the last frame drawn. */
  get lastScale(): number {
    return this.scale;
  }
}

function roleColor(C: Theme, role: string): string {
  if (role === "HUNTER") return C.hunter;
  if (role === "RUNNER") return C.runner;
  return C.muted;
}

/** shape draws a character: a diamond for the hunter, a circle otherwise. */
function shape(
  ctx: CanvasRenderingContext2D, x: number, y: number, r: number, role: string,
  fill: string | null, stroke: string | null, width: number,
): void {
  ctx.beginPath();
  if (role === "HUNTER") {
    // A diamond of about the circle's area: half-diagonal r·√(π/2).
    const d = r * 1.25;
    ctx.moveTo(x, y - d);
    ctx.lineTo(x + d, y);
    ctx.lineTo(x, y + d);
    ctx.lineTo(x - d, y);
    ctx.closePath();
  } else {
    ctx.arc(x, y, Math.max(0, r), 0, Math.PI * 2);
  }
  if (fill !== null) {
    ctx.fillStyle = fill;
    ctx.fill();
  }
  if (stroke !== null) {
    ctx.strokeStyle = stroke;
    ctx.lineWidth = width;
    ctx.lineJoin = "round";
    ctx.stroke();
  }
}

function circle(
  ctx: CanvasRenderingContext2D, x: number, y: number, r: number,
  fill: string | CanvasGradient | null, stroke: string | null, width = 1,
): void {
  ctx.beginPath();
  ctx.arc(x, y, Math.max(0, r), 0, Math.PI * 2);
  if (fill !== null) {
    ctx.fillStyle = fill;
    ctx.fill();
  }
  if (stroke !== null) {
    ctx.strokeStyle = stroke;
    ctx.lineWidth = width;
    ctx.stroke();
  }
}

function label(ctx: CanvasRenderingContext2D, x: number, y: number, text: string, color: string): void {
  ctx.font = `600 ${LABEL_PX}px system-ui, sans-serif`;
  ctx.textAlign = "center";
  ctx.lineWidth = 3;
  ctx.strokeStyle = "rgba(11, 15, 26, 0.8)";
  ctx.lineJoin = "round";
  ctx.strokeText(text, x, y);
  ctx.fillStyle = color;
  ctx.fillText(text, x, y);
}
