// Like state shared by every list a track appears in. Tracks carry the
// server's value; toggles made in this session override it.
import { api, type Track } from "./api";

class Likes {
  private overrides = $state<Record<number, boolean>>({});
  /** Counts the changes the server accepted; watch it to refresh counts. */
  version = $state(0);

  isLiked(t: Track): boolean {
    return this.overrides[t.id] ?? t.liked;
  }

  async toggle(t: Track) {
    const next = !this.isLiked(t);
    this.overrides[t.id] = next;
    try {
      await api.setLike(t.id, next);
      this.version++;
    } catch {
      this.overrides[t.id] = !next;
    }
  }
}

export const likes = new Likes();
