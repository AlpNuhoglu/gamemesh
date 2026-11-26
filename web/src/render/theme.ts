// The palette the canvas draws with: the tokens of style.css, read once,
// so the arena, the top strip, the screens and the board share one set of
// colours. The fallbacks are the same values, for a page whose stylesheet
// has not applied yet.

export interface Theme {
  bg: string;
  surface: string;
  line: string;
  fg: string;
  muted: string;
  hunter: string;
  runner: string;
  warn: string;
}

const FALLBACK: Theme = {
  bg: "#0b0f1a",
  surface: "#121a2c",
  line: "#2c3a5e",
  fg: "#e8ecf6",
  muted: "#8f99b5",
  hunter: "#ff9440",
  runner: "#43c6ff",
  warn: "#ffd166",
};

export function readTheme(): Theme {
  const cs = getComputedStyle(document.documentElement);
  const out = { ...FALLBACK };
  for (const k of Object.keys(FALLBACK) as (keyof Theme)[]) {
    const v = cs.getPropertyValue(`--${k}`).trim();
    if (v !== "") out[k] = v;
  }
  return out;
}

/** alpha is a #rrggbb colour at opacity a, as rgba(). */
export function alpha(hex: string, a: number): string {
  const n = Number.parseInt(hex.slice(1), 16);
  return `rgba(${(n >> 16) & 255}, ${(n >> 8) & 255}, ${n & 255}, ${a})`;
}
