// "Why this?" texts for the reasons of radio tracks.
import { m } from "./paraglide/messages.js";
import type { RadioReason } from "./api";

export function reasonText(r: RadioReason | undefined): string {
  if (!r) return "";
  const artist = r.artistName ?? "";
  const track = r.trackTitle ?? "";
  switch (r.code) {
    case "seed":
      return m.reason_seed();
    case "similar_track":
      return m.reason_similar_track({ track });
    case "similar_artist":
      return m.reason_similar_artist({ artist });
    case "same_artist":
      return m.reason_same_artist({ artist });
    case "co_listened":
      return track ? m.reason_co_listened_track({ track }) : m.reason_co_listened({ artist });
    case "liked":
      return m.reason_liked();
    case "often_played":
      return m.reason_often_played();
    case "new_to_you":
      return m.reason_new_to_you();
    case "deep_cut":
      return m.reason_deep_cut();
    case "fetched":
      return artist ? m.reason_fetched({ artist }) : m.reason_fetched_plain();
    case "genre":
      return m.reason_genre({ genre: r.genre ?? "" });
    default:
      return m.reason_library();
  }
}
