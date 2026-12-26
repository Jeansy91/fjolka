// What the radio page and the "Start a radio" column on Discover share about
// radio stations: the reason text, which one is running and starting one.
import { m } from "./paraglide/messages.js";
import type { RadioStation } from "./api";
import { player } from "./player.svelte";
import { toast } from "./toast.svelte";

export function stationReason(s: RadioStation): string {
  const r = s.reason;
  if (r.code === "top_artist") return m.radio_top_reason({ count: String(r.playCount ?? 0) });
  if (r.code === "liked_song") return m.radio_liked_reason({ title: r.trackTitle ?? "" });
  return m.radio_fresh_reason({ artist: r.artistName ?? "" });
}

export const stationActive = (s: RadioStation) => player.radio?.kind === "artist" && player.radio.id === s.artist.id;

/** Starts stations, one at a time. */
export class StationStarter {
  /** The artist whose radio is being started. */
  starting = $state<number | null>(null);

  start = async (s: RadioStation) => {
    if (this.starting !== null) return;
    this.starting = s.artist.id;
    try {
      if (!(await player.startRadio("artist", s.artist.id))) toast.show(m.radio_nothing());
    } catch {
      toast.show(m.radio_failed());
    } finally {
      this.starting = null;
    }
  };
}
