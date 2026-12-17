// Per-device preferences: theme, light/dark mode and UI language.
import { getLocale, setLocale, locales, type Locale } from "./paraglide/runtime.js";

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

  constructor() {
    document.documentElement.lang = this.locale;
  }

  setTheme(t: Theme) {
    this.theme = t;
    document.documentElement.dataset.theme = t;
    write("fjolka.theme", t);
  }

  toggleMode() {
    this.mode = this.mode === "light" ? "dark" : "light";
    document.documentElement.dataset.mode = this.mode;
    write("fjolka.mode", this.mode);
  }

  toggleLocale() {
    const next = locales[(locales.indexOf(this.locale) + 1) % locales.length];
    // No reload: the app re-renders and the music keeps playing.
    setLocale(next, { reload: false });
    this.locale = next;
    document.documentElement.lang = next;
  }
}

export const prefs = new Prefs();
