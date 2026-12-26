// Per-device preferences: theme, light/dark mode, UI language and lossless tags.
import { getLocale, setLocale as setRuntimeLocale, locales, type Locale } from "./paraglide/runtime.js";

export const themes = ["nordlicht", "glut", "fjord"] as const;
export type Theme = (typeof themes)[number];
export type Mode = "light" | "dark";
/** What the person picked; "system" follows the OS. */
export type ModeChoice = Mode | "system";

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

// Absent in node tests.
const systemDark = typeof matchMedia === "function" ? matchMedia("(prefers-color-scheme: dark)") : null;
const effective = (choice: ModeChoice): Mode => (choice !== "system" ? choice : systemDark?.matches ? "dark" : "light");

function write(key: string, value: string) {
  try {
    localStorage.setItem(key, value);
  } catch {
    /* private mode */
  }
}

// The tab's and home screen's icon; public/theme-init.js does the same on load.
function showIcon(t: Theme) {
  const suffix = t === "nordlicht" ? "" : `-${t}`;
  // Absent in node tests.
  document.querySelector?.('link[rel="icon"]')?.setAttribute("href", `/favicon${suffix}.svg`);
  document.querySelector?.('link[rel="apple-touch-icon"]')?.setAttribute("href", `/apple-touch-icon${suffix}.png`);
}

class Prefs {
  theme = $state<Theme>(read("fjolka.theme", themes, "nordlicht"));
  modeChoice = $state<ModeChoice>(read("fjolka.mode", ["light", "dark", "system"] as const, "system"));
  /** The mode shown. */
  mode = $state<Mode>(effective(this.modeChoice));
  locale = $state<Locale>(getLocale());
  losslessTags = $state(read("fjolka.losslessTags", ["on", "off"] as const, "on") === "on");

  constructor() {
    document.documentElement.lang = this.locale;
    systemDark?.addEventListener("change", () => {
      if (this.modeChoice === "system") this.showMode(effective("system"));
    });
  }

  setTheme(t: Theme) {
    this.theme = t;
    document.documentElement.dataset.theme = t;
    showIcon(t);
    write("fjolka.theme", t);
  }

  setMode(choice: ModeChoice) {
    this.modeChoice = choice;
    this.showMode(effective(choice));
    write("fjolka.mode", choice);
  }

  private showMode(mode: Mode) {
    this.mode = mode;
    document.documentElement.dataset.mode = mode;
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
