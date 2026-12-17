// Texts of mixes. The server sends the main artists; the sentence is composed here.
import { m } from "./paraglide/messages.js";
import type { Mix } from "./api";

export function mixTitle(mix: Pick<Mix, "kind" | "position">): string {
  return mix.kind === "discovery" ? m.mix_discovery() : m.mix_title({ number: String(mix.position) });
}

export function mixArtists(mix: Pick<Mix, "artists">): string {
  const [a, b, c] = mix.artists.map((x) => x.name);
  if (!a) return "";
  if (!b) return m.mix_artists_one({ a });
  if (!c) return m.mix_artists_two({ a, b });
  return m.mix_artists_more({ a, b });
}
