// The line to the Android app (docs/android.md): JSON messages through
// `window.fjolkaNative`, which the app only adds to pages of its server.
import type { PlayReport, RadioKind, Track } from "../api";
import type { Quality } from "../stream.svelte";

export interface NativeApp {
  postMessage(text: string): void;
  onmessage: ((event: { data: unknown }) => void) | null;
}

/** The app's object; null in any browser. */
export function findNativeApp(): NativeApp | null {
  const app = typeof window === "undefined" ? undefined : (window as unknown as { fjolkaNative?: NativeApp }).fjolkaNative;
  return app && typeof app.postMessage === "function" ? app : null;
}

export interface NativeRadio {
  kind: RadioKind;
  id: number;
  label: string;
}

export interface NativeSettings {
  quality: Quality;
  transcode: boolean;
  range: number;
}

/** A play report so far. */
export interface NativePlay {
  startedAt: string;
  listenedMs: number;
}

type Start = { position: number; play: boolean } & NativePlay;

/** The messages that change what the app plays; they are numbered. */
export type Command =
  | ({ type: "queue"; tracks: Track[]; keys: number[]; index: number; context: string; radio: NativeRadio | null; original: number[] | null } & Partial<Start>)
  | ({ type: "jump"; key: number } & Start)
  | { type: "play" }
  | { type: "pause" }
  | { type: "seek"; position: number }
  | { type: "stop"; forget: boolean };

export type Notice =
  | ({ type: "hello"; v: 1; userId: number } & NativeSettings)
  | ({ type: "settings" } & NativeSettings)
  | { type: "volume"; volume: number }
  | { type: "car"; autoplay: boolean }
  | { type: "app"; autoUpdate: boolean }
  | { type: "update"; action: UpdateAction }
  | { type: "sync" }
  | { type: "rated"; id: number; liked: boolean; disliked: boolean }
  | { type: "theme"; background: string; dark: boolean; name?: string }
  | { type: "download"; kind: DownloadKind; id: number; on: boolean }
  | { type: "downloads"; action: DownloadsAction }
  | { type: "downloadSettings"; quality?: Quality; wifiOnly?: boolean; offline?: boolean }
  | { type: "cache"; limit?: number; mobile?: boolean; playlists?: boolean; action?: "clear" }
  | { type: "report"; body: PlayReport }
  | { type: "check" }
  | { type: "castSearch" }
  | { type: "outputPicker" };

export interface NativeQueue {
  tracks: Track[];
  keys: number[];
  context: string;
  radio: NativeRadio | null;
  /** While shuffled, the keys in the order to go back to; missing from an older app. */
  original?: number[] | null;
}

export interface NativeState extends NativePlay {
  type: "state";
  ack: number;
  key: number | null;
  position: number;
  duration: number;
  playing: boolean;
  queue?: NativeQueue;
  /** Only in the answer to `hello`. */
  carAutoplay?: boolean;
}

export interface NativeError {
  type: "error";
  code: "skipped" | "unplayable" | "offline" | "unauthorized";
  title?: string;
}

export type UpdateAction = "allow" | "check" | "install";

const updateStatuses = ["off", "current", "checking", "downloading", "ready", "failed"] as const;

/** About the app itself and its updates. */
export interface NativeAppInfo {
  type: "app";
  version: string;
  /** The app installs an update only when asked to; older apps don't send it and may do so by themselves. */
  updates?: "tap";
  /** The app can look for Chromecasts itself (`castSearch`); older apps can't. */
  castSearch?: true;
  /** Older apps: whether they update by themselves. */
  autoUpdate: boolean;
  /** Android lets Fjolka install apps. */
  allowed: boolean;
  status: (typeof updateStatuses)[number];
  /** The version being fetched or waiting to be installed. */
  newVersion?: string;
  /** How much of the new version is there, in bytes; older apps don't say. */
  progress?: { loaded: number; size: number };
}

export const downloadKinds = ["album", "playlist", "liked", "mix", "theme"] as const;
export type DownloadKind = (typeof downloadKinds)[number];
export type DownloadsAction = "refresh" | "retry" | "clear" | "clearOthers";

const downloadStatuses = ["idle", "running", "waiting"] as const;
// Those of stream.svelte.ts, which this module only takes the type of: it stays free of runes.
const qualities: readonly Quality[] = ["original", "max", "high", "normal", "low"];
const waitReasons = ["wifi", "network", "space", "unauthorized"] as const;

/** A collection that is kept on the phone. */
export interface DownloadItem {
  kind: DownloadKind;
  /** 0 for the liked songs. */
  id: number;
  title: string;
  subtitle: string;
  /** For the cover. */
  albums: { id: number; hasCover: boolean; coverRev: number }[];
  /** How many songs it should have, how many are there, how many failed. */
  songs: number;
  done: number;
  failed: number;
  bytes: number;
  /** No longer on the server. */
  gone: boolean;
}

export interface NativeDownloads {
  type: "downloads";
  items: DownloadItem[];
  quality: Quality;
  wifiOnly: boolean;
  /** "Offline mode" is on. */
  forced: boolean;
  /** The app answers instead of the server. */
  offline: boolean;
  status: (typeof downloadStatuses)[number];
  reason: (typeof waitReasons)[number] | null;
  bytes: number;
  free: number;
  others: number;
}

/** Track IDs on the phone: `all` of them, or what changed. */
export interface NativeDownloadedSongs {
  type: "downloadedSongs";
  all?: number[];
  added: number[];
  removed: number[];
}

/** What a download run is receiving right now; once a second while the app is visible. */
export interface NativeDownloadProgress {
  type: "downloadProgress";
  /** Songs in transfer. */
  active: number;
  /** How much of them is there. */
  bytes: number;
  /** In bytes per second. */
  speed: number;
}

/** The song cache: how much room it may take and what is in it. */
export interface NativeCache {
  type: "cache";
  /** In bytes; 0 is off. */
  limit: number;
  bytes: number;
  songs: number;
  mobile: boolean;
  playlists: boolean;
}

/** A Chromecast the app found on the phone's network. */
export interface FoundDevice {
  id: string;
  name: string;
  model: string;
  kind: "video" | "audio" | "group";
  /** Its IPv4 address. */
  host: string;
}

/** What the app's search has found so far; `done` once it is over. */
export interface NativeCastDevices {
  type: "castDevices";
  devices: FoundDevice[];
  done: boolean;
}

/** A Bluetooth audio device the phone is connected to. */
export interface BluetoothOutput {
  /** "" if unknown. */
  name: string;
  /** The phone's sound goes there; only known on Android 13 and later. */
  active: boolean;
}

export interface NativeAudioOutputs {
  type: "audioOutputs";
  bluetooth: BluetoothOutput[];
}

export type FromApp =
  | NativeState
  | NativeError
  | NativeAppInfo
  | NativeDownloads
  | NativeDownloadedSongs
  | NativeDownloadProgress
  | NativeCache
  | NativeCastDevices
  | NativeAudioOutputs;

type Json = Record<string, unknown>;
const isObject = (v: unknown): v is Json => typeof v === "object" && v !== null && !Array.isArray(v);
const isId = (v: unknown): v is number => Number.isSafeInteger(v) && (v as number) > 0;
const amount = (v: unknown): number => (typeof v === "number" && Number.isFinite(v) && v >= 0 ? v : 0);

const isTrack = (v: unknown): boolean =>
  isObject(v) && isId(v.id) && typeof v.title === "string" && isObject(v.artist) && isObject(v.album) && typeof v.durationMs === "number";

function parseProgress(v: unknown): NativeAppInfo["progress"] {
  if (!isObject(v)) return undefined;
  const { size } = v;
  if (typeof size !== "number" || !Number.isFinite(size) || size <= 0) return undefined;
  return { loaded: Math.min(amount(v.loaded), size), size };
}

// All of the queue's keys, each once; anything else says nothing.
function parseOriginal(v: unknown, keys: number[]): number[] | null | undefined {
  if (v === null) return null;
  if (!Array.isArray(v) || v.length !== keys.length) return undefined;
  const left = new Set(keys);
  return v.every((k) => left.delete(k)) ? (v as number[]) : undefined;
}

function parseQueue(v: unknown): NativeQueue | undefined {
  if (!isObject(v)) return undefined;
  const { tracks, keys, radio } = v;
  if (!Array.isArray(tracks) || !Array.isArray(keys) || tracks.length !== keys.length) return undefined;
  if (!tracks.every(isTrack) || !keys.every(isId) || new Set(keys).size !== keys.length) return undefined;
  return {
    tracks: tracks as Track[],
    keys,
    context: typeof v.context === "string" ? v.context : "",
    radio:
      isObject(radio) && (radio.kind === "track" || radio.kind === "artist") && isId(radio.id) && typeof radio.label === "string"
        ? { kind: radio.kind, id: radio.id, label: radio.label }
        : null,
    original: parseOriginal(v.original, keys),
  };
}

const ids = (v: unknown): number[] => (Array.isArray(v) ? v.filter(isId) : []);

function parseDownloadItem(v: unknown): DownloadItem | null {
  if (!isObject(v)) return null;
  const kind = downloadKinds.find((k) => k === v.kind);
  if (!kind || typeof v.title !== "string" || !(kind === "liked" ? v.id === 0 : isId(v.id))) return null;
  return {
    kind,
    id: v.id as number,
    title: v.title,
    subtitle: typeof v.subtitle === "string" ? v.subtitle : "",
    albums: Array.isArray(v.albums)
      ? v.albums.flatMap((a) => (isObject(a) && isId(a.id) ? [{ id: a.id, hasCover: a.hasCover === true, coverRev: amount(a.coverRev) }] : []))
      : [],
    songs: amount(v.songs),
    done: amount(v.done),
    failed: amount(v.failed),
    bytes: amount(v.bytes),
    gone: v.gone === true,
  };
}

function parseDownloads(v: Json): NativeDownloads | null {
  const status = downloadStatuses.find((s) => s === v.status);
  const quality = qualities.find((q) => q === v.quality);
  if (!status || !quality || !Array.isArray(v.items)) return null;
  return {
    type: "downloads",
    items: v.items.flatMap((i) => parseDownloadItem(i) ?? []),
    quality,
    wifiOnly: v.wifiOnly === true,
    forced: v.forced === true,
    offline: v.offline === true,
    status,
    reason: waitReasons.find((r) => r === v.reason) ?? null,
    bytes: amount(v.bytes),
    free: amount(v.free),
    others: amount(v.others),
  };
}

const deviceKinds = ["video", "audio", "group"] as const;
const MAX_FOUND = 32;

function parseFound(v: unknown): FoundDevice | null {
  if (!isObject(v)) return null;
  const { id, name, model, host } = v;
  const kind = deviceKinds.find((k) => k === v.kind);
  if (typeof id !== "string" || !/^[a-z0-9]{1,64}$/.test(id) || typeof name !== "string" || !name || !kind) return null;
  if (typeof host !== "string" || !/^(\d{1,3}\.){3}\d{1,3}$/.test(host)) return null;
  return { id, name: name.slice(0, 200), model: typeof model === "string" ? model.slice(0, 200) : "", kind, host };
}

const MAX_BLUETOOTH = 16;

function parseBluetooth(v: unknown): BluetoothOutput | null {
  if (!isObject(v) || typeof v.name !== "string") return null;
  return { name: v.name.slice(0, 100), active: v.active === true };
}

/** What the app said; null for anything this page doesn't understand. */
export function parseMessage(data: unknown): FromApp | null {
  let v: unknown;
  try {
    v = typeof data === "string" ? JSON.parse(data) : null;
  } catch {
    return null;
  }
  if (!isObject(v)) return null;
  if (v.type === "error") {
    const code = v.code;
    if (code !== "skipped" && code !== "unplayable" && code !== "offline" && code !== "unauthorized") return null;
    return { type: "error", code, title: typeof v.title === "string" ? v.title : undefined };
  }
  if (v.type === "downloads") return parseDownloads(v);
  if (v.type === "downloadedSongs") {
    if (v.all !== undefined) return Array.isArray(v.all) ? { type: "downloadedSongs", all: ids(v.all), added: [], removed: [] } : null;
    if (!Array.isArray(v.added) && !Array.isArray(v.removed)) return null;
    return { type: "downloadedSongs", added: ids(v.added), removed: ids(v.removed) };
  }
  if (v.type === "downloadProgress") {
    const { active, bytes, speed } = v;
    if (![active, bytes, speed].every((n) => typeof n === "number" && Number.isFinite(n) && n >= 0)) return null;
    return { type: "downloadProgress", active: active as number, bytes: bytes as number, speed: speed as number };
  }
  if (v.type === "cache") {
    // Without a size it isn't clear whether the cache is on.
    if (typeof v.limit !== "number" || !Number.isFinite(v.limit) || v.limit < 0) return null;
    return { type: "cache", limit: v.limit, bytes: amount(v.bytes), songs: amount(v.songs), mobile: v.mobile === true, playlists: v.playlists === true };
  }
  if (v.type === "castDevices") {
    if (!Array.isArray(v.devices)) return null;
    return { type: "castDevices", devices: v.devices.slice(0, MAX_FOUND).flatMap((d) => parseFound(d) ?? []), done: v.done === true };
  }
  if (v.type === "audioOutputs") {
    if (!Array.isArray(v.bluetooth)) return null;
    return { type: "audioOutputs", bluetooth: v.bluetooth.slice(0, MAX_BLUETOOTH).flatMap((d) => parseBluetooth(d) ?? []) };
  }
  if (v.type === "app") {
    const status = updateStatuses.find((s) => s === v.status);
    if (!status || typeof v.version !== "string") return null;
    const progress = status === "downloading" ? parseProgress(v.progress) : undefined;
    return {
      type: "app",
      version: v.version,
      ...(v.updates === "tap" && { updates: "tap" as const }),
      ...(v.castSearch === true && { castSearch: true as const }),
      autoUpdate: v.autoUpdate === true,
      allowed: v.allowed === true,
      status,
      newVersion: typeof v.newVersion === "string" && v.newVersion ? v.newVersion : undefined,
      ...(progress && { progress }),
    };
  }
  if (v.type !== "state" || !Number.isSafeInteger(v.ack) || (v.key !== null && !isId(v.key))) return null;
  return {
    type: "state",
    ack: v.ack as number,
    key: v.key,
    position: amount(v.position),
    duration: amount(v.duration),
    playing: v.playing === true,
    startedAt: typeof v.startedAt === "string" && !Number.isNaN(Date.parse(v.startedAt)) ? v.startedAt : "",
    listenedMs: amount(v.listenedMs),
    queue: parseQueue(v.queue),
    carAutoplay: typeof v.carAutoplay === "boolean" ? v.carAutoplay : undefined,
  };
}

export class NativeBridge {
  private seq = 0;
  // A state that hasn't seen this command yet is out of date.
  private awaited = 0;
  private app: NativeApp;

  constructor(app: NativeApp, receive: (message: FromApp) => void) {
    this.app = app;
    app.onmessage = (event) => {
      const message = parseMessage(event.data);
      if (message) receive(message);
    };
  }

  send(message: Notice) {
    // `hello` starts the app's count anew; ours just goes on growing.
    if (message.type === "hello") this.awaited = 0;
    this.app.postMessage(JSON.stringify(message));
  }

  command(message: Command) {
    this.awaited = ++this.seq;
    this.app.postMessage(JSON.stringify({ ...message, seq: this.seq }));
  }

  /** Whether the app knew every command when it sent a state with this `ack`. */
  isCurrent(ack: number): boolean {
    return ack >= this.awaited;
  }
}
