// What happens on a thumbs down, whichever button it came from.
import type { Track } from "./api";
import { likes } from "./likes.svelte";
import { m } from "./paraglide/messages.js";
import { player } from "./player.svelte";
import { toast } from "./toast.svelte";

export async function toggleDislike(track: Track) {
  if (likes.isDisliked(track)) {
    if (!(await likes.setDisliked(track, false))) toast.show(m.rating_failed());
    return;
  }
  const wasLiked = likes.isLiked(track);
  if (!(await likes.setDisliked(track, true))) return toast.show(m.rating_failed());
  // Taken back while the request was under way.
  if (!likes.isDisliked(track)) return;
  player.dropDisliked(track.id);
  toast.show(m.disliked_toast(), { label: m.undo(), run: () => void undo(track, wasLiked) });
}

// Only the dislike goes; a like that was there comes back.
async function undo(track: Track, wasLiked: boolean) {
  if (!likes.isDisliked(track)) return;
  const done = wasLiked ? likes.setLiked(track, true) : likes.setDisliked(track, false);
  if (!(await done)) toast.show(m.rating_failed());
}
