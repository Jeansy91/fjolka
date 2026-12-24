// Per-device preferences: theme, light/dark mode, UI language and lossless tags.
import { getLocale, setLocale as setRuntimeLocale, locales, type Locale } from "./paraglide/runtime.js";

export const themes = ["nordlicht", "glut", "fjord"] as const;
export type Theme = (typeof themes)[number];
export type Mode = "light" | "dark";

export const themeNames: Record<Theme, string> = { nordlicht: "Nordlicht", glut: "Glut", fjord: "Fjord" };
// The `block` colour of each theme, used for the theme picker swatches.
export const themeSwatch: Record<Theme, string> = { nordlicht: "#3DDBB0", glut: "#FF7A45", fjord: "#FFD23F" };

function read<T extends string>(key: string, allowed: readonly T[], fallback: T): T {
  try {
    const v = localStorage.getItem(key);
    return allowed.includes(v as T) ? (v as T) : fallback;
  } catch {
    return fallback;
  }
}

function write(key: string, value: string) {
  try {
    localStorage.setItem(key, value);
  } catch {
    /* private mode */
  }
}

class Prefs {
  theme = $state<Theme>(read("fjolka.theme", themes, "nordlicht"));
  mode = $state<Mode>(read("fjolka.mode", ["light", "dark"] as const, "light"));
  locale = $state<Locale>(getLocale());
  losslessTags = $state(read("fjolka.losslessTags", ["on", "off"] as const, "on") === "on");

  constructor() {
    document.documentElement.lang = this.locale;
  }

  setTheme(t: Theme) {
    this.theme = t;
    document.documentElement.dataset.theme = t;
    write("fjolka.theme", t);
  }

  setMode(mode: Mode) {
    this.mode = mode;
    document.documentElement.dataset.mode = mode;
    write("fjolka.mode", mode);
  }

  toggleMode() {
    this.setMode(this.mode === "light" ? "dark" : "light");
  }

  setLosslessTags(on: boolean) {
    this.losslessTags = on;
    write("fjolka.losslessTags", on ? "on" : "off");
  }

  /** Whether a track or album shows the lossless tag. */
  tagged(item: { lossless: boolean }): boolean {
    return this.losslessTags && item.lossless;
  }

  toggleLocale() {
    this.setLocale(locales[(locales.indexOf(this.locale) + 1) % locales.length]);
  }

  setLocale(next: Locale) {
    if (next === this.locale) return;
    // No reload: the app re-renders and the music keeps playing.
    setRuntimeLocale(next, { reload: false });
    this.locale = next;
    document.documentElement.lang = next;
  }
}

export const prefs = new Prefs();
