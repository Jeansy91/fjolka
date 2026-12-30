// The audio player. The <audio> element lives outside the component tree,
// so playback survives navigation and language switches.
import { api, coverUrl, type CastLast, type CastSession, type PlayReport, type RadioKind, type RadioReason, type Track } from "./api";
import { cast, type CastRunning } from "./cast.svelte";
import { covers } from "./covers.svelte";
import { downloads } from "./downloads.svelte";
import { streaming } from "./stream.svelte";
import { toast } from "./toast.svelte";
import { m } from "./paraglide/messages.js";
import { PlayQueue } from "./player/queue.svelte";
import { serverCast } from "./serverCast.svelte";
import { Radio, type ActiveRadio } from "./player/radio.svelte";
import { permutation, shuffleTracks } from "./shuffle";
import { PLAYBACK_VERSION, type PlaybackState, type ProgressState, type QueueState } from "./playbackState";
import { findSongs, PlaybackStore, setSteering, steering } from "./player/persistence";
import type { DeviceOutput, Output, SoundEvents } from "./player/output";
import { findNativeApp, type BluetoothOutput, type NativeAppInfo, type NativeError, type NativeQueue, type NativeState, type UpdateAction } from "./player/nativeBridge";
import { NativeOutput } from "./player/nativeOutput.svelte";
import { LocalOutput, onClickOutsidePlayer } from "./player/localOutput.svelte";
import { ReceiverOutput } from "./player/receiverOutput";
import { reconnectStep, resumeStep, ReturningSession, type SongPosition } from "./player/castResume";
import { ServerOutput } from "./player/serverOutput.svelte";

// A play shorter than this isn't reported (accidental clicks).
const MIN_REPORT_MS = 1000;

// After this many songs in a row that don't play, stop trying.
const MAX_FAILURES = 5;
// This much of the listening history tells the shuffle what was heard lately.
const RECENT_PLAYS = 200;
export type { ActiveRadio };

class Player {
  // The queue and its order; the player loads, stores and sends what it says.
  private list = new PlayQueue();
  playing = $state(false);
  currentTime = $state(0);
  duration = $state(0);
  volume = $state(1);

  /** Whether the songs play on a Chromecast instead of this device. */
  get casting(): boolean {
    return this.remote || cast.connected;
  }

  /** The name of the device they play on; may be empty. */
  get outputName(): string {
    return this.remote ? this.server.deviceName : cast.deviceName;
  }

  /** Told after every save of the progress (queue changes arrive with one), for playback across devices. */
  onSave: (() => void) | null = null;

  /** Where the queue came from, e.g. "album:12"; stored with plays. */
  context = "";

  /** Track id -> when it was last heard, so the shuffle can put it later. */
  readonly recent = new Map<number, number>();

  // Keeps the queue filled while a radio runs.
  private station = new Radio({
    ahead: () => this.queue.length - this.index - 1,
    trackIds: () => this.queue.map((t) => t.id),
    append: (items) => {
      this.list.appendRadio(items);
      this.queueChanged();
      this.resumeRadio();
    },
  });

  // Listening time of the current track, counted from timeupdate deltas so
  // that seeking doesn't count as listening.
  private listenedMs = 0;
  private lastTime = 0;
  // The exact string that is reported: the server merges reports of one play by it.
  private startedAt = new Date().toISOString();
  private fellBack = false;
  // The source loaded here or on the receiver is the file itself.
  private originalSource = $state(false);
  // The places the songs can sound (see player/output.ts). `local` is this
  // device: its audio element, or in the Android app `native`.
  private local: DeviceOutput;
  private native: NativeOutput | null = null;
  private receiver: ReceiverOutput;
  private server = new ServerOutput({
    queue: this.list,
    context: () => this.context,
    duration: () => this.duration,
    position: () => this.currentTime,
    moveTo: (seconds) => (this.currentTime = seconds),
    intend: (play) => (this.playing = this.wantPlay = play),
    save: () => this.store.saveProgress(),
  });
  // Set after a reload while the Cast session may still come back.
  private returning = new ReturningSession();

  // Whether playback is meant to go on; `playing` says what really happens.
  private wantPlay = false;
  // Bumped with every new source, so late errors of an old one are dropped.
  private loadGen = 0;
  // The current source failed; pressing play loads it again.
  private broken = false;
  // Songs in a row that didn't play.
  private failures = 0;

  // Bumped when the queue is replaced, so a restore that took long gives way.
  private replaced = 0;
  // Stores the state for a reload; `owns` there says whether this tab is the one that plays.
  private store = new PlaybackStore({
    hasSong: () => !!this.current,
    queue: () => this.queueState(),
    progress: () => this.progressState(),
    saved: () => this.onSave?.(),
  });
  private autoplaying = false;
  private unblock: (() => void) | null = null;

  constructor() {
    const sound: SoundEvents = {
      playing: () => {
        this.playing = this.wantPlay = this.store.owns = true;
        this.store.saveProgress();
      },
      heard: (position, counts) => this.heard(position, counts),
      source: (transcoded) => (this.originalSource = !transcoded),
      jumped: (position) => (this.lastTime = position),
      idle: () => (this.playing = false),
      ended: () => {
        this.report(false);
        this.next(true);
      },
      failed: (transcoded) => this.sourceFailed(transcoded),
      restart: (start, play) => this.setSource(start, play),
    };
    const app = findNativeApp();
    if (app) {
      this.local = this.native = new NativeOutput(app, {
        queue: this.list,
        context: () => this.context,
        radio: () => this.radio,
        position: () => this.currentTime,
        play: () => ({ startedAt: this.startedAt, listenedMs: Math.round(this.listenedMs) }),
        intend: (play) => {
          this.playing = this.wantPlay = play;
          this.store.saveProgress();
        },
        state: (state) => this.mirror(state),
        failed: (error) => this.appFailed(error),
      });
    } else {
      this.local = new LocalOutput({
        ...sound,
        muted: () => this.casting,
        upcoming: (count) => this.queue.slice(this.index + 1, this.index + 1 + count),
        paused: (fromOutside) => {
          if (this.store.unloading) return;
          this.playing = false;
          if (fromOutside) this.wantPlay = false;
          this.store.saveProgress();
        },
        duration: (seconds) => (this.duration = seconds),
        generation: () => this.loadGen,
        refused: (name) => {
          this.playing = false;
          if (name === "NotAllowedError" && this.autoplaying) this.playOnFirstClick();
        },
      });
    }
    this.volume = this.local.deviceVolume;
    this.receiver = new ReceiverOutput({
      ...sound,
      connected: () => this.castConnected(),
      resumed: (info) => this.castResumed(info),
      disconnected: () => this.castDisconnected(),
      lost: () => this.standBy(),
      stopped: () => {
        this.playing = false;
        this.store.saveProgress();
      },
      starting: (play) => (this.playing = play),
      volume: (v) => (this.volume = v),
      position: () => this.currentTime,
    });
    // Closing or reloading the tab still records what was heard and where we were.
    addEventListener("pagehide", () => {
      this.store.flush();
      this.store.unloading = true;
      // The app plays on and reports for itself; it only must not miss an edit.
      if (this.native) this.native.flush();
      else this.report(true, true);
    });
    addEventListener("pageshow", () => (this.store.unloading = false));
    document.addEventListener("visibilitychange", () => {
      if (document.visibilityState === "hidden" && !this.store.unloading) this.store.flush();
      else if (document.visibilityState === "visible") this.retryRestore();
    });
    addEventListener("online", () => this.retryRestore());

    const native = this.native;
    serverCast.appSearch = native ? (found) => native.searchCast(found) : null;

    // The app has its own media session.
    if (!this.native && "mediaSession" in navigator) {
      const ms = navigator.mediaSession;
      ms.setActionHandler("play", () => this.play());
      ms.setActionHandler("pause", () => this.pause());
      ms.setActionHandler("previoustrack", () => this.previous());
      ms.setActionHandler("nexttrack", () => this.next());
      ms.setActionHandler("seekto", (d) => d.seekTime !== undefined && this.seek(d.seekTime));
    }
  }

  // Where the sound comes from right now.
  private get output(): Output {
    if (this.remote) return this.server;
    return cast.connected ? this.receiver : this.local;
  }

  /** The server plays on a Chromecast and this tab controls it (see serverCast). */
  get remote(): boolean {
    return this.server.active;
  }

  /**
   * The current song's original file is what gets streamed, to this device or to
   * the Cast receiver. False when unknown: nothing loaded, the server's session
   * and the Android app choose their own stream.
   */
  get streamsOriginal(): boolean {
    return !this.remote && this.originalSource;
  }

  get airplayAvailable(): boolean {
    return this.local.airplayAvailable;
  }

  get airplayActive(): boolean {
    return this.local.airplayActive;
  }

  /** This tab is the one that plays for this browser. */
  get owning(): boolean {
    return this.store.owns;
  }

  get queue(): Track[] {
    return this.list.tracks;
  }

  /** Stable ids for queue entries, parallel to `queue`; the same song can be queued twice. */
  get keys(): number[] {
    return this.list.keys;
  }

  get index(): number {
    return this.list.index;
  }

  /** The queue is in random order and can be put back (see toggleShuffle). */
  get shuffled(): boolean {
    return this.list.shuffled;
  }

  get current(): Track | undefined {
    return this.list.current;
  }

  /** Set while a radio keeps the queue filled; null otherwise. */
  get radio(): ActiveRadio | null {
    return this.station.active;
  }

  get upNext(): Track[] {
    return this.queue.slice(this.index + 1);
  }

  /** The reason a queued song is in the radio, if a radio is active. */
  reasonAt(index: number): RadioReason | undefined {
    return this.radio ? this.list.reasonAt(index) : undefined;
  }

  /** Why a queued song is a suggestion between the songs of a playlist; undefined for all other songs. */
  suggestionAt(index: number): RadioReason | undefined {
    return this.list.suggestionAt(index);
  }

  /**
   * Replace the queue and start playing at `start`. Ends a radio.
   * `suggestions` marks entries (parallel to `tracks`) that are suggestions in a playlist.
   * `original` says that `tracks` are shuffled: their indices in the order to go back to.
   */
  playTracks(tracks: Track[], start = 0, context = "", suggestions?: (RadioReason | undefined)[], options: { original?: number[] } = {}) {
    if (tracks.length === 0) return;
    this.stopRadio();
    this.startQueue(tracks, start, context, () => {
      if (suggestions) this.list.markSuggestions(suggestions);
      if (options.original) this.list.setOriginal(options.original);
    });
  }

  private startQueue(tracks: Track[], start: number, context: string, mark?: () => void) {
    this.report(true);
    this.list.start(tracks);
    // Before the queue is sent anywhere: it goes out with its marks.
    mark?.();
    this.context = context;
    this.failures = 0;
    this.replaced++;
    // Before loading: progress must not be stored against the old queue.
    this.queueChanged();
    this.load(Math.min(Math.max(start, 0), tracks.length - 1));
  }

  /**
   * Start a song or artist radio and play its first batch. Resolves to false
   * when the radio has no songs. Errors are thrown (nothing changes then).
   */
  async startRadio(kind: RadioKind, id: number): Promise<boolean> {
    const request = this.station.request(kind, id);
    this.replaced++;
    const batch = await request;
    if (!batch) return true; // another playback or radio took over
    if (batch.items.length === 0) return false;
    this.stopRadio(); // a radio that was running must not refill the new queue
    this.startQueue(
      batch.items.map((i) => i.track),
      0,
      batch.context,
    );
    this.station.begin(kind, id, batch);
    this.list.setReasons(batch.items.map((i) => i.reason));
    this.queueChanged();
    this.station.refill();
    return true;
  }

  /** Leave radio mode. The queue and the current song stay as they are. */
  stopRadio() {
    if (this.radio) this.queueChanged();
    this.station.stop();
  }

  /** Play the songs in random order. */
  shuffle(tracks: Track[], context = "") {
    const order = shuffleTracks(tracks, { recent: this.recent });
    this.playTracks(order, 0, context, undefined, { original: permutation(tracks, order) });
  }

  /**
   * Switch random order on or off for the queue that is playing; the current
   * song plays on. A radio has no fixed order.
   */
  toggleShuffle() {
    const current = this.current;
    if (!current || this.radio) return;
    this.list.toggleShuffle(this.recent);
    this.edited();
  }

  /** Insert songs right after the current one. Starts playing if nothing is queued. */
  playNext(tracks: Track[]) {
    if (!tracks.length) return;
    if (!this.current) return this.playTracks(tracks);
    this.list.insertNext(tracks);
    this.edited();
  }

  /** Append songs to the end of the queue. Starts playing if nothing is queued. */
  enqueue(tracks: Track[]) {
    if (!tracks.length) return;
    if (!this.current) return this.playTracks(tracks);
    this.list.append(tracks);
    this.edited();
  }

  /** Remove an upcoming song. The current one can't be removed here. */
  remove(index: number) {
    if (!this.list.remove(index)) return;
    this.edited();
    this.station.refill();
  }

  /**
   * The song was rated down: move on if it is the current one (without starting
   * a paused player), and take it out of what still comes of a generated queue.
   */
  dropDisliked(id: number) {
    const generated = !!this.radio || /^(radio|mix|theme):/.test(this.context);
    let removed = false;
    for (let i = this.queue.length - 1; i > this.index; i--) {
      if (this.queue[i].id !== id || !(generated || this.suggestionAt(i))) continue;
      removed = this.list.remove(i) || removed;
    }
    // Before the skip, so the app and the server get the queue without it.
    if (removed) this.edited();
    if (this.current?.id === id) this.skipPast();
    else if (removed) this.station.refill();
  }

  /**
   * The album was deleted: its songs leave the queue. If the current one is one
   * of them, the next remaining song takes over, paused if the player was.
   */
  dropAlbum(albumId: number) {
    const gone = (t: Track) => t.album.id === albumId;
    const current = this.current;
    if (!current || !this.queue.some(gone)) return;
    const play = this.wantPlay;
    // What was heard of it still counts.
    if (gone(current)) this.report(false);
    if (this.queue.every(gone)) return this.empty();
    const { current: moved } = this.list.removeWhere(gone);
    // Before the skip, so the app and the server get the queue without them.
    this.queueChanged();
    if (!moved) return void this.station.refill();
    // Nothing follows: stay on the last song that is left, paused.
    const follows = this.index < this.queue.length;
    this.goOn(follows ? this.index : this.queue.length - 1, follows && play);
  }

  // Another song has to replace the current one, which is no longer in the queue.
  private goOn(index: number, play: boolean) {
    // Another tab has the receiver: only choose the song, play takes it back.
    const standingBy = cast.connected && !this.receiver.owned && !play;
    if (!this.remote && !standingBy) return this.load(index, play);
    if (this.remote) this.takeOver();
    this.select(index);
    this.listenedMs = 0;
    this.startedAt = new Date().toISOString();
    this.currentTime = 0;
    this.playing = this.wantPlay = play;
    // A new start: the server's "next" and "jump" would always play.
    if (this.remote) void this.server.start(0, play);
    this.store.saveProgress();
    this.station.refill();
  }

  // Nothing is left to play: stop, without giving up what `reset` gives up.
  private empty() {
    const owned = this.store.owns;
    if (this.remote) {
      this.server.stop();
      this.leaveRemote();
      setSteering(false);
    }
    this.stopRadio();
    this.replaced++;
    this.unblock?.();
    this.returning.cancel();
    this.receiver.stop();
    this.silence();
    this.list.clear();
    this.context = "";
    this.broken = false;
    this.wantPlay = false;
    this.currentTime = 0;
    this.duration = 0;
    this.store.cancel();
    // Else a reload would look for songs that are gone.
    if (owned) this.store.clear();
    if (!this.native && "mediaSession" in navigator) navigator.mediaSession.metadata = null;
    this.onSave?.();
  }

  private skipPast() {
    const play = this.wantPlay;
    // At the end of the queue "next" stops there.
    if (this.index + 1 >= this.queue.length) return this.next();
    if (!this.remote) {
      this.report(true);
      return this.load(this.index + 1, play);
    }
    if (play) return this.remoteSkip(this.index + 1, "next");
    // The server's "next" always plays: hand it the queue at the next song, paused.
    this.takeOver();
    this.select(this.index + 1);
    this.currentTime = 0;
    void this.server.start(0, false);
    this.store.saveProgress();
    this.station.refill();
  }

  /** Move an upcoming song to another upcoming position. */
  move(from: number, to: number) {
    if (this.list.move(from, to)) this.edited();
  }

  /** Drop everything after the current song. */
  clearUpcoming() {
    this.list.clearUpcoming();
    this.edited();
    this.station.refill();
  }

  // The listener changed the queue.
  private edited() {
    this.store.owns = true;
    this.queueChanged();
  }

  playAt(index: number) {
    if (index < 0 || index >= this.queue.length) return;
    if (this.remote) return this.remoteSkip(index, "jump");
    this.report(true);
    this.load(index);
  }

  toggle() {
    if (!this.current) return;
    if (this.playing) this.pause();
    else this.play();
  }

  /** Start or continue playback on this device or on the receiver. */
  play() {
    if (!this.current) return;
    this.takeOver();
    this.wantPlay = true;
    if (!this.remote && (this.broken || (cast.connected && !this.receiver.owned))) {
      // Loading again is the retry, e.g. once the server is back, or takes the
      // receiver over from another tab.
      this.fellBack = false;
      this.failures = 0;
      this.setSource(this.currentTime, true);
    } else this.output.play();
  }

  pause() {
    this.takeOver();
    this.wantPlay = false;
    this.output.pause();
  }

  // The listener acted: whatever was still to happen after a restore is off.
  private takeOver() {
    this.store.owns = true;
    if (this.remote) setSteering(true);
    this.unblock?.();
    this.returning.cancel();
  }

  /** Another device took the song over: pause, and close the play report so it isn't counted as skipped later. */
  handOver() {
    this.pause();
    this.report(false);
    this.renewPlay();
    this.store.saveProgress();
  }

  // The app counts the play on: after a report or a handover it needs the new figures.
  private renewPlay() {
    if (this.native && !this.remote) this.setSource(this.currentTime, this.wantPlay);
  }

  /** Whether the Android app starts playing by itself in the car; null while unknown or without it. */
  get carAutoplay(): boolean | null {
    return this.native?.carAutoplay ?? null;
  }

  setCarAutoplay(autoplay: boolean) {
    this.native?.setCarAutoplay(autoplay);
  }

  /** The Android app and its updates; null while unknown or without it. */
  get appInfo(): NativeAppInfo | null {
    return this.native?.appInfo ?? null;
  }

  setAutoUpdate(on: boolean) {
    this.native?.setAutoUpdate(on);
  }

  appUpdate(action: UpdateAction) {
    this.native?.update(action);
  }

  /** Whether the Android app can look for Chromecasts on the phone's network. */
  get canSearchCast(): boolean {
    return !!this.native?.canSearchCast;
  }

  /** The Bluetooth audio devices the phone is connected to; null while unknown or without the Android app. */
  get bluetooth(): BluetoothOutput[] | null {
    return this.native?.bluetooth ?? null;
  }

  /** Open Android's output switcher. */
  chooseOutput() {
    this.native?.chooseOutput();
  }

  /** Call inside a click whose song only starts after a request: Safari then lets the element play. */
  unlock() {
    this.local.unlock();
  }

  /** Open the AirPlay picker (Safari). */
  showAirplayPicker() {
    this.local.showAirplayPicker();
  }

  /** Skip to the next track. `reported` is set when the current one already ended. */
  next(reported = false) {
    if (this.remote) return this.remoteNext();
    if (!reported) this.report(true);
    if (this.index + 1 < this.queue.length) this.load(this.index + 1);
    else if (cast.connected) {
      // The receiver is done with the media; show the last song again, paused.
      this.report(true);
      this.currentTime = 0;
      if (this.receiver.owned) this.setSource(0, false);
    } else {
      this.pause();
      this.seek(0);
    }
  }

  previous() {
    // Like most players: restart the song unless we are at its beginning.
    if (this.currentTime > 3 || this.index <= 0) this.seek(0);
    else if (this.remote) this.remoteSkip(this.index - 1, "previous");
    else {
      this.report(true);
      this.load(this.index - 1);
    }
  }

  seek(seconds: number) {
    if (!Number.isFinite(seconds) || !this.current) return;
    seconds = Math.max(0, seconds);
    this.takeOver();
    this.currentTime = seconds;
    this.store.saveProgress();
    this.output.seek(seconds, this.playing);
  }

  /** Point the output at the current track, starting at `start` seconds. */
  private setSource(start: number, play: boolean, force = false) {
    const track = this.current;
    if (!track) return;
    this.loadGen++;
    this.broken = false;
    this.wantPlay = play;
    this.output.load(track, start, play, force || this.fellBack);
  }

  private heard(position: number, counts: (delta: number) => boolean) {
    const delta = position - this.lastTime;
    if (delta > 0 && counts(delta)) {
      this.listenedMs += delta * 1000;
      this.failures = 0;
    }
    this.lastTime = position;
    this.currentTime = position;
    this.store.saveProgressNow();
  }

  // The current song doesn't play, not even transcoded: go on with the next one.
  private async unplayable() {
    const track = this.current;
    if (!track) return;
    const gen = this.loadGen;
    this.broken = true;
    this.originalSource = false;
    this.playing = false;
    // If the network or the server is gone, every song would fail: stay here.
    const away = await serverAway();
    if (gen !== this.loadGen) return;
    const giveUp = !away && (++this.failures >= MAX_FAILURES || this.index + 1 >= this.queue.length);
    if (away || giveUp) {
      if (giveUp) toast.show(m.play_failed({ title: track.title }));
      if (!cast.connected) this.local.pause();
      this.playing = false;
      this.store.saveProgress();
      return;
    }
    toast.show(m.play_failed_next({ title: track.title }));
    this.report(false);
    this.load(this.index + 1, this.wantPlay);
  }

  // The browser or the receiver couldn't play the original (e.g. ALAC in
  // Chrome): try a transcode once, then give the song up.
  private sourceFailed(transcoded: boolean) {
    if (!this.current) return;
    if (transcoded || this.fellBack || !streaming.available) return void this.unplayable();
    this.fellBack = true;
    this.setSource(this.currentTime, this.wantPlay, true);
  }

  setVolume(v: number) {
    this.volume = Math.min(Math.max(v, 0), 1);
    this.output.setVolume(this.volume);
  }

  // Another tab has the receiver: stay quiet and paused; play takes it back.
  private standBy() {
    this.returning.cancel();
    // What was heard here is this tab's; from now on the play is the other's.
    if (this.store.owns) this.report(false);
    this.listenedMs = 0;
    this.startedAt = new Date().toISOString();
    this.receiver.disown();
    this.silence();
    this.wantPlay = false;
    // What this tab stores for the browser must not replace the other one's.
    this.store.owns = false;
    this.store.saveProgress();
  }

  // A session started: the current song goes on playing on the receiver, where it was.
  private castConnected() {
    this.returning.cancel();
    this.unblock?.();
    if (this.remote) {
      // Another device was chosen in Google's chooser: the server's session ends.
      const playing = this.playing;
      const keys = this.server.sentKeys;
      this.leaveRemote();
      this.playing = playing;
      this.listenedMs = 0;
      this.startedAt = new Date().toISOString();
      void this.takeBack(keys);
    }
    this.local.deviceVolume = this.volume;
    const wasPlaying = this.playing;
    const at = this.currentTime;
    this.silence();
    if (this.current) this.setSource(at, wasPlaying);
  }

  // Stop the local element; nothing more is buffered here.
  private silence(forget = false) {
    this.loadGen++;
    this.originalSource = false;
    this.local.silence(forget);
    this.playing = false;
  }

  // Where the player is in the current song.
  private get song(): SongPosition {
    return { trackId: this.current!.id, position: this.currentTime, duration: this.duration };
  }

  /**
   * A session came back, after a reload or a network dropout, with what the
   * receiver is doing. Takes its media over instead of loading the song anew.
   */
  private async castResumed(info: CastRunning | null | undefined) {
    if (this.remote) return cast.endSession();
    // Nothing restored yet: restore() asks the receiver itself.
    if (!this.current || info === undefined) return;
    if (this.receiver.owned) return this.castReconnected(info);
    const gen = this.loadGen;
    const mine = await this.receiver.claim();
    // The listener acted, or another call was first.
    if (gen !== this.loadGen || !cast.connected || !this.current) return;
    if (!mine) return this.standBy();
    const expected = this.returning.expected;
    this.returning.cancel();
    this.unblock?.();
    this.local.deviceVolume = this.volume;
    const intent = expected?.playing ?? this.wantPlay;
    const song = this.song;
    this.silence();
    // The listener chose something else meanwhile.
    const chosen = this.store.owns && !expected;
    const step = resumeStep(info, song, { trackIds: this.queue.map((t) => t.id), index: this.index }, expected, chosen);
    if (step.do === "end") return this.castEnded();
    if (step.do === "adopt") return this.adopt(info!);
    if (step.do === "move") {
      this.select(step.index);
      this.startedAt = new Date().toISOString();
      this.listenedMs = 0;
      return this.adopt(info!);
    }
    this.setSource(song.position, intent);
  }

  // Only the connection was gone: keep our state, re-sync.
  private castReconnected(info: CastRunning | null) {
    this.returning.cancel();
    const step = reconnectStep(info, this.song, this.wantPlay, this.receiver.lastReportAt);
    if (step === "end") return this.castEnded();
    if (step === "adopt") return this.adopt(info!);
    if (step === "keep") return;
    this.playing = this.wantPlay = false;
    this.broken = true;
    this.store.saveProgress();
  }

  private castEnded() {
    this.receiver.owned = true;
    this.report(false);
    if (this.index + 1 < this.queue.length) this.load(this.index + 1);
    else {
      this.currentTime = 0;
      this.setSource(0, false);
    }
  }

  private adopt(info: CastRunning) {
    this.loadGen++;
    this.currentTime = this.lastTime = this.receiver.adopt(info);
    // An idle media can't be resumed: pressing play loads the song again.
    this.broken = info.state === "IDLE";
    this.playing = this.wantPlay = info.state === "PLAYING" || info.state === "BUFFERING";
    this.store.owns = true;
    this.store.flush();
  }

  // The session ended: continue here at the receiver's last position, playing or paused as it was.
  private castDisconnected() {
    this.receiver.release();
    // Ended because the server takes over: nothing starts here.
    if (this.remote) return;
    this.volume = this.local.restoreVolume();
    const wasPlaying = this.playing;
    this.playing = false;
    if (this.current) this.setSource(this.currentTime, wasPlaying);
  }

  /**
   * Stop and clear the player, e.g. when the session is gone. What is stored
   * for a reload stays; only signing out removes it (see signOut).
   */
  reset(forget = false) {
    this.store.flush();
    // The server goes on playing; only this tab lets go.
    if (this.remote) this.leaveRemote();
    this.server.unwatch();
    this.stopRadio();
    this.report(true);
    this.replaced++;
    this.takeOver();
    this.receiver.stop();
    this.silence(forget);
    this.native?.detach();
    this.list.clear();
    this.local.reset();
    this.broken = false;
    this.currentTime = 0;
    this.duration = 0;
    this.store.cancel();
    this.recent.clear();
  }

  /** Signing out: stop, and forget what was playing. */
  signOut() {
    // Sent right away, before the sign-in is gone.
    if (this.remote) this.server.stopNow();
    setSteering(false);
    this.reset(true);
    this.store.clear();
  }

  /**
   * Called once the person is signed in: brings back what played before a
   * reload, and learns what they heard lately.
   */
  resume(userId: number) {
    this.store.userId = userId;
    this.loadRecent();
    if (this.native) return this.greetApp(userId);
    this.store.restore(this.queue.length === 0, this.restoreStored);
    this.watchSession();
  }

  private watchSession() {
    this.server.watch({
      wantsQueue: (session) => this.remote || this.mayJoin(session),
      update: (session) => this.serverUpdate(session),
    });
  }

  private async loadRecent() {
    try {
      const page = await api.history(undefined, RECENT_PLAYS);
      for (const h of page.items) {
        const at = Date.parse(h.startedAt);
        if (at > (this.recent.get(h.track.id) ?? 0)) this.recent.set(h.track.id, at);
      }
    } catch {
      /* the shuffle does without */
    }
  }

  private retryRestore() {
    this.store.retry(this.queue.length === 0, this.restoreStored);
  }

  // With the app the music just goes on: nothing starts by itself after a reload.
  private restoreStored = (state: PlaybackState, autoplay: boolean) => this.restore(state, { autoplay: autoplay && !this.native });

  /** The player's state as plain JSON; null if nothing is queued. */
  snapshot(): PlaybackState | null {
    if (!this.current || this.store.userId === null) return null;
    return { v: PLAYBACK_VERSION, ...this.queueState(), ...this.progressState() };
  }

  /** The progress now and, only when asked for, the queue; for playback across devices. */
  share() {
    const track = this.current;
    if (!track || this.store.userId === null) return null;
    let progress: ProgressState & { server?: boolean } = this.progressState();
    if (this.remote) {
      // The other devices see what the session plays. `server` says it is the
      // one session all of this person's browsers steer; the play report is
      // the server's, so that whoever continues it adds to the same play.
      const session = this.server.session;
      progress = {
        ...progress,
        playing: this.playing,
        startedAt: session?.startedAt || progress.startedAt,
        listenedMs: session?.listenedMs ?? progress.listenedMs,
        server: true,
      };
    }
    return {
      queueId: this.store.storedQueueId,
      trackId: track.id,
      queueLength: this.queue.length,
      progress,
      queue: () => this.queueState(),
    };
  }

  /**
   * Take over a stored state: its songs, position and play report. Does nothing
   * if the queue was replaced while the songs were looked up. Errors are thrown.
   * `own`: the listener takes over another device's queue, so this tab plays it
   * from now on, on the receiver if one is connected.
   */
  async restore(state: PlaybackState, { autoplay, own = false }: { autoplay: boolean; own?: boolean }): Promise<"restored" | "replaced" | "empty"> {
    // A takeover also wins over a restore that is still under way.
    const before = own ? ++this.replaced : this.replaced;
    const { tracks, at, index, same } = await findSongs(state);
    if (before !== this.replaced) return "replaced";
    if (tracks.length === 0) return "empty";

    this.report(true);
    this.stopRadio();
    this.replaced++;
    this.list.restore(tracks, state, (i) => at.get(i));
    this.context = state.context;
    this.station.restore(state.radio, state.radioSeen);
    this.failures = 0;

    this.select(index);
    const position = same ? Math.min(state.position, this.duration) : 0;
    this.currentTime = position;
    this.startedAt = same ? state.startedAt : new Date().toISOString();
    this.listenedMs = same ? state.listenedMs : 0;
    if (own) {
      this.takeOver();
      // A queue chosen here beats a session found by the first reading.
      this.server.joinedOrNot();
    } else this.store.owns = false;

    const castMayResume = !own && state.casting && cast.enabled && cast.supported && !cast.connected;
    this.queueChanged();
    // A takeover is a newly chosen song: nothing to wait for or adopt on the receiver.
    const resume = !own && (cast.connected || castMayResume);
    if (resume) {
      this.returning.expect({ playing: state.casting ? state.playing : autoplay, savedAt: state.savedAt }, () => this.store.saveProgress());
    }
    if (resume && cast.connected) {
      // The session was there before the queue: ask what the receiver plays.
      this.playing = this.wantPlay = this.receiver.owned = false;
      this.castResumed(await cast.running());
    } else {
      // While a Cast session may come back, this device stays quiet.
      this.autoplaying = autoplay && !castMayResume;
      if (own && this.remote) {
        // The queue goes to the device the session plays on, with its play.
        const handed = { startedAt: this.startedAt, listenedMs: Math.round(this.listenedMs) };
        this.listenedMs = 0;
        // Not started: the other device must not be paused.
        if (!(await this.server.start(position, autoplay, handed))) return "replaced";
      } else this.setSource(position, this.autoplaying);
    }
    this.station.refill();
    return "restored";
  }

  // The browser didn't let the song start after a reload: go on with the first
  // click that isn't in the player and doesn't start something else.
  private playOnFirstClick() {
    this.autoplaying = false;
    this.unblock?.();
    const key = this.keys[this.index];
    const cancel = onClickOutsidePlayer(() => {
      this.unblock?.();
      if (!this.playing && this.keys[this.index] === key) this.play();
    });
    this.unblock = () => {
      cancel();
      this.unblock = null;
    };
  }

  private queueState(): QueueState {
    const queue = this.list.serialise();
    return {
      ...queue,
      userId: this.store.userId!,
      context: this.context,
      radio: this.radio ? { ...this.radio } : null,
      radioSeen: this.radio ? this.station.lastSeen() : [],
      reasons: this.radio ? queue.reasons : {},
    };
  }

  private progressState(): ProgressState {
    return {
      index: this.index,
      position: this.currentTime,
      // The server's session plays on by itself; a reload must not start the music here too.
      playing: !this.remote && (this.playing || !!this.returning.expected?.playing),
      casting: cast.connected || !!this.returning.expected,
      played: this.list.playedIndices(),
      startedAt: this.startedAt,
      listenedMs: Math.round(this.listenedMs),
      savedAt: Date.now(),
    };
  }

  private queueChanged() {
    this.server.queueChanged();
    this.native?.queueChanged();
    this.store.queueChanged();
  }

  /**
   * Report the current track's play once. `movedOn` means the listener left
   * the track before it ended, which counts as a skip. When the page is closed
   * or reloaded (`unloading`) the play may go on afterwards, so it keeps
   * counting; the server merges the later report into this one.
   */
  private report(movedOn: boolean, unloading = false) {
    // During a session the server records the plays.
    if (this.remote) return;
    const track = this.current;
    const played = Math.round(this.listenedMs);
    const startedAt = this.startedAt;
    if (!unloading) {
      // What comes after this report is a new play.
      this.listenedMs = 0;
      if (played > 0) this.startedAt = new Date().toISOString();
    }
    if (!track || played < MIN_REPORT_MS) return;
    this.recent.set(track.id, Date.now());
    const play = {
      trackId: track.id,
      startedAt,
      playedMs: played,
      durationMs: track.durationMs,
      // A reload while playing is no skip.
      skipped: movedOn && !(unloading && this.playing) && played < track.durationMs * 0.9,
      context: this.context,
    };
    if (unloading && navigator.sendBeacon) {
      navigator.sendBeacon("/api/plays", new Blob([JSON.stringify(play)], { type: "application/json" }));
    } else {
      this.sendPlay(play);
    }
  }

  // In the app a play that couldn't be sent is handed to it.
  private sendPlay(play: PlayReport) {
    api.recordPlay(play).catch((e: unknown) => downloads.unsent(play, e));
  }

  private load(index: number, play = true) {
    this.takeOver();
    this.select(index);
    this.listenedMs = 0;
    this.startedAt = new Date().toISOString();
    this.currentTime = 0;
    this.autoplaying = false;
    this.setSource(0, play);
    this.store.saveProgress();
    this.station.refill();
  }

  /** Plays the queue on a device the server found, or moves the session there. */
  async castTo(deviceId: string) {
    if (!this.current) return toast.show(m.scast_pick_song());
    const moving = this.remote;
    if (moving && deviceId === this.server.device) return;
    const at = this.currentTime;
    const play = this.playing || !!this.returning.expected?.playing;
    if (!moving) {
      this.takeOver();
      // With the SDK connected the slider is the receiver's and ours is kept already.
      if (!cast.connected) this.local.deviceVolume = this.volume;
      this.enterRemote();
      setSteering(true);
      this.receiver.release();
      this.silence();
      cast.endSession();
    }
    this.server.device = deviceId;
    // The play goes over to the server as it is; it is not reported here.
    const handed = moving ? undefined : { startedAt: this.startedAt, listenedMs: Math.round(this.listenedMs) };
    if (handed) this.listenedMs = 0;
    if (!(await this.server.start(at, play, handed)) && handed && this.remote) {
      this.goLocal(at, play);
      // Still the same play.
      this.startedAt = handed.startedAt;
      this.listenedMs = handed.listenedMs;
      this.renewPlay();
    }
  }

  /** Takes control of the session that already runs. */
  joinSession() {
    this.server.rejoin();
  }

  /** Ends the session and goes on here, at the same spot, paused if it was paused. */
  stopCasting() {
    if (!this.remote) return this.server.stop();
    const keys = this.server.sentKeys;
    // Right away, while the click still allows the sound to start.
    this.goLocal(this.currentTime, this.playing);
    void this.takeBack(keys);
  }

  // Ends the session this tab went on from, and continues its play report.
  private async takeBack(keys: number[]) {
    const key = this.keys[this.index];
    const startedAt = this.startedAt;
    const last = await this.server.takeBack();
    if (!last) return;
    // The listener moved on meanwhile: the play is over, report it.
    if (this.remote || this.keys[this.index] !== key || this.startedAt !== startedAt) return this.reportLast(last);
    this.startedAt = last.startedAt;
    this.listenedMs += last.listenedMs;
    if (this.current!.id === last.trackId) {
      if (Math.abs(this.currentTime - last.position) > 3) this.seek(last.position);
      this.renewPlay();
    } else {
      // The server was a song further than the last reading.
      const at = this.keys.indexOf(keys[last.index]);
      if (at < 0 || this.queue[at].id !== last.trackId) return;
      this.select(at);
      this.currentTime = last.position;
      this.setSource(last.position, this.wantPlay);
    }
    this.store.saveProgress();
  }

  private reportLast({ trackId, startedAt, listenedMs }: CastLast) {
    const track = this.queue.find((t) => t.id === trackId);
    if (!track || listenedMs < MIN_REPORT_MS) return;
    this.sendPlay({ trackId, startedAt, playedMs: listenedMs, durationMs: track.durationMs, skipped: listenedMs < track.durationMs * 0.9, context: this.context });
  }

  private enterRemote() {
    this.server.enter();
    this.broken = false;
  }

  private leaveRemote() {
    this.server.leave();
    this.playing = false;
    this.volume = this.local.restoreVolume();
  }

  private goLocal(position: number, play: boolean) {
    this.leaveRemote();
    setSteering(false);
    this.listenedMs = 0;
    this.startedAt = new Date().toISOString();
    this.store.owns = true;
    this.currentTime = position;
    this.setSource(position, play);
    this.store.saveProgress();
  }

  private mayJoin(session: CastSession): boolean {
    return this.server.mayJoin(session, !this.playing && !this.wantPlay);
  }

  private serverUpdate(session: CastSession | null) {
    const join = !this.remote && !!session?.tracks?.length && session.status !== "error" && this.mayJoin(session);
    this.server.joinedOrNot();
    if (join) return this.join(session);
    if (!this.remote) return;
    if (session && session.status !== "error") return this.follow(session);
    // The server ended it (device taken over, an error, or the queue ran out):
    // the queue stays here, paused.
    const ran = this.server.ended;
    const device = this.outputName || m.cast_device_fallback();
    this.goLocal(ran ? 0 : this.currentTime, false);
    if (session) toast.show(m.scast_failed({ device }));
    else if (!ran) toast.show(m.scast_ended());
  }

  // The app may be playing already: its queue wins over what is stored. The
  // server's session is read only afterwards, so it doesn't stop that music.
  private greetApp(userId: number) {
    const before = this.replaced;
    this.native!.hello(userId, (state) => {
      // Unless the listener chose something meanwhile.
      if (before === this.replaced) {
        if (state?.queue?.tracks.length) {
          this.mirror(state);
          if (state.playing) this.server.joinedOrNot();
        } else this.store.restore(this.queue.length === 0, this.restoreStored);
      }
      this.watchSession();
    });
  }

  // Follow the app's player. What it did by itself it has also reported.
  private mirror(state: NativeState) {
    if (this.remote) return;
    const was = { track: this.current, key: this.keys[this.index], playing: this.playing };
    const adopted = !!state.queue?.tracks.length && this.adoptAppQueue(state.queue, state.key);
    if (state.key === null) {
      if (!this.current) return;
      this.native!.dropped();
      this.playing = this.wantPlay = false;
      return this.store.saveProgress();
    }
    const at = this.keys.indexOf(state.key);
    if (at < 0) return this.native!.sync();
    const moved = adopted || state.key !== was.key;
    if (moved) {
      if (was.track && state.key !== was.key && this.listenedMs >= MIN_REPORT_MS) this.recent.set(was.track.id, Date.now());
      this.select(at);
    }
    if (state.duration > 0) this.duration = state.duration;
    this.currentTime = this.lastTime = state.position;
    this.startedAt = state.startedAt || this.startedAt;
    this.listenedMs = state.listenedMs;
    this.playing = this.wantPlay = state.playing;
    this.broken = false;
    if (state.playing) this.store.owns = true;
    if (moved || state.playing !== was.playing) this.store.saveProgress();
    else this.store.saveProgressNow();
    this.native!.followWindow();
    if (moved) this.station.refill();
  }

  // Take the app's queue, e.g. after a reload or when the car chose something.
  // False if it is the one we have already (or a window of it).
  private adoptAppQueue({ tracks, keys, context, radio, original }: NativeQueue, current: number | null): boolean {
    const ids = new Map(this.keys.map((k, i) => [k, this.queue[i].id]));
    const known = [this.native!.sentKeys, this.keys].some((list) => list.join() === keys.join());
    const same = keys.every((k, i) => ids.get(k) === tracks[i].id);
    const sameRadio = radio?.kind === this.radio?.kind && radio?.id === this.radio?.id;
    const sameShuffle = original === undefined || (original !== null) === this.shuffled;
    if (known && same && sameRadio && sameShuffle && context === this.context) return false;
    if (original !== undefined && this.shuffledWindow(keys)) {
      this.followShuffle(original !== null, keys, current);
      return false;
    }
    // Reasons aren't the app's, nor is an older one's shuffle order; after a
    // reload they come from the stored state if it is about the same songs.
    const stored = this.current ? null : this.store.load();
    const restored = stored?.trackIds.join() === tracks.map((t) => t.id).join() ? stored : null;
    const seen = radio && sameRadio ? this.station.lastSeen() : (restored?.radioSeen ?? tracks.map((t) => t.id));
    // Keys that stand for other songs now must not inherit marks.
    if (keys.some((k, i) => ids.has(k) && ids.get(k) !== tracks[i].id) || !keys.some((k) => ids.has(k))) this.list.resetMarks();
    this.list.adopt(tracks, keys);
    if (restored) this.list.apply(restored);
    if (original !== undefined) this.list.followOrder(original);
    this.context = context;
    this.station.stop();
    this.station.restore(radio, radio ? seen : []);
    this.native!.adopted(keys);
    this.replaced++;
    this.failures = 0;
    this.store.owns = true;
    this.store.queueChanged();
    return true;
  }

  // The app has just the songs we sent, in whatever order, and we have more.
  private shuffledWindow(keys: number[]): boolean {
    const sent = new Set(this.native!.sentKeys);
    return keys.length === sent.size && keys.every((k) => sent.has(k)) && this.keys.some((k) => !sent.has(k));
  }

  // Its order covers only the window: shuffle or restore the whole queue here
  // instead and send the app the window of that, so no song is lost.
  private followShuffle(shuffled: boolean, appKeys: number[], current: number | null) {
    this.native!.adopted(appKeys);
    const at = this.keys.indexOf(current!);
    if (shuffled !== this.shuffled && at >= 0) {
      this.select(at);
      this.list.toggleShuffle(this.recent);
    }
    this.edited();
  }

  private appFailed({ code, title = this.current?.title ?? "" }: NativeError) {
    if (code === "skipped") toast.show(m.play_failed_next({ title }));
    else if (code === "unplayable") toast.show(m.play_failed({ title }));
    else if (code === "offline") toast.show(m.play_offline());
    // Any request of the API shows the login if the sign-in is really gone.
    else api.history(undefined, 1).catch(() => {});
  }

  // Take the session over, e.g. after a reload; it wins over what is stored here.
  private join(session: CastSession) {
    this.returning.cancel();
    this.unblock?.();
    this.autoplaying = false;
    this.report(false);
    this.listenedMs = 0;
    const stored = this.store.load();
    this.replaced++;
    // Only the tab that was the player (also before a reload) tells the other
    // devices about the session; one that just looks on stays quiet.
    this.store.owns ||= steering();
    this.local.deviceVolume = this.volume;
    this.enterRemote();
    this.silence();
    // Radio, shuffle and reasons aren't the server's; they come from the stored
    // state if it is about the same queue.
    this.stopRadio();
    // Nothing of the old order or its marks stays.
    this.list.resetMarks();
    this.adoptQueue(session);
    if (stored && stored.trackIds.join() === this.queue.map((t) => t.id).join()) {
      this.list.apply(stored);
      this.station.restore(stored.radio, stored.radioSeen);
    }
    this.wantPlay = session.status !== "paused" && session.status !== "ended";
    this.follow(session);
    this.queueChanged();
    this.station.refill();
  }

  // The server's queue replaces ours.
  private adoptQueue(session: CastSession) {
    const keys = this.list.adopt(session.tracks!, session.keys);
    this.context = session.context;
    this.queueChanged();
    this.server.adopted(keys, session.queueVersion);
    this.select(session.index);
  }

  private follow(session: CastSession) {
    const was = { playing: this.playing, index: this.index };
    if (this.server.hasNewQueue(session)) this.adoptQueue(session);
    const at = this.server.observe(session);
    if (at >= 0 && at !== this.index) {
      this.select(at);
      this.station.refill();
    }
    if (this.server.needsNextWindow(session)) this.queueChanged();
    if (session.status === "playing") this.wantPlay = true;
    else if (session.status === "paused" || session.status === "ended") this.wantPlay = false;
    this.playing = session.status === "playing" || (this.wantPlay && (session.status === "buffering" || session.status === "connecting"));
    if (session.duration > 0) this.duration = session.duration;
    const changed = this.playing !== was.playing || this.index !== was.index;
    this.server.anchor(Math.min(session.position, this.duration));
    // Before it is connected the server doesn't know the device's volume.
    if (session.status !== "connecting") this.volume = session.muted ? 0 : session.volume;
    if (changed) this.store.saveProgress();
    else this.store.saveProgressNow();
    this.resumeRadio();
  }

  // A radio's next songs came too late for the server to go on by itself.
  private resumeRadio() {
    if (!this.radio || !this.server.ranOut) return;
    if (this.index + 1 < this.queue.length) this.remoteSkip(this.index + 1, "jump");
  }

  private remoteNext() {
    if (this.index + 1 < this.queue.length) return this.remoteSkip(this.index + 1, "next");
    // Like here: the last song again, paused.
    this.playing = this.wantPlay = false;
    this.server.stopAtEnd();
    this.store.saveProgress();
  }

  private remoteSkip(index: number, action: "next" | "previous" | "jump") {
    this.takeOver();
    this.select(index);
    this.playing = this.wantPlay = true;
    this.server.skip(action);
    this.store.saveProgress();
    this.station.refill();
  }

  private select(index: number) {
    const track = this.list.select(index);
    this.duration = track.durationMs / 1000;
    this.fellBack = false;
    if (!this.native && "mediaSession" in navigator) {
      navigator.mediaSession.metadata = new MediaMetadata({
        title: track.title,
        artist: track.artist.name,
        album: track.album.name,
        artwork: track.hasCover
          ? [
              { src: coverUrl(track.album.id, 256, covers.rev(track.album.id, track.coverRev)), sizes: "256x256", type: "image/webp" },
              { src: coverUrl(track.album.id, 512, covers.rev(track.album.id, track.coverRev)), sizes: "512x512", type: "image/webp" },
            ]
          : [],
      });
    }
  }
}

// Whether songs fail because the server can't be reached (or the session is gone).
async function serverAway(): Promise<boolean> {
  if (!navigator.onLine) return true;
  try {
    return !(await api.authStatus()).user;
  } catch {
    return true;
  }
}

export const player = new Player();
