// Ratings (heart and thumbs down) shared by every list a track appears in. A
// song is liked, disliked or neither. Tracks carry the server's value; toggles
// made in this session, and newer ones from the Android app, override it.
import { api, type Track } from "./api";

export interface Rating {
  liked: boolean;
  disliked: boolean;
}

class Likes {
  private overrides = $state<Record<number, Rating>>({});
  /** Counts the changes the server accepted; watch it to refresh counts. */
  version = $state(0);
  // The number of the last change per song: only that one may be rolled back.
  private changes = new Map<number, number>();

  /** Told after the server took a rating made here (the Android app listens). */
  onRated: ((id: number, rating: Rating) => void) | null = null;

  rating(t: Track): Rating {
    return this.overrides[t.id] ?? { liked: t.liked, disliked: !!t.disliked };
  }

  isLiked(t: Track): boolean {
    return this.rating(t).liked;
  }

  isDisliked(t: Track): boolean {
    return this.rating(t).disliked;
  }

  /** The song with the rating as it is now, e.g. to send it on. */
  rated(t: Track): Track {
    const rating = this.overrides[t.id];
    return rating ? { ...t, liked: rating.liked, disliked: rating.disliked } : t;
  }

  toggle(t: Track): Promise<boolean> {
    return this.setLiked(t, !this.isLiked(t));
  }

  /** Liking takes a dislike back. False if the request failed (nothing changed then). */
  setLiked(t: Track, liked: boolean): Promise<boolean> {
    const rating = { liked, disliked: !liked && this.isDisliked(t) };
    return this.change(t, rating, () => api.setLike(t.id, liked));
  }

  /** Disliking takes a like back. False if the request failed (nothing changed then). */
  setDisliked(t: Track, disliked: boolean): Promise<boolean> {
    const rating = { liked: !disliked && this.isLiked(t), disliked };
    return this.change(t, rating, () => api.setDislike(t.id, disliked));
  }

  /** A rating that is newer than anything known here. */
  learn(id: number, rating: Rating) {
    this.changes.set(id, (this.changes.get(id) ?? 0) + 1);
    this.overrides[id] = rating;
  }

  /** Whether this session holds its own value for the song. */
  overridden(id: number): boolean {
    return id in this.overrides;
  }

  private async change(t: Track, rating: Rating, send: () => Promise<void>): Promise<boolean> {
    const before = this.rating(t);
    this.learn(t.id, rating);
    const change = this.changes.get(t.id);
    try {
      await send();
    } catch {
      if (this.changes.get(t.id) === change) this.overrides[t.id] = before;
      return false;
    }
    this.version++;
    this.onRated?.(t.id, rating);
    return true;
  }
}

export const likes = new Likes();
