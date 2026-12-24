// Tells open lists that songs were added to a playlist, e.g. the liked songs
// that are in no playlist yet.

class PlaylistChanges {
  /** Counts the additions; watch it to react to the next one. */
  version = $state(0);
  /** The songs of the last addition. */
  ids: number[] = [];

  added(ids: number[]) {
    this.ids = ids;
    this.version++;
  }
}

export const playlistChanges = new PlaylistChanges();
