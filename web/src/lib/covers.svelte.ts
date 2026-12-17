// Cover revisions that changed in this session. Lists and players were loaded
// with the old revision; this overrides it, so a new cover shows up everywhere
// at once without reloading.
class Covers {
  private revs = $state<Record<number, number>>({});

  /** The revision to use for an album: a newer one from this session, else `loaded`. */
  rev(albumId: number, loaded?: number): number | undefined {
    return this.revs[albumId] ?? loaded;
  }

  set(albumId: number, rev: number) {
    this.revs[albumId] = rev;
  }
}

export const covers = new Covers();
