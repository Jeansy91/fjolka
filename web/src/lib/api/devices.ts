// Playback on the person's other devices.

import { request, get } from "./http";
import type { Track } from "./library";

/** One of the person's browsers, as the server knows it. */
export interface Device {
  id: string;
  name: string;
  kind: "phone" | "tablet" | "desktop";
  online: boolean;
  playing: boolean;
  /** Already moved on to the moment of the answer. */
  positionMs: number;
  queueLength: number;
  updatedAt: string;
  tab: string;
  track: Track | null;
}

export type DeviceAction = "play" | "pause" | "next" | "previous" | "seek" | "take";

export interface DeviceCommand {
  action: DeviceAction;
  positionMs?: number;
  from?: string;
}

/** What a device last stored; `queue` and `progress` are what it sent (see playbackState.ts). */
export interface DevicePlayback {
  queue?: unknown;
  progress?: unknown;
  positionMs: number;
  playing: boolean;
  device: Device;
}

export default {
  devices: () => get<{ items: Device[] }>("/api/playback/devices").then((r) => r.items),
  /** Registers the device; with `state` (and `queue`) also tells what it plays. */
  putDevice: (id: string, body: object, signal?: AbortSignal) =>
    request<void>("PUT", `/api/playback/devices/${encodeURIComponent(id)}`, body, signal),
  renameDevice: (id: string, name: string) => request<void>("PATCH", `/api/playback/devices/${encodeURIComponent(id)}`, { name }),
  forgetDevice: (id: string) => request<void>("DELETE", `/api/playback/devices/${encodeURIComponent(id)}`),
  deviceState: (id: string) => get<DevicePlayback>(`/api/playback/devices/${encodeURIComponent(id)}/state`),
  deviceCommand: (id: string, command: DeviceCommand) =>
    request<void>("POST", `/api/playback/devices/${encodeURIComponent(id)}/commands`, command),
};
