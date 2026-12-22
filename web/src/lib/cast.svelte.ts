// Chromecast through the Google Cast Web Sender SDK and its Default Media
// Receiver, or the server owner's own receiver ID (see docs/casting.md). The
// SDK is loaded on demand, only in Chromium browsers, only on a
// secure origin (the SDK refuses to work elsewhere) and only when the person
// has not switched Chromecast off, because loading it contacts Google.
//
// The receiver plays one song at a time and fetches it itself, from a
// signed address (see api.castSession). Queue, radio and play reports stay in
// the player; this module only wraps the SDK.
import { api, coverUrl } from "./api";

const SDK = "https://www.gstatic.com/cv/js/sender/v1/cast_sender.js?loadCastFramework=1";
const KEY = "fjolka.cast";
// How long a resumed session may take to tell what it plays.
const MEDIA_WAIT_MS = 2000;
// A media that stops this close to its end has finished.
const END_SLACK_S = 3;
// A token is renewed when less than this is left of its lifetime.
const TOKEN_MARGIN_MS = 60 * 60 * 1000;

// The SDK has no types here; these are the few parts that are used.
/* eslint-disable @typescript-eslint/no-explicit-any */
type Sdk = any;

interface CastWindow {
  chrome?: { cast?: Sdk };
  cast?: Sdk;
  __onGCastApiAvailable?: (available: boolean) => void;
}

/** What the player wants to hear from the receiver. Only called while a session is connected. */
export interface CastHandlers {
  /** A session started; the player moves the current song over. */
  connected(): void;
  /** A session came back (reload, network dropout); `info` is what the receiver plays, null if nothing. */
  resumed(info: CastRunning | null): void;
  /** The session ended; the player continues locally. */
  disconnected(): void;
  /** The receiver's position in the loaded media, in seconds. */
  time(seconds: number): void;
  playing(playing: boolean): void;
  /** The loaded media played to its end. */
  finished(): void;
  /** The receiver could not play the loaded media. */
  failed(): void;
  /** The device volume, 0 to 1. */
  volume(v: number): void;
}

export interface CastMedia {
  /** Path below the token's address, e.g. `/tracks/5/stream?format=mp3`. */
  path: string;
  contentType: string;
  title: string;
  artist: string;
  album: string;
  albumId: number;
  coverRev?: number;
  hasCover: boolean;
  /** Seconds, for the receiver's progress bar when the stream has no length. */
  duration: number;
  /** Where to begin in the media. */
  start: number;
  /** The position in the media at which the song is over, in seconds. */
  end: number;
  autoplay: boolean;
}

/** The media a resumed session is playing. */
export interface CastRunning {
  /** From the media's address; null if it is not a song of ours. */
  trackId: number | null;
  /** A transcode that begins `start` seconds into the song. */
  transcoded: boolean;
  start: number;
  /** Position in the media, in seconds. */
  time: number;
  state: string | null;
  /** It played to its end. */
  ended: boolean;
}

/** off: switched off or not possible here, loading, none: no device in sight, available: a device is there. */
export type CastState = "off" | "loading" | "none" | "available" | "connecting" | "connected";

function readEnabled(): boolean {
  try {
    return localStorage.getItem(KEY) !== "0";
  } catch {
    return true;
  }
}

class Cast {
  /** The person's switch (default on). */
  enabled = $state(readEnabled());
  state = $state<CastState>("off");
  /** The name of the receiver while connected, e.g. "Wohnzimmer". */
  deviceName = $state("");

  /** Chromium browsers (Chrome, Edge, ...) have the Cast support built in. */
  readonly chromium = typeof window !== "undefined" && !!(window as unknown as CastWindow).chrome && !/firefox/i.test(navigator.userAgent);
  readonly secure = typeof window !== "undefined" && window.isSecureContext;
  /** The page is opened through an address only this computer can reach. */
  readonly localAddress = typeof location !== "undefined" && /^(localhost|127\.|\[?::1\]?$|.*\.localhost$)/i.test(location.hostname);

  /** In Chromium on a plain http address: needs the guide. */
  get needsHttps(): boolean {
    return this.chromium && !this.secure;
  }
  /** Whether Chromecast can work in this browser at all. */
  get supported(): boolean {
    return this.chromium && this.secure;
  }
  /** The cast button shows when a device is there or a session runs. */
  get showButton(): boolean {
    return this.enabled && (this.active || this.state === "available" || this.state === "connecting" || this.state === "connected");
  }
  /** A session with a receiver runs. */
  get connected(): boolean {
    return this.active;
  }

  // Set by the session events (the cast state can change before them).
  private active = $state(false);
  private handlers: CastHandlers | null = null;
  private loading = false;
  private ctx: Sdk;
  private remote: Sdk;
  private controller: Sdk;
  private token: { value: string; expires: number } | null = null;
  private tokenPending: Promise<string> | null = null;
  // The loaded media and what is known about its end. Every load and stop
  // bumps the generation, so late events of an older media don't count.
  private media: Sdk = null;
  private mediaGen = 0;
  private mediaLoading = false;
  private mediaDone = true;
  private position = 0;
  private end = 0;
  // The own receiver ID ("" = Google's default), and the one the SDK has.
  private receiverId = "";
  private appliedId = "";
  // Resolves once the ID was read (or could not be); the SDK waits for it.
  private configRead!: () => void;
  private readonly configReady = new Promise<void>((resolve) => (this.configRead = resolve));

  /** Connects the player; call once. Starts the SDK if the person wants Chromecast. */
  attach(handlers: CastHandlers) {
    this.handlers = handlers;
    this.start();
  }

  /**
   * Reads the receiver setting; call whenever someone signed in (it needs a session,
   * and the player is created before that). On failure the default receiver is used.
   */
  async loadConfig() {
    try {
      this.useReceiver((await api.castConfig()).appId);
    } catch {
      /* keep what there is */
    }
    this.configRead();
  }

  /** A new receiver ID. During a session it applies from the next page load. */
  useReceiver(appId: string) {
    this.receiverId = appId;
    this.applyOptions();
  }

  private applyOptions() {
    const sdk = (window as unknown as CastWindow).chrome?.cast;
    if (!this.ctx || !sdk || this.active || this.state === "connecting") return;
    const id: string = this.receiverId || sdk.media.DEFAULT_MEDIA_RECEIVER_APP_ID;
    if (id === this.appliedId) return;
    this.appliedId = id;
    this.ctx.setOptions({
      receiverApplicationId: id,
      autoJoinPolicy: sdk.AutoJoinPolicy.ORIGIN_SCOPED,
      // After a reload the player takes the running song over.
      resumeSavedSession: true,
    });
  }

  setEnabled(on: boolean) {
    this.enabled = on;
    try {
      localStorage.setItem(KEY, on ? "1" : "0");
    } catch {
      /* private mode */
    }
    if (on) this.start();
    else this.endSession();
  }

  private start() {
    if (!this.enabled || !this.supported || this.ctx || this.loading) return;
    this.loading = true;
    this.state = "loading";
    const w = window as unknown as CastWindow;
    w.__onGCastApiAvailable = (ok) => (ok ? this.init() : this.fail());
    const script = document.createElement("script");
    script.src = SDK;
    script.async = true;
    script.onerror = () => this.fail();
    document.head.append(script);
  }

  private fail() {
    this.loading = false;
    this.state = "off";
  }

  private async init() {
    const w = window as unknown as CastWindow;
    const fw = w.cast?.framework;
    const sdk = w.chrome?.cast;
    if (!fw || !sdk) return this.fail();
    // `loading` stays set meanwhile, so start() does not run twice.
    await this.configReady;
    this.loading = false;
    this.ctx = fw.CastContext.getInstance();
    this.applyOptions();
    this.remote = new fw.RemotePlayer();
    this.controller = new fw.RemotePlayerController(this.remote);
    const T = fw.RemotePlayerEventType;
    this.controller.addEventListener(T.CURRENT_TIME_CHANGED, (e: { value: number }) => {
      if (!this.connected || typeof e.value !== "number") return;
      // Kept to tell a finished song from a stopped one; the SDK goes back to 0 at the end.
      if (e.value > 0 && !this.mediaLoading) this.position = e.value;
      this.handlers?.time(e.value);
    });
    this.controller.addEventListener(T.PLAYER_STATE_CHANGED, () => this.onPlayerState());
    this.controller.addEventListener(T.VOLUME_LEVEL_CHANGED, (e: { value: number }) => {
      if (this.connected && typeof e.value === "number") this.handlers?.volume(e.value);
    });
    this.ctx.addEventListener(fw.CastContextEventType.CAST_STATE_CHANGED, (e: { castState: string }) => this.onCastState(e.castState));
    this.ctx.addEventListener(fw.CastContextEventType.SESSION_STATE_CHANGED, (e: { sessionState: string }) => {
      const S = fw.SessionState;
      if (e.sessionState === S.SESSION_STARTED) this.onConnected();
      else if (e.sessionState === S.SESSION_RESUMED) this.onResumed();
      else if (e.sessionState === S.SESSION_ENDING || e.sessionState === S.SESSION_ENDED) this.onDisconnected();
    });
    this.onCastState(this.ctx.getCastState());
  }

  private onCastState(s: string) {
    // "NO_DEVICES_AVAILABLE", "NOT_CONNECTED", "CONNECTING", "CONNECTED"
    if (s === "CONNECTED") this.state = "connected";
    else if (s === "CONNECTING") this.state = "connecting";
    else if (s === "NOT_CONNECTED") this.state = "available";
    else this.state = "none";
  }

  private onConnected() {
    this.begin();
    this.forgetMedia();
    this.handlers?.connected();
    this.reportVolume();
  }

  private async onResumed() {
    this.begin();
    const info = await this.running();
    if (!this.connected || info === undefined) return;
    this.handlers?.resumed(info);
    this.reportVolume();
  }

  private begin() {
    this.deviceName = this.ctx.getCurrentSession()?.getCastDevice?.()?.friendlyName ?? "";
    this.state = "connected";
    this.active = true;
  }

  private reportVolume() {
    const v = this.ctx.getCurrentSession()?.getVolume?.();
    if (typeof v === "number") this.handlers?.volume(v);
  }

  private currentMedia(): Sdk {
    const session = this.ctx?.getCurrentSession();
    return session?.getMediaSession?.() ?? session?.getSessionObj?.()?.media?.[0] ?? null;
  }

  private forgetMedia() {
    this.mediaGen++;
    this.media = null;
    this.mediaLoading = false;
    this.mediaDone = true;
    this.position = 0;
  }

  // Follows one media to its end. getMediaSession() forgets a media once it has
  // an idleReason, so the object itself is asked.
  private watch(media: Sdk, end: number) {
    const gen = this.mediaGen;
    this.media = media;
    this.end = end;
    this.mediaDone = false;
    media?.addUpdateListener?.(() => gen === this.mediaGen && this.checkEnd(media));
    if (media) this.checkEnd(media);
  }

  private checkEnd(media: Sdk) {
    const reason: string | null | undefined = media.idleReason;
    if (this.mediaDone || !this.connected || !reason) return;
    this.mediaDone = true;
    if (reason === "FINISHED") this.handlers?.finished();
    else if (reason === "ERROR") this.handlers?.failed();
  }

  /**
   * What a session we didn't load ourselves plays; follows its media from then
   * on. Null if it plays nothing, undefined if a load of our own took over.
   */
  async running(): Promise<CastRunning | null | undefined> {
    // Our own load follows its media itself.
    if (this.mediaLoading) return undefined;
    const gen = this.mediaGen;
    let media = this.currentMedia();
    // After a reload the SDK learns about the media a moment after the session.
    for (let waited = 0; !media && this.connected && waited < MEDIA_WAIT_MS; waited += 100) {
      await new Promise((r) => setTimeout(r, 100));
      media = this.currentMedia();
    }
    if (gen !== this.mediaGen) return undefined;
    if (!media?.media) return null;
    const url = new URL(media.media.contentId, location.origin);
    const id = /\/tracks\/(\d+)\/stream$/.exec(url.pathname)?.[1];
    const start = Number(url.searchParams.get("start") ?? 0);
    const time: number = media.getEstimatedTime?.() ?? media.currentTime ?? 0;
    const ended = media.idleReason === "FINISHED";
    this.forgetMedia();
    // An end that already happened is the caller's to act on.
    if (!media.idleReason) {
      this.watch(media, (media.media.duration ?? 0) - start);
      this.position = time;
    }
    return { trackId: id ? Number(id) : null, transcoded: url.searchParams.has("format"), start, time, state: media.playerState ?? null, ended };
  }

  private onDisconnected() {
    if (!this.active) return;
    // Mark the end first: everything the SDK reports while it tears down is ignored.
    this.active = false;
    this.state = this.ctx?.getCastState?.() === "NO_DEVICES_AVAILABLE" ? "none" : "available";
    this.deviceName = "";
    this.handlers?.disconnected();
  }

  private onPlayerState() {
    if (!this.connected) return;
    const s: string | null = this.remote.playerState;
    if (!s) return;
    if (s !== "IDLE") return this.handlers?.playing(s === "PLAYING" || s === "BUFFERING");
    // A load interrupts the old media; that is not the new one going idle.
    if (this.mediaLoading) return;
    this.handlers?.playing(false);
    if (this.mediaDone) return;
    const current = this.ctx.getCurrentSession()?.getMediaSession?.();
    const media = current && current.mediaSessionId === this.media?.mediaSessionId ? current : this.media;
    if (media) this.checkEnd(media);
    // No reason given and the media gone: it finished if it was about to.
    if (!current && !this.mediaDone && !media?.idleReason && this.position > 0 && this.end > 0 && this.position >= this.end - END_SLACK_S) {
      this.mediaDone = true;
      this.handlers?.finished();
    }
  }

  /** The button: opens the device chooser, or ends the session. */
  toggleSession() {
    if (!this.ctx) return;
    if (this.connected) this.endSession();
    else this.ctx.requestSession().catch(() => {});
  }

  /** Ends the session and stops the receiver. */
  endSession() {
    if (this.connected) this.ctx?.endCurrentSession(true);
  }

  /** A Cast token that is good for a while; a new one is fetched shortly before the old one runs out. */
  private async tokenValue(): Promise<string> {
    if (this.token && this.token.expires - Date.now() > TOKEN_MARGIN_MS) return this.token.value;
    this.tokenPending ??= api
      .castSession()
      .then((r) => {
        this.token = { value: r.token, expires: Date.parse(r.expiresAt) };
        return r.token;
      })
      .finally(() => (this.tokenPending = null));
    return this.tokenPending;
  }

  /** Plays one song on the receiver. Resolves to false if it could not be started (and no newer load took over). */
  async load(media: CastMedia): Promise<boolean> {
    const session = this.ctx?.getCurrentSession();
    const sdk = (window as unknown as CastWindow).chrome?.cast;
    if (!session || !sdk) return false;
    this.forgetMedia();
    const gen = this.mediaGen;
    this.mediaLoading = true;
    try {
      const base = `${location.origin}/api/cast/${await this.tokenValue()}`;
      const info = new sdk.media.MediaInfo(base + media.path, media.contentType);
      info.streamType = sdk.media.StreamType.BUFFERED;
      info.duration = media.duration;
      const meta = new sdk.media.MusicTrackMediaMetadata();
      meta.title = media.title;
      meta.artist = media.artist;
      meta.albumName = media.album;
      if (media.hasCover) {
        // Same address as in the browser, below the token.
        const cover = coverUrl(media.albumId, 512, media.coverRev).replace("/api/albums/", "/albums/");
        meta.images = [new sdk.Image(base + cover)];
      }
      info.metadata = meta;
      const req = new sdk.media.LoadRequest(info);
      req.autoplay = media.autoplay;
      req.currentTime = media.start;
      if (gen !== this.mediaGen) return true;
      const err = await session.loadMedia(req);
      if (gen !== this.mediaGen) return true;
      this.mediaLoading = false;
      if (err) return false;
      this.watch(this.currentMedia(), media.end);
      return true;
    } catch {
      if (gen !== this.mediaGen) return true;
      this.mediaLoading = false;
      return false;
    }
  }

  play() {
    if (this.connected && this.remote.isPaused) this.controller.playOrPause();
  }

  pause() {
    if (this.connected && !this.remote.isPaused) this.controller.playOrPause();
  }

  seek(seconds: number) {
    if (!this.connected) return;
    this.remote.currentTime = seconds;
    this.controller.seek();
  }

  setVolume(v: number) {
    if (!this.connected) return;
    this.remote.volumeLevel = v;
    this.controller.setVolumeLevel();
  }

  /** Stops what the receiver plays; the session stays. */
  stop() {
    this.forgetMedia();
    if (this.connected && this.remote.isMediaLoaded) this.controller.stop();
  }
}

export const cast = new Cast();
