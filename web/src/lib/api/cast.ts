// Chromecast.

import { request, get } from "./http";
import type { Track } from "./library";

/** A Chromecast the server found on its network, or one added by address. */
export interface CastDevice {
  id: string;
  name: string;
  model: string;
  kind: "video" | "audio" | "group";
  manual: boolean;
  inUse: boolean;
  /** Admins only. */
  host?: string;
}

/** Playback the server runs on a Chromecast; it goes on without the browser. */
export interface CastSession {
  deviceId: string;
  deviceName: string;
  status: "connecting" | "playing" | "paused" | "buffering" | "ended" | "error";
  error?: string;
  index: number;
  /** Seconds. */
  position: number;
  duration: number;
  /** 0 to 1. */
  volume: number;
  muted: boolean;
  /** The device only controls its volume itself. */
  volumeFixed?: boolean;
  queueVersion: number;
  context: string;
  updatedAt: string;
  /** The play report of the current song. */
  startedAt?: string;
  listenedMs?: number;
  /** Only when the queue was asked for. */
  tracks?: Track[];
  keys?: number[];
}

export interface CastQueue {
  trackIds: number[];
  keys: number[];
  index: number;
}

export interface CastPlayRequest extends CastQueue {
  deviceId: string;
  position: number;
  play: boolean;
  quality: string;
  context: string;
  /** Handing over a play: the server goes on counting it. */
  startedAt?: string;
  listenedMs?: number;
}

/** Where a session was when this client took it back; the server recorded nothing for that play. */
export interface CastLast {
  trackId: number;
  index: number;
  position: number;
  startedAt: string;
  listenedMs: number;
  playing: boolean;
}

/** The read-only key Home Assistant asks for the queue with; the key itself is only known at creation. */
export interface HomeAssistantKey {
  createdAt: string;
  lastUsedAt: string | null;
}

export type CastAction = "play" | "pause" | "next" | "previous" | "jump" | "seek" | "volume" | "stop";

export default {
  /** A short-lived token for a Chromecast, which fetches songs and covers without our cookie. */
  castSession: () => request<{ token: string; expiresAt: string }>("POST", "/api/cast/session"),
  /** Fjolka's Cast receiver ID; "" means Google's default receiver. */
  castConfig: () => get<{ appId: string }>("/api/cast/config"),
  castDevices: (refresh = false) => get<{ items: CastDevice[]; discovery: "ok" | "none" }>(`/api/cast/devices${refresh ? "?refresh=1" : ""}`),
  /** `known` is what is known about the device; the server uses it for what the device doesn't say. */
  castAddDevice: (host: string, known?: Pick<CastDevice, "name" | "model" | "kind">) =>
    request<CastDevice>("POST", "/api/cast/devices", { host, name: known?.name, model: known?.model, kind: known?.kind }),
  castRemoveDevice: (id: string) => request<void>("DELETE", `/api/cast/devices/${encodeURIComponent(id)}`),
  castPlayer: (queue = false) => get<{ session: CastSession | null }>(`/api/cast/player${queue ? "?queue=1" : ""}`),
  castPlay: (body: CastPlayRequest) => request<{ session: CastSession | null }>("PUT", "/api/cast/player", body),
  castQueue: (body: CastQueue & { version: number }) => request<{ session: CastSession | null }>("PUT", "/api/cast/player/queue", body),
  castCommand: (action: CastAction, value?: number) => request<{ session: CastSession | null; last?: CastLast }>("POST", "/api/cast/player/command", { action, value }),
  /** 404 if the server has no casting. */
  homeAssistantKey: () => get<{ key: HomeAssistantKey | null }>("/api/me/home-assistant"),
  /** Replaces an existing key, which stops working at once. */
  createHomeAssistantKey: () => request<{ key: HomeAssistantKey; secret: string }>("POST", "/api/me/home-assistant"),
  revokeHomeAssistantKey: () => request<void>("DELETE", "/api/me/home-assistant"),
};
