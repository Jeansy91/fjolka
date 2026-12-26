// A tiny History API router. Fjolka has few routes, so a dependency
// would cost more than it saves.
import { tick } from "svelte";

export type SettingsSection = "profile" | "appearance" | "playback" | "downloads" | "password" | "apps" | "spotify";
const settingsSections: SettingsSection[] = ["profile", "appearance", "playback", "downloads", "password", "apps", "spotify"];
export type AdminSection = "library" | "covers" | "imports" | "cleanup" | "leftovers" | "requests" | "downloads" | "chromecast" | "people";
const adminSections: AdminSection[] = ["library", "covers", "imports", "cleanup", "leftovers", "requests", "downloads", "chromecast", "people"];
export type LibraryTab = "albums" | "artists" | "liked" | "history";
const libraryTabs: LibraryTab[] = ["albums", "artists", "liked", "history"];

/** The tabs of the wishes page: /requests, /requests/wanted, /requests/downloads, … */
export type RequestsTab = "wishes" | "wanted" | "downloads" | "releases" | "monitored";
export const requestsTabs: RequestsTab[] = ["wishes", "wanted", "downloads", "releases", "monitored"];
export const requestsTabPath = (tab: RequestsTab) => (tab === "wishes" ? "/requests" : `/requests/${tab}`);

/** The chips of the search page: /search?q=…&type=artists|albums|songs|playlists; no type means all. */
export type SearchType = "all" | "artists" | "albums" | "songs" | "playlists";
export const searchTypes: SearchType[] = ["all", "artists", "albums", "songs", "playlists"];
export const searchPath = (q: string, type: SearchType = "all") =>
  `/search?q=${encodeURIComponent(q)}${type === "all" ? "" : `&type=${type}`}`;

export type Route =
  | { name: "discover" }
  | { name: "library"; tab: LibraryTab; sort: "title" | "recent"; unlisted: boolean }
  | { name: "album"; id: number }
  | { name: "artist"; id: number }
  | { name: "artistAlbums"; id: number }
  | { name: "search"; q: string; type: SearchType }
  | { name: "mix"; id: number }
  | { name: "theme"; id: number }
  | { name: "radio" }
  | { name: "disliked" }
  | { name: "playlists" }
  | { name: "playlist"; id: number }
  | { name: "imports" }
  | { name: "importDetail"; id: number }
  | { name: "requests"; q: string; tab: RequestsTab }
  | { name: "requestArtist"; mbid: string }
  | { name: "settings"; section: SettingsSection }
  | { name: "admin"; section: AdminSection }
  | { name: "notfound" };

function parse(url: URL): Route {
  const parts = url.pathname.split("/").filter(Boolean);
  const id = Number(parts[1]);
  switch (parts[0]) {
    case undefined:
      return { name: "discover" };
    case "library":
      return {
        name: "library",
        tab: libraryTabs.includes(parts[1] as LibraryTab) ? (parts[1] as LibraryTab) : "albums",
        sort: url.searchParams.get("sort") === "recent" ? "recent" : "title",
        // /library/liked?playlist=none: only songs that are in no playlist.
        unlisted: parts[1] === "liked" && url.searchParams.get("playlist") === "none",
      };
    case "albums":
      return Number.isInteger(id) && id > 0 ? { name: "album", id } : { name: "notfound" };
    case "artists":
      if (!(Number.isInteger(id) && id > 0)) return { name: "notfound" };
      if (parts[2] === "albums" && parts.length === 3) return { name: "artistAlbums", id };
      return parts.length > 2 ? { name: "notfound" } : { name: "artist", id };
    case "mixes":
      return Number.isInteger(id) && id > 0 ? { name: "mix", id } : { name: "notfound" };
    case "themes":
      return Number.isInteger(id) && id > 0 && parts.length === 2 ? { name: "theme", id } : { name: "notfound" };
    case "search":
      {
        const type = url.searchParams.get("type") as SearchType;
        return { name: "search", q: url.searchParams.get("q") ?? "", type: searchTypes.includes(type) ? type : "all" };
      }
    case "requests":
      if (parts[1] === "artist" && /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(parts[2] ?? "")) {
        return { name: "requestArtist", mbid: parts[2].toLowerCase() };
      }
      {
        // /requests/<tab>; ?tab=<tab> works as well, for links that are typed by hand.
        const name = parts[1] ?? url.searchParams.get("tab") ?? "wishes";
        if (parts.length > 2 || !requestsTabs.includes(name as RequestsTab)) return { name: "notfound" };
        return { name: "requests", q: url.searchParams.get("q") ?? "", tab: name as RequestsTab };
      }
    case "radio":
    case "disliked":
      return { name: parts[0] };
    case "playlists":
      if (parts.length === 1) return { name: "playlists" };
      if (parts[1] === "imports") {
        if (parts.length === 2) return { name: "imports" };
        const iid = Number(parts[2]);
        return parts.length === 3 && Number.isInteger(iid) && iid > 0 ? { name: "importDetail", id: iid } : { name: "notfound" };
      }
      return Number.isInteger(id) && id > 0 && parts.length === 2 ? { name: "playlist", id } : { name: "notfound" };
    case "settings":
      return {
        name: "settings",
        section: settingsSections.includes(parts[1] as SettingsSection) ? (parts[1] as SettingsSection) : "profile",
      };
    case "admin":
      return {
        name: "admin",
        section: adminSections.includes(parts[1] as AdminSection) ? (parts[1] as AdminSection) : "library",
      };
    default:
      return { name: "notfound" };
  }
}

/**
 * Pages that moved: old links lead to where they are now. The downloads of the
 * app were a tab of the library, and the admin sections were part of the
 * settings (a name the settings use themselves stays there).
 */
function moved(path: string): string {
  const tab = /^\/library\/downloads(?=\/|\?|#|$)/.exec(path);
  if (tab) return `/settings/downloads${path.slice(tab[0].length)}`;
  const old = /^\/settings\/([a-z]+)(?=\/|\?|#|$)/.exec(path);
  const admin = old && adminSections.includes(old[1] as AdminSection) && !settingsSections.includes(old[1] as SettingsSection);
  return admin ? `/admin/${old[1]}${path.slice(old[0].length)}` : path;
}

/** The route of the address bar; an old address is replaced there, without a new history entry. */
function current(): Route {
  const path = location.pathname + location.search + location.hash;
  if (moved(path) !== path) history.replaceState(history.state, "", moved(path));
  return parse(new URL(location.href));
}

// The result lists whose scroll position is kept per history entry. Their data
// is cached, so it is there again right after going back.
const keepsScroll = (route: Route) => route.name === "search" || route.name === "requests";

class Router {
  route = $state<Route>(current());
  private saveTimer: ReturnType<typeof setTimeout> | undefined;
  /** Stops the restore of a scroll position that is under way. */
  private cancelRestore: (() => void) | null = null;

  constructor() {
    this.setRestoration();
    addEventListener("popstate", () => {
      clearTimeout(this.saveTimer);
      this.cancelRestore?.();
      this.route = current();
      this.setRestoration();
      // The browser leaves these pages alone, so one without a position starts at the top.
      if (keepsScroll(this.route)) this.restore((history.state as { y?: number } | null)?.y ?? 0);
    });
    addEventListener("scrollend", () => this.saveScroll());
    // For browsers without "scrollend".
    addEventListener(
      "scroll",
      () => {
        clearTimeout(this.saveTimer);
        this.saveTimer = setTimeout(() => this.saveScroll(), 150);
      },
      { passive: true },
    );
    // The person scrolling themselves wins over the restore.
    for (const type of ["wheel", "touchstart", "keydown", "pointerdown"]) {
      addEventListener(type, () => this.cancelRestore?.(), { passive: true });
    }
    // Intercept same-origin link clicks so navigation stays client-side
    // and the player keeps playing.
    document.addEventListener("click", (e) => {
      if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
      const a = (e.target as Element | null)?.closest?.("a");
      if (!a || a.target || a.hasAttribute("download")) return;
      const url = new URL(a.href, location.href);
      if (url.origin !== location.origin || url.pathname.startsWith("/api/")) return;
      e.preventDefault();
      this.go(url.pathname + url.search);
    });
  }

  go(path: string, replace = false) {
    path = moved(path);
    if (path === location.pathname + location.search) return;
    this.cancelRestore?.();
    clearTimeout(this.saveTimer);
    if (!replace) this.saveScroll();
    if (replace) history.replaceState(null, "", path);
    else history.pushState(null, "", path);
    this.route = parse(new URL(location.href));
    this.setRestoration();
    if (!replace) scrollTo({ top: 0 });
  }

  // Each history entry has its own mode: where we restore, the browser must not.
  private setRestoration() {
    history.scrollRestoration = keepsScroll(this.route) ? "manual" : "auto";
  }

  private saveScroll() {
    // While restoring, the page is not where the person left it yet.
    if (!keepsScroll(this.route) || this.cancelRestore) return;
    history.replaceState({ ...history.state, y: scrollY }, "");
  }

  // Scrolls once the view is rendered, and again while it is still too short.
  private restore(y: number) {
    let cancelled = false;
    this.cancelRestore = () => {
      cancelled = true;
      this.cancelRestore = null;
    };
    const until = performance.now() + 1500;
    const step = () => {
      if (cancelled) return;
      scrollTo({ top: y });
      if (Math.abs(scrollY - y) > 1 && performance.now() < until) requestAnimationFrame(step);
      else this.cancelRestore = null;
    };
    tick().then(step);
  }
}

export const router = new Router();
