// Casting through the Fjolka server: it finds the Chromecasts on its network,
// controls them and holds the queue, so the music goes on with the browser
// closed. This module wraps the API and watches the own session; what that
// means for playback is up to the player (see player.svelte.ts).
import { api, type CastAction, type CastDevice, type CastLast, type CastPlayRequest, type CastQueue, type CastSession } from "./api";

// How often the session is read while one runs and the page is visible, and otherwise.
const FAST_MS = 2000;
const SLOW_MS = 30_000;
// Dragging a slider sends at most one command in this time.
const SLIDE_MS = 200;

export interface ServerCastHandlers {
  /** Whether the queue of this session is of interest (it can be long). */
  wantsQueue(session: CastSession): boolean;
  /** The session as the server sees it; null without one. */
  update(session: CastSession | null): void;
}

class ServerCast {
  session = $state<CastSession | null>(null);
  devices = $state<CastDevice[]>([]);
  /** "none": the server can't find devices by itself. */
  discovery = $state<"ok" | "none">("ok");
  loading = $state(false);
  loadFailed = $state(false);

  /** The version of the server's queue that the player has; 0 reads it anew. */
  version = 0;

  private handlers: ServerCastHandlers | null = null;
  private timer: ReturnType<typeof setTimeout> | undefined;
  // Requests that change something go out one after the other. While one is on
  // its way, and for answers asked for before it, what the server says is old.
  private chain: Promise<unknown> = Promise.resolve();
  private busy = 0;
  private generation = 0;
  private sliding = new Map<"seek" | "volume", number>();

  /** Watches the session; call once someone is signed in. */
  start(handlers: ServerCastHandlers) {
    if (this.handlers) return;
    this.handlers = handlers;
    document.addEventListener("visibilitychange", this.onVisibility);
    this.refresh();
  }

  stop() {
    this.handlers = null;
    clearTimeout(this.timer);
    document.removeEventListener("visibilitychange", this.onVisibility);
    this.generation++;
    this.sliding.clear();
    this.session = null;
    this.devices = [];
    this.version = 0;
  }

  private onVisibility = () => {
    if (document.visibilityState === "visible") this.refresh();
    else this.schedule();
  };

  /** Reads the session now. */
  async refresh() {
    const handlers = this.handlers;
    if (!handlers) return;
    clearTimeout(this.timer);
    // The request that is on its way reads it when done.
    if (this.busy > 0) return;
    const generation = this.generation;
    try {
      let { session } = await api.castPlayer();
      if (session && session.queueVersion !== this.version && handlers.wantsQueue(session)) ({ session } = await api.castPlayer(true));
      if (generation !== this.generation) return;
      this.session = session;
      handlers.update(session);
    } catch {
      /* the next round tries again */
    }
    this.schedule();
  }

  private schedule() {
    clearTimeout(this.timer);
    if (!this.handlers) return;
    const fast = this.session && document.visibilityState === "visible";
    this.timer = setTimeout(() => this.refresh(), fast ? FAST_MS : SLOW_MS);
  }

  private send<T>(task: () => Promise<T>): Promise<T> {
    this.generation++;
    this.busy++;
    const run = this.chain.then(task);
    this.chain = run
      .catch(() => {})
      .then(() => {
        if (--this.busy === 0) this.refresh();
      });
    return run;
  }

  // What a change answered with: the new session and queue version.
  private took({ session }: { session: CastSession | null }) {
    if (!this.handlers || !session) return;
    this.session = session;
    this.version = session.queueVersion;
  }

  /** Starts a session or moves it to another device or queue. Errors are thrown. */
  play(request: CastPlayRequest): Promise<void> {
    return this.send(async () => this.took(await api.castPlay(request)));
  }

  /** Changes the queue; throws with status 409 if it was changed elsewhere meanwhile. */
  replaceQueue(queue: CastQueue): Promise<void> {
    // The version is read when its turn comes: an earlier change bumps it.
    return this.send(async () => this.took(await api.castQueue({ ...queue, version: this.version })));
  }

  /** A command; if it fails the next reading shows how things really are. */
  command(action: CastAction, value?: number) {
    if (action === "stop") this.session = null;
    this.send(() => api.castCommand(action, value)).catch(() => {});
  }

  /** Stops the session for this client to go on with it; null if that failed. */
  takeBack(): Promise<CastLast | null> {
    this.session = null;
    // 1: the client continues, so the server does not record the play.
    return this.send(() => api.castCommand("stop", 1)).then(
      (r) => r.last ?? null,
      () => null,
    );
  }

  /** Like `command` for sliders: only the latest value is sent. */
  slide(action: "seek" | "volume", value: number) {
    const waiting = this.sliding.has(action);
    this.sliding.set(action, value);
    if (waiting) return;
    this.send(async () => {
      await new Promise((r) => setTimeout(r, SLIDE_MS));
      const latest = this.sliding.get(action);
      this.sliding.delete(action);
      if (latest !== undefined) await api.castCommand(action, latest);
    }).catch(() => {});
  }

  async loadDevices(refresh = false) {
    this.loading = true;
    try {
      const { items, discovery } = await api.castDevices(refresh);
      // Each device once.
      this.devices = [...new Map(items.map((d) => [d.id, d])).values()];
      this.discovery = discovery;
      this.loadFailed = false;
    } catch {
      this.loadFailed = true;
    } finally {
      this.loading = false;
    }
  }

  /** Adds a device by its address (admins). Errors are thrown. */
  async addDevice(host: string) {
    await api.castAddDevice(host);
    await this.loadDevices();
  }

  /** Removes a device added by hand (admins). Errors are thrown. */
  async removeDevice(id: string) {
    await api.castRemoveDevice(id);
    await this.loadDevices();
  }
}

export const serverCast = new ServerCast();
