// Which stations the "Start a radio" column on Discover shows.
import type { RadioStation, RadioStations } from "./api";

const ROWS = 8;
const PER_GROUP = 4;

/** Up to four of the person's artists and four new ones; a short group is
 *  filled up with the other one, then with liked artists. No artist twice. */
export function pickStations(s: RadioStations) {
  const seen = new Set<number>();
  const take = (list: RadioStation[], n: number) => {
    const out: RadioStation[] = [];
    for (const st of list) {
      if (out.length >= n) break;
      if (seen.has(st.artist.id)) continue;
      seen.add(st.artist.id);
      out.push(st);
    }
    return out;
  };
  const top = take(s.top, PER_GROUP);
  const fresh = take(s.fresh, PER_GROUP);
  top.push(...take(s.top, ROWS - top.length - fresh.length));
  fresh.push(...take(s.fresh, ROWS - top.length - fresh.length));
  const liked = take(s.liked, ROWS - top.length - fresh.length);
  return { top, fresh, liked };
}
