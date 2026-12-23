// The person's browsers as devices: this one tells the server what it plays,
// hears about the others and can continue, control or send playback. Nothing
// is stopped unless someone asked for it.
import { api, ApiError, type Device, type DeviceAction, type DeviceCommand } from "./api";
import { describeDevice } from "./deviceName";
import { createPublisher, takeoverState, type Report } from "./deviceSync";
import { player } from "./player.svelte";
import type { ProgressState } from "./playbackState";
import { toast } from "./toast.svelte";
import { m } from "./paraglide/messages.js";

const DEVICE_KEY = "fjolka.device";
const TAB_KEY = "fjolka.tab";
const VALID_ID = /^[A-Za-z0-9_-]{8,64}$/;
const RECONNECT_MS = 2000;
const RECONNECT_MAX_MS = 60_000;
// A song that isn't playing by then was not allowed to start.
const BLOCKED_CHECK_MS = 1000;

/** A device and when we heard of it (performance.now). */
export type KnownDevice = Device & { at: number };

/** Where a device is in its song at `now` (performance.now), in milliseconds. */
export function positionAt(d: KnownDevice, now: number): number {
  const pos = d.positionMs + (d.online && d.playing ? Math.max(0, now - d.at) : 0);
  return d.track ? Math.min(pos, d.track.durationMs) : pos;
}

// randomUUID only exists on https; getRandomValues everywhere.
function randomId(): string {
  return Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => b.toString(16).padStart(2, "0")).join("");
}

// The stored id, or a new one; in memory only if storage is blocked.
function storedId(store: () => Storage, key: string, reuse = true): string {
  try {
    const old = store().getItem(key);
    if (reuse && old && VALID_ID.test(old)) return old;
    const id = randomId();
    store().setItem(key, id);
    return id;
  } catch {
    return randomId();
  }
}

// A duplicated browser tab gets a copy of sessionStorage: only a reload or
// going back keeps the tab's id.
function tabId(): string {
  const type = (performance.getEntriesByType("navigation")[0] as PerformanceNavigationTiming | undefined)?.type;
  return storedId(() => sessionStorage, TAB_KEY, type === "reload" || type === "back_forward");
}

class Devices {
  /** All devices of this person, this one included. */
  items = $state<KnownDevice[]>([]);
  loaded = $state(false);
  failed = $state(false);
  /** The id of this browser. */
  id = $state("");
  /** A takeover is under way. */
  busy = $state(false);

  private tab = "";
  private auto = describeDevice(navigator.userAgent, navigator.maxTouchPoints);
  private running = false;
  private stream: EventSource | null = null;
  private retry: ReturnType<typeof setTimeout> | undefined;
  private delay = RECONNECT_MS;
  // Just registered: the first connection needn't do it again.
  private registered = false;
  // A connection just opened: the server may need to hear where this tab is.
  private announcing = false;
  private publisher: ReturnType<typeof createPublisher> | null = null;
  private listeners: AbortController | null = null;

  get self(): KnownDevice | undefined {
    return this.items.find((d) => d.id === this.id);
  }
  get others(): KnownDevice[] {
    return this.items.filter((d) => d.id !== this.id);
  }
  /** Another device that is playing right now. */
  get elsewhere(): KnownDevice | undefined {
    return this.others.find((d) => d.online && d.playing);
  }
  get name(): string {
    return this.self?.name || this.auto.name;
  }
  get kind(): Device["kind"] {
    return this.auto.kind;
  }

  /** Once someone is signed in. */
  start() {
    if (this.running) return;
    this.running = true;
    this.id ||= storedId(() => localStorage, DEVICE_KEY);
    this.tab ||= tabId();
    this.publisher = createPublisher({
      read: () => player.share(),
      owns: () => player.owning,
      send: (report, signal) => api.putDevice(this.id, this.body(report), signal),
    });
    player.onSave = () => {
      if (player.owning) this.publisher?.changed();
      this.connect();
    };
    const listeners = (this.listeners = new AbortController());
    const { signal } = listeners;
    document.addEventListener("visibilitychange", () => this.connect(), { signal });
    // Before the player's own pagehide handler, which saves once more.
    addEventListener("pagehide", () => this.leave(), { signal, capture: true });
    addEventListener(
      "pageshow",
      (e) => {
        if (!e.persisted) return;
        this.publisher?.reopen();
        this.connect();
      },
      { signal },
    );
    void this.register().then(() => this.running && this.connect());
  }

  /** The session is gone: forget everything, send nothing. */
  stop() {
    if (!this.running) return;
    this.running = false;
    this.publisher?.close();
    this.publisher = null;
    player.onSave = null;
    this.listeners?.abort();
    this.disconnect();
    this.items = [];
    this.loaded = false;
    this.failed = false;
    this.busy = false;
  }

  /** Before signing out, while the session still works: this device plays nothing any more. */
  async signOut() {
    const sent = this.leave();
    this.stop();
    await sent;
  }

  // The last word of this tab. keepalive lets it outlive the page.
  private leave(): Promise<unknown> {
    const report = this.publisher?.close();
    this.disconnect();
    if (!report) return Promise.resolve();
    return fetch(`/api/playback/devices/${this.id}`, {
      method: "PUT",
      keepalive: true,
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(this.body(report)),
      signal: AbortSignal.timeout(3000),
    }).catch(() => {});
  }

  private body(report?: Report) {
    return { name: this.auto.name, kind: this.auto.kind, tab: this.tab, ...report };
  }

  private async register() {
    try {
      await api.putDevice(this.id, this.body());
      this.registered = true;
    } catch {
      /* the next connection tries again */
    }
  }

  // The event stream is open while the tab is visible or plays: hidden idle
  // tabs would use up the few connections a browser allows per server.
  private connect() {
    if (!this.running) return;
    if (document.visibilityState !== "visible" && !player.owning) return this.disconnect();
    if (this.stream || this.retry !== undefined) return;
    const stream = new EventSource(`/api/playback/events?device=${this.id}&tab=${this.tab}`);
    this.stream = stream;
    stream.onopen = () => {
      this.delay = RECONNECT_MS;
      if (!this.registered) void this.register();
      this.registered = false;
      this.announcing = true;
      // The server's idea of where we are may be stale by now.
      if (player.owning) this.publisher?.flush(false).catch(() => {});
    };
    stream.addEventListener("devices", (e) => {
      this.adopt((JSON.parse((e as MessageEvent).data) as { items: Device[] }).items);
      if (!this.announcing) return;
      this.announcing = false;
      void this.announce();
    });
    stream.addEventListener("command", (e) => void this.obey(JSON.parse((e as MessageEvent).data) as DeviceCommand));
    stream.onerror = () => {
      this.registered = false;
      // After an answer other than 200 the browser gives up: try again ourselves.
      if (stream.readyState !== EventSource.CLOSED) return;
      this.stream = null;
      this.retry = setTimeout(() => {
        this.retry = undefined;
        this.connect();
      }, this.delay);
      this.delay = Math.min(this.delay * 2, RECONNECT_MAX_MS);
    };
  }

  // With the first list of a connection: the queue the server lacks, or that a
  // tab it believes to be playing (before a reload, say) no longer does.
  private async announce() {
    const self = this.self;
    if (!self) return;
    const shared = player.share();
    if (player.owning) {
      if (shared && self.queueLength !== shared.queueLength) this.publisher?.flush(true).catch(() => {});
      return;
    }
    if (self.tab !== this.tab) return;
    if (shared) return void this.publisher?.flush(false).catch(() => {});
    if (!self.playing || !self.track) return;
    // Nothing restored here: hand back what the server has, as paused.
    try {
      const stored = await api.deviceState(this.id);
      if (!this.running || player.current || !stored.progress) return;
      const progress = { ...(stored.progress as ProgressState), playing: false };
      const state = { progress, trackId: self.track.id, playing: false, positionMs: stored.positionMs, queueLength: self.queueLength };
      await api.putDevice(this.id, { ...this.body(), state });
    } catch {
      /* the next connection tries again */
    }
  }

  private disconnect() {
    clearTimeout(this.retry);
    this.retry = undefined;
    this.stream?.close();
    this.stream = null;
  }

  private adopt(items: Device[]) {
    const at = performance.now();
    this.items = items.map((d) => ({ ...d, at }));
    this.loaded = true;
    this.failed = false;
  }

  async refresh() {
    try {
      const items = await api.devices();
      if (this.running) this.adopt(items);
    } catch {
      this.failed = true;
    }
  }

  /** Play another device's queue here. Call from the click itself. */
  async continueHere(device: Device) {
    player.unlock();
    await this.take(device.id, false);
  }

  // Continue the queue of `from` here, then have it pause. `asked`: `from` sent
  // its playback over, so it is online and waits for that.
  private async take(from: string, asked: boolean) {
    if (this.busy) return;
    this.busy = true;
    try {
      const remote = await api.deviceState(from);
      // Both steer the same session: there is nothing to take over, and pausing
      // `from` would pause the music itself.
      if (player.remote && remote.device.online && (remote.progress as { server?: boolean } | undefined)?.server) {
        return toast.show(m.cast_playing_on({ device: player.outputName || m.cast_device_fallback() }));
      }
      const state = takeoverState(remote);
      const result = state ? await player.restore(state, { autoplay: true, own: true }) : "empty";
      if (result === "empty") return toast.show(m.devices_nothing_to_continue());
      if (result === "replaced") return;
      this.noteIfBlocked();
      // `from` tells the other device that this is a handover, not just a pause.
      // Paused ones hear it too, so they don't count the song as skipped later.
      if (asked || remote.device.online) await api.deviceCommand(from, { action: "pause", from: this.id }).catch(() => {});
    } catch {
      toast.show(m.devices_failed());
    } finally {
      this.busy = false;
    }
  }

  // The browser may refuse to start a song nobody clicked for here.
  private noteIfBlocked() {
    const track = player.current;
    setTimeout(() => {
      if (!this.running || player.playing || player.current !== track) return;
      toast.show(m.devices_click_needed());
      // What the others were told may be wrong now.
      if (player.owning) this.publisher?.flush(false).catch(() => {});
    }, BLOCKED_CHECK_MS);
  }

  /** Send what plays here to another device; it pauses us once it has taken over. */
  async sendTo(device: Device) {
    try {
      await this.publisher?.flush(true);
      await api.deviceCommand(device.id, { action: "take", from: this.id });
      toast.show(m.devices_sent({ device: device.name }));
    } catch (e) {
      this.commandFailed(e);
    }
  }

  async control(device: Device, action: Exclude<DeviceAction, "take">, positionMs?: number) {
    const now = performance.now();
    const item = this.items.find((d) => d.id === device.id);
    if (item && (action === "play" || action === "pause")) {
      item.positionMs = positionAt(item, now);
      item.at = now;
      item.playing = action === "play";
    }
    try {
      await api.deviceCommand(device.id, { action, positionMs });
    } catch (e) {
      this.commandFailed(e);
    }
  }

  private commandFailed(e: unknown) {
    const gone = e instanceof ApiError && e.status === 409;
    toast.show(gone ? m.devices_unreachable() : m.devices_failed());
    void this.refresh();
  }

  private async obey(command: DeviceCommand) {
    if (command.action === "take") {
      if (command.from && command.from !== this.id) await this.take(command.from, true);
      return;
    }
    // Without a queue there is nothing to control.
    if (!player.current) return;
    if (command.action === "play") {
      player.play();
      this.noteIfBlocked();
    } else if (command.action === "pause") {
      if (command.from) player.handOver();
      else player.pause();
    } else if (command.action === "next") player.next();
    else if (command.action === "previous") player.previous();
    else if (command.action === "seek" && command.positionMs !== undefined) player.seek(command.positionMs / 1000);
  }

  /** An empty name brings the automatic one back. */
  async rename(id: string, name: string) {
    try {
      await api.renameDevice(id, name.trim());
      await this.refresh();
    } catch {
      toast.show(m.devices_failed());
    }
  }

  async forget(id: string) {
    try {
      await api.forgetDevice(id);
      this.items = this.items.filter((d) => d.id !== id);
    } catch {
      toast.show(m.devices_failed());
    }
  }
}

export const devices = new Devices();
