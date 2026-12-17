// The audio player. The <audio> element lives outside the component tree,
// so playback survives navigation and language switches.
import { coverUrl, streamUrl, type Track } from "./api";

class Player {
  queue = $state<Track[]>([]);
  index = $state(-1);
  playing = $state(false);
  currentTime = $state(0);
  duration = $state(0);
  volume = $state(1);

  private audio: HTMLAudioElement;

  constructor() {
    this.audio = new Audio();
    this.audio.preload = "auto";
    try {
      const v = Number(localStorage.getItem("fjolka.volume"));
      if (Number.isFinite(v) && v >= 0 && v <= 1 && localStorage.getItem("fjolka.volume") !== null) this.volume = v;
    } catch {
      /* ignore */
    }
    this.audio.volume = this.volume;
    this.audio.addEventListener("play", () => (this.playing = true));
    this.audio.addEventListener("pause", () => (this.playing = false));
    this.audio.addEventListener("timeupdate", () => (this.currentTime = this.audio.currentTime));
    this.audio.addEventListener("durationchange", () => {
      if (Number.isFinite(this.audio.duration)) this.duration = this.audio.duration;
    });
    this.audio.addEventListener("ended", () => this.next());

    if ("mediaSession" in navigator) {
      const ms = navigator.mediaSession;
      ms.setActionHandler("play", () => this.audio.play());
      ms.setActionHandler("pause", () => this.audio.pause());
      ms.setActionHandler("previoustrack", () => this.previous());
      ms.setActionHandler("nexttrack", () => this.next());
      ms.setActionHandler("seekto", (d) => d.seekTime !== undefined && this.seek(d.seekTime));
    }
  }

  get current(): Track | undefined {
    return this.queue[this.index];
  }

  get upNext(): Track[] {
    return this.queue.slice(this.index + 1);
  }

  /** Replace the queue and start playing at `start`. */
  playTracks(tracks: Track[], start = 0) {
    if (tracks.length === 0) return;
    this.queue = tracks;
    this.load(Math.min(Math.max(start, 0), tracks.length - 1));
  }

  playAt(index: number) {
    if (index >= 0 && index < this.queue.length) this.load(index);
  }

  toggle() {
    if (!this.current) return;
    if (this.audio.paused) this.audio.play().catch(() => {});
    else this.audio.pause();
  }

  next() {
    if (this.index + 1 < this.queue.length) this.load(this.index + 1);
    else {
      this.audio.pause();
      this.audio.currentTime = 0;
    }
  }

  previous() {
    // Like most players: restart the song unless we are at its beginning.
    if (this.audio.currentTime > 3 || this.index <= 0) this.seek(0);
    else this.load(this.index - 1);
  }

  seek(seconds: number) {
    if (!Number.isFinite(seconds)) return;
    this.audio.currentTime = seconds;
    this.currentTime = seconds;
  }

  setVolume(v: number) {
    this.volume = Math.min(Math.max(v, 0), 1);
    this.audio.volume = this.volume;
    try {
      localStorage.setItem("fjolka.volume", String(this.volume));
    } catch {
      /* ignore */
    }
  }

  /** Stop and forget the queue, e.g. on sign-out. */
  reset() {
    this.audio.pause();
    this.audio.removeAttribute("src");
    this.audio.load();
    this.queue = [];
    this.index = -1;
    this.currentTime = 0;
    this.duration = 0;
  }

  private load(index: number) {
    const track = this.queue[index];
    this.index = index;
    this.currentTime = 0;
    this.duration = track.durationMs / 1000;
    this.audio.src = streamUrl(track.id);
    this.audio.play().catch(() => (this.playing = false));
    if ("mediaSession" in navigator) {
      navigator.mediaSession.metadata = new MediaMetadata({
        title: track.title,
        artist: track.artist.name,
        album: track.album.name,
        artwork: track.hasCover ? [{ src: coverUrl(track.album.id) }] : [],
      });
    }
  }
}

export const player = new Player();
