// Google's Cast Web Sender SDK as far as lib/cast.svelte.ts uses it, with
// methods for what a receiver does.

export interface FakeMedia {
  media: { contentId: string; duration?: number };
  mediaSessionId: number;
  currentTime: number;
  playerState: string;
  idleReason: string | null;
  addUpdateListener(listener: () => void): void;
  listeners: (() => void)[];
}

export class FakeCastSdk {
  /** What was asked of the receiver: "play/pause", "seek 12", "volume 0.5", "stop", "end session". */
  calls: string[] = [];
  /** The load requests, in order. */
  loads: any[] = [];
  /** Error code the next loads answer with. */
  loadError: string | undefined;
  private media: FakeMedia | null = null;
  private session: object | null = null;
  private context = new Map<string, (e: any) => void>();
  private controller = new Map<string, (e: any) => void>();
  private remote = { playerState: null as string | null, isPaused: false, isMediaLoaded: false, currentTime: 0, volumeLevel: 1 };
  private nextMedia = 1;

  /** What `window.chrome.cast` and `window.cast` have to be. */
  readonly chrome: object;
  readonly framework: object;

  constructor() {
    const sdk = this;
    this.chrome = {
      AutoJoinPolicy: { ORIGIN_SCOPED: "origin_scoped" },
      Image: class {
        url: string;
        constructor(url: string) {
          this.url = url;
        }
      },
      media: {
        DEFAULT_MEDIA_RECEIVER_APP_ID: "default",
        StreamType: { BUFFERED: "BUFFERED" },
        MediaInfo: class {
          contentId: string;
          contentType: string;
          constructor(contentId: string, contentType: string) {
            this.contentId = contentId;
            this.contentType = contentType;
          }
        },
        MusicTrackMediaMetadata: class {},
        LoadRequest: class {
          media: object;
          constructor(media: object) {
            this.media = media;
          }
        },
      },
    };
    this.framework = {
      CastContext: {
        getInstance: () => ({
          setOptions() {},
          getCastState: () => (sdk.session ? "CONNECTED" : "NOT_CONNECTED"),
          getCurrentSession: () => sdk.session,
          addEventListener: (type: string, fn: (e: any) => void) => sdk.context.set(type, fn),
          endCurrentSession: () => {
            sdk.calls.push("end session");
            sdk.end();
          },
          requestSession: () => Promise.resolve(),
        }),
      },
      RemotePlayer: function () {
        return sdk.remote;
      },
      RemotePlayerController: class {
        addEventListener(type: string, fn: (e: any) => void) {
          sdk.controller.set(type, fn);
        }
        playOrPause() {
          sdk.remote.isPaused = !sdk.remote.isPaused;
          sdk.calls.push("play/pause");
        }
        seek() {
          sdk.calls.push(`seek ${sdk.remote.currentTime}`);
        }
        setVolumeLevel() {
          sdk.calls.push(`volume ${sdk.remote.volumeLevel}`);
        }
        stop() {
          sdk.calls.push("stop");
        }
      },
      RemotePlayerEventType: { CURRENT_TIME_CHANGED: "time", PLAYER_STATE_CHANGED: "state", VOLUME_LEVEL_CHANGED: "volume" },
      CastContextEventType: { CAST_STATE_CHANGED: "cast", SESSION_STATE_CHANGED: "session" },
      SessionState: { SESSION_STARTED: "started", SESSION_RESUMED: "resumed", SESSION_ENDING: "ending", SESSION_ENDED: "ended" },
    };
  }

  private newSession(volume: number) {
    this.session = {
      getCastDevice: () => ({ friendlyName: "Living room" }),
      getVolume: () => volume,
      getMediaSession: () => this.media,
      loadMedia: async (request: any) => {
        this.loads.push(request);
        if (this.loadError) return this.loadError;
        this.media = this.makeMedia(request.media.contentId, request.media.duration);
        this.remote.isPaused = !request.autoplay;
        this.remote.isMediaLoaded = true;
        return undefined;
      },
    };
  }

  private makeMedia(contentId: string, duration: number): FakeMedia {
    const listeners: (() => void)[] = [];
    return {
      media: { contentId, duration },
      mediaSessionId: this.nextMedia++,
      currentTime: 0,
      playerState: "PLAYING",
      idleReason: null,
      listeners,
      addUpdateListener: (fn) => listeners.push(fn),
    };
  }

  private emitSession(sessionState: string) {
    this.context.get("session")?.({ sessionState });
  }

  /** The listener picked a device. */
  connect(volume = 0.4) {
    this.newSession(volume);
    this.emitSession("started");
  }
  /** A session came back after a reload, playing `media` (or nothing). */
  resume(media?: { path: string; time?: number; state?: string; idleReason?: string; duration?: number }, volume = 0.4) {
    this.media = null;
    this.newSession(volume);
    if (media) {
      this.media = this.makeMedia(`http://fjolka.test/api/cast/token${media.path}`, media.duration ?? 200);
      this.media.currentTime = media.time ?? 0;
      this.media.playerState = media.state ?? "PLAYING";
      this.media.idleReason = media.idleReason ?? null;
      this.remote.isMediaLoaded = true;
    }
    this.emitSession("resumed");
  }
  /** The session ends. */
  end() {
    if (!this.session) return;
    this.session = null;
    this.media = null;
    this.emitSession("ended");
  }
  /** The receiver's position, about once a second while playing. */
  time(seconds: number) {
    this.controller.get("time")?.({ value: seconds });
  }
  state(playerState: "PLAYING" | "PAUSED" | "BUFFERING") {
    this.remote.playerState = playerState;
    this.remote.isPaused = playerState === "PAUSED";
    this.controller.get("state")?.({});
  }
  volume(value: number) {
    this.controller.get("volume")?.({ value });
  }
  /** The loaded media played to its end, or failed. */
  idle(reason: "FINISHED" | "ERROR") {
    const media = this.media!;
    media.idleReason = reason;
    for (const fn of media.listeners) fn();
  }
}
