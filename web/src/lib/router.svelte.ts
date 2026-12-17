// A tiny History API router. Fjolka has few routes, so a dependency
// would cost more than it saves.

export type SettingsSection = "profile" | "appearance" | "playback" | "password" | "apps" | "library" | "covers" | "requests" | "downloads" | "people";
const settingsSections: SettingsSection[] = ["profile", "appearance", "playback", "password", "apps", "library", "covers", "requests", "downloads", "people"];
export type LibraryTab = "albums" | "artists" | "liked" | "history";
const libraryTabs: LibraryTab[] = ["albums", "artists", "liked", "history"];

export type Route =
  | { name: "discover" }
  | { name: "library"; tab: LibraryTab; sort: "title" | "recent" }
  | { name: "album"; id: number }
  | { name: "artist"; id: number }
  | { name: "artistAlbums"; id: number }
  | { name: "search"; q: string }
  | { name: "mix"; id: number }
  | { name: "radio" }
  | { name: "playlists" }
  | { name: "requests"; q: string }
  | { name: "requestArtist"; mbid: string }
  | { name: "settings"; section: SettingsSection }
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
      };
    case "albums":
      return Number.isInteger(id) && id > 0 ? { name: "album", id } : { name: "notfound" };
    case "artists":
      if (!(Number.isInteger(id) && id > 0)) return { name: "notfound" };
      if (parts[2] === "albums" && parts.length === 3) return { name: "artistAlbums", id };
      return parts.length > 2 ? { name: "notfound" } : { name: "artist", id };
    case "mixes":
      return Number.isInteger(id) && id > 0 ? { name: "mix", id } : { name: "notfound" };
    case "search":
      return { name: "search", q: url.searchParams.get("q") ?? "" };
    case "requests":
      if (parts[1] === "artist" && /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(parts[2] ?? "")) {
        return { name: "requestArtist", mbid: parts[2].toLowerCase() };
      }
      return parts.length > 1 ? { name: "notfound" } : { name: "requests", q: url.searchParams.get("q") ?? "" };
    case "radio":
    case "playlists":
      return { name: parts[0] };
    case "settings":
      return {
        name: "settings",
        section: settingsSections.includes(parts[1] as SettingsSection) ? (parts[1] as SettingsSection) : "profile",
      };
    default:
      return { name: "notfound" };
  }
}

class Router {
  route = $state<Route>(parse(new URL(location.href)));

  constructor() {
    addEventListener("popstate", () => (this.route = parse(new URL(location.href))));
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
    if (path === location.pathname + location.search) return;
    if (replace) history.replaceState(null, "", path);
    else history.pushState(null, "", path);
    this.route = parse(new URL(location.href));
    if (!replace) scrollTo({ top: 0 });
  }
}

export const router = new Router();
