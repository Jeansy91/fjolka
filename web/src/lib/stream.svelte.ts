// Picks how a track is streamed: the original file when the browser can
// play it and the listener wants original quality, otherwise a transcode in
// the best format this browser supports.
import type { Track } from "./api";

export const qualities = ["original", "max", "high", "normal", "low"] as const;
export type Quality = (typeof qualities)[number];

type Codec = "opus" | "aac" | "mp3";

// kbit/s per quality. Opus sounds as good at lower rates as AAC/MP3 do higher up.
const bitrates: Record<Exclude<Quality, "original">, Record<Codec, number>> = {
  max: { opus: 320, aac: 320, mp3: 320 },
  high: { opus: 192, aac: 256, mp3: 256 },
  normal: { opus: 128, aac: 160, mp3: 160 },
  low: { opus: 64, aac: 96, mp3: 96 },
};

// MIME types for original files, by file extension.
const mimes: Record<string, string> = {
  mp3: "audio/mpeg",
  flac: "audio/flac",
  m4a: "audio/mp4",
  mp4: "audio/mp4",
  aac: "audio/aac",
  ogg: "audio/ogg",
  oga: "audio/ogg",
  opus: 'audio/ogg; codecs="opus"',
  wav: "audio/wav",
  webm: "audio/webm",
};

const probe = typeof Audio !== "undefined" ? new Audio() : null;
const playable = new Map<string, boolean>();

/** Whether this browser can play a file format natively. */
export function canPlay(format: string): boolean {
  let ok = playable.get(format);
  if (ok === undefined) {
    const mime = mimes[format];
    ok = !!mime && !!probe && probe.canPlayType(mime) !== "";
    playable.set(format, ok);
  }
  return ok;
}

let bestCodec: Codec | undefined;
function codec(): Codec {
  if (!bestCodec) {
    if (probe?.canPlayType('audio/ogg; codecs="opus"')) bestCodec = "opus";
    else if (probe?.canPlayType("audio/aac")) bestCodec = "aac";
    else bestCodec = "mp3";
  }
  return bestCodec;
}

// What a Chromecast plays as it is: MP3, FLAC, AAC, Ogg (Vorbis, Opus) and WAV.
// Other formats (ALAC, WMA, AIFF, ...) are transcoded for it.
const castContentTypes: Record<string, string> = {
  mp3: "audio/mpeg",
  flac: "audio/flac",
  m4a: "audio/mp4",
  mp4: "audio/mp4",
  aac: "audio/aac",
  ogg: "audio/ogg",
  oga: "audio/ogg",
  opus: "audio/ogg",
  wav: "audio/wav",
};

class Streaming {
  /** Set by the server: whether ffmpeg is available. */
  available = $state(false);
  quality = $state<Quality>(read());

  setQuality(q: Quality) {
    this.quality = q;
    try {
      localStorage.setItem("fjolka.quality", q);
    } catch {
      /* private mode */
    }
  }

  /**
   * Returns the stream URL and whether it is a transcode. `force` asks for a
   * transcode even if the original looks playable, e.g. after it failed.
   */
  source(track: Track, start = 0, force = false): { url: string; transcoded: boolean } {
    const base = `/api/tracks/${track.id}/stream`;
    const wantsOriginal = this.quality === "original" && canPlay(track.format) && !force;
    if (wantsOriginal || !this.available) return { url: base, transcoded: false };
    const c = codec();
    // Formats the browser can't play still get the best quality on "Original".
    const q = this.quality === "original" ? "max" : this.quality;
    const params = new URLSearchParams({ format: c, bitrate: String(bitrates[q][c]) });
    if (start > 0) params.set("start", start.toFixed(1));
    return { url: `${base}?${params}`, transcoded: true };
  }

  /**
   * Like `source`, for a Chromecast: the path below the Cast token's address
   * (`/tracks/{id}/stream...`) and the content type. The original goes out when
   * the listener wants original quality and the receiver can play the format;
   * otherwise an MP3 (the safest format for a stream of unknown length) at the
   * bitrate of the chosen quality, at most 320 kbit/s.
   */
  castSource(track: Track, start = 0, force = false): { path: string; contentType: string; transcoded: boolean } {
    const base = `/tracks/${track.id}/stream`;
    const original = castContentTypes[track.format];
    if ((this.quality === "original" && original && !force) || !this.available) {
      return { path: base, contentType: original ?? "audio/mpeg", transcoded: false };
    }
    const q = this.quality === "original" ? "max" : this.quality;
    const params = new URLSearchParams({ format: "mp3", bitrate: String(bitrates[q].mp3) });
    if (start > 0) params.set("start", start.toFixed(1));
    return { path: `${base}?${params}`, contentType: "audio/mpeg", transcoded: true };
  }
}

function read(): Quality {
  try {
    const v = localStorage.getItem("fjolka.quality");
    return qualities.includes(v as Quality) ? (v as Quality) : "original";
  } catch {
    return "original";
  }
}

export const streaming = new Streaming();
