// A test "page": fake browser globals plus a fresh load of the player and the
// modules around it. `reload()` is the same tab loading again, with the same
// storage and server. Time is mocked; nothing waits for real.
import "./hooks.ts";
import type { TestContext } from "node:test";
import { FakeAudio, FakeElement, FakeLocks, FakeMediaMetadata, FakeMediaSession, FakeStorage, setGlobal } from "./browser.ts";
import { FakeCastSdk } from "./castSdk.ts";
import type { FakeNativeApp } from "./native.ts";
import { FakeServer } from "./server.ts";

export const START = Date.parse("2026-01-01T12:00:00.000Z");

export interface PageOptions {
  /** A browser with Web Locks. */
  locks?: boolean;
  /** A Chromium browser with Google's Cast SDK. */
  castSdk?: boolean;
  /** MIME types the browser can play. */
  playable?: string[];
  /** Whether the server has ffmpeg. */
  transcoding?: boolean;
  /** The page runs in the Android app with this native player. */
  native?: FakeNativeApp;
  /** Sign in as this person (calls player.resume); null stays signed out. */
  user?: number | null;
  /** How the page was loaded. */
  navigation?: "navigate" | "reload";
  /** Prepare storage before the player is created. */
  before?: (local: FakeStorage, session: FakeStorage) => void;
}

interface Shared {
  server: FakeServer;
  local: FakeStorage;
  session: FakeStorage;
  locks: FakeLocks;
}

let pages = 0;

/** Lets everything that doesn't wait for a timer happen. */
export async function settle() {
  for (let i = 0; i < 6; i++) await new Promise((r) => setImmediate(r));
}

export async function openPlayer(t: TestContext, options: PageOptions = {}) {
  t.mock.timers.enable({ apis: ["setTimeout", "setInterval", "Date"], now: START });
  t.mock.method(performance, "now", () => Date.now());
  const shared: Shared = { server: new FakeServer(), local: new FakeStorage(), session: new FakeStorage(), locks: new FakeLocks() };
  return load(t, shared, options);
}

async function load(t: TestContext, shared: Shared, options: PageOptions) {
  const { server, local, session, locks } = shared;
  const events = new EventTarget();
  const document = Object.assign(new EventTarget(), {
    visibilityState: "visible",
    createElement: () => ({}),
    head: { append() {} },
  });
  const media = new FakeMediaSession();
  const beacons: Blob[] = [];
  const navigator = {
    userAgent: "Chrome",
    onLine: true,
    mediaSession: media,
    locks: options.locks ? locks : undefined,
    sendBeacon: (_url: string, body: Blob) => (beacons.push(body), true),
  };
  const sdk = new FakeCastSdk();
  const window: Record<string, any> = options.castSdk ? { chrome: { cast: sdk.chrome }, cast: { framework: sdk.framework }, isSecureContext: true } : {};
  if (options.native) {
    navigator.userAgent = "Mozilla/5.0 (Linux; Android 15; K; wv) AppleWebKit/537.36 (KHTML, like Gecko) Version/4.0 Chrome/130.0.0.0 Mobile Safari/537.36 FjolkaApp/0.1";
    window.fjolkaNative = options.native.connect();
    Object.assign(document, { documentElement: options.native.root });
    setGlobal("getComputedStyle", () => ({ backgroundColor: options.native!.background }));
    setGlobal("MutationObserver", options.native.observer());
  }
  FakeAudio.playable = new Set(options.playable ?? ["audio/mpeg"]);
  FakeAudio.all = [];
  options.before?.(local, session);

  // The object URLs that are still alive.
  const blobs = new Map<string, Blob>();
  let made = 0;
  t.mock.method(URL, "createObjectURL", (blob: Blob) => {
    const url = `blob:fjolka/${++made}`;
    blobs.set(url, blob);
    return url;
  });
  t.mock.method(URL, "revokeObjectURL", (url: string) => void blobs.delete(url));

  setGlobal("window", window);
  setGlobal("document", document);
  setGlobal("navigator", navigator);
  setGlobal("location", new URL("http://fjolka.test/"));
  setGlobal("localStorage", local);
  setGlobal("sessionStorage", session);
  setGlobal("Audio", FakeAudio);
  setGlobal("MediaMetadata", FakeMediaMetadata);
  setGlobal("HTMLElement", FakeElement);
  setGlobal("fetch", server.fetch);
  setGlobal("addEventListener", events.addEventListener.bind(events));
  setGlobal("removeEventListener", events.removeEventListener.bind(events));
  t.mock.method(performance, "getEntriesByType", () => [{ type: options.navigation ?? "navigate" }]);

  const query = `?page=${++pages}`;
  const app = (name: string) => import(new URL(`../${name}.ts${query}`, import.meta.url).href);
  const { player } = (await app("player.svelte")) as typeof import("../player.svelte.ts");
  const { cast } = (await app("cast.svelte")) as typeof import("../cast.svelte.ts");
  const { serverCast } = (await app("serverCast.svelte")) as typeof import("../serverCast.svelte.ts");
  const { streaming } = (await app("stream.svelte")) as typeof import("../stream.svelte.ts");
  const { toast } = (await app("toast.svelte")) as typeof import("../toast.svelte.ts");
  const { likes } = (await app("likes.svelte")) as typeof import("../likes.svelte.ts");
  const { toggleDislike } = (await app("ratings")) as typeof import("../ratings.ts");
  const { downloads } = (await app("downloads.svelte")) as typeof import("../downloads.svelte.ts");
  const { songCache } = (await app("songCache.svelte")) as typeof import("../songCache.svelte.ts");
  const { api } = (await app("api/index")) as typeof import("../api/index.ts");
  streaming.available = options.transcoding ?? true;
  if (options.castSdk) {
    window.__onGCastApiAvailable(true);
    await cast.loadConfig();
  }
  // The other Audio element is the one that only probes formats.
  const audio = FakeAudio.all.find((a) => a.getAttribute("x-webkit-airplay"))!;

  const page = {
    player,
    cast,
    serverCast,
    streaming,
    toast,
    likes,
    toggleDislike,
    downloads,
    songCache,
    api,
    audio,
    server,
    local,
    session,
    sdk,
    media,
    navigator,
    locks,
    beacons,
    blobs,
    settle,
    /** Moves the clock, running timers on the way. */
    async advance(ms: number) {
      await settle();
      while (ms > 0) {
        const step = Math.min(ms, 100);
        t.mock.timers.tick(step);
        ms -= step;
        await settle();
      }
    },
    /** An event on `window`, e.g. "pagehide" or "online". */
    async window(type: string, fields: Record<string, unknown> = {}) {
      const event = new Event(type);
      for (const [key, value] of Object.entries(fields)) Object.defineProperty(event, key, { value });
      events.dispatchEvent(event);
      await settle();
    },
    async visibility(state: "visible" | "hidden") {
      document.visibilityState = state;
      document.dispatchEvent(new Event("visibilitychange"));
      await settle();
    },
    /** The ids of the queued songs. */
    get ids(): number[] {
      return player.queue.map((track) => track.id);
    },
    /** Listen to the current song for `seconds` more. */
    async listen(seconds: number) {
      audio.playTo(audio.currentTime + seconds);
      await settle();
    },
    async reload(more: PageOptions = {}) {
      await page.window("pagehide");
      serverCast.stop();
      return load(t, shared, { ...options, before: undefined, navigation: "reload", ...more });
    },
  };

  const user = options.user === undefined ? 1 : options.user;
  if (user !== null) player.resume(user);
  await settle();
  return page;
}

export type Page = Awaited<ReturnType<typeof load>>;
