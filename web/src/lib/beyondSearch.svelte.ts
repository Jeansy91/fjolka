// The search beyond the library, shared by the search page and the wishes page:
// Deezer and one MusicBrainz request per kind run side by side, each answer is
// merged into what is shown as soon as it is there, and the whole search is
// cached, so that going back shows it at once.
import { untrack } from "svelte";
import { m } from "./paraglide/messages.js";
import { api, ApiError, type AcqAlbum, type AcqArtistHit, type AcqSearch, type AcqSongHit } from "./api";
import { requests } from "./requests.svelte";
import { createSearchCache } from "./searchCache.svelte";
import { mergeSearch, type Merged } from "./searchMerge";
import { toast } from "./toast.svelte";

export type BeyondKind = "artists" | "albums" | "tracks";

interface Source {
  id: string;
  mb: boolean;
  ask: (signal: AbortSignal) => Promise<AcqSearch>;
}

/** "off": the source is switched off (or the server offline), which is no failure. */
type SourceState = "pending" | "ok" | "failed" | "off";

export class BeyondSearch {
  artists = $state<Merged<AcqArtistHit>[]>([]);
  albums = $state<Merged<AcqAlbum>[]>([]);
  songs = $state<Merged<AcqSongHit>[]>([]);
  private states = $state<Record<string, SourceState>>({});
  private running = new Map<string, AbortController>();
  private sources: Source[];
  readonly text: string;

  constructor(text: string, sources: Source[]) {
    this.text = text;
    this.sources = sources;
  }

  /** A source has not answered yet. */
  get pending() {
    return this.sources.some((s) => (this.states[s.id] ?? "pending") === "pending");
  }
  get pendingMusicBrainz() {
    return this.sources.some((s) => s.mb && (this.states[s.id] ?? "pending") === "pending");
  }
  /** At least one source has answered with results, which may be none. */
  get delivered() {
    return this.sources.some((s) => this.states[s.id] === "ok");
  }
  /** No source delivered, and at least one failed. */
  get failed() {
    if (this.pending) return false;
    const states = this.sources.map((s) => this.states[s.id]);
    return !states.includes("ok") && states.includes("failed");
  }

  /** Asks every source that is not being asked already: at first, and again on return. */
  load() {
    for (const source of this.sources) {
      if (this.running.has(source.id)) continue;
      const ctrl = new AbortController();
      this.running.set(source.id, ctrl);
      // A source that delivered before is asked again quietly.
      if (this.states[source.id] !== "ok") this.states[source.id] = "pending";
      source
        .ask(ctrl.signal)
        .then((answer) => {
          if (ctrl.signal.aborted) return;
          mergeSearch(this, answer);
          this.states[source.id] = "ok";
        })
        .catch((e) => {
          if (ctrl.signal.aborted || this.states[source.id] === "ok") return;
          // "offline" and Deezer switched off are no failures to tell about.
          const silent = e instanceof ApiError && (e.code === "offline" || e.code === "deezer_off");
          this.states[source.id] = silent ? "off" : "failed";
        })
        .finally(() => {
          if (this.running.get(source.id) === ctrl) this.running.delete(source.id);
        });
    }
  }

  abort() {
    for (const ctrl of this.running.values()) ctrl.abort();
    this.running.clear();
  }

  /** Marks a wish on every hit of the same album. */
  markAlbum(album: AcqAlbum, status: "wanted" | "requested") {
    const same = (a: AcqAlbum) => (!!album.mbid && a.mbid === album.mbid) || (!!album.deezerId && a.deezerId === album.deezerId);
    album.status = status;
    for (const a of this.albums) if (same(a)) a.status = status;
    for (const s of this.songs) if (s.album && same(s.album)) s.album.status = status;
  }
}

const cache = createSearchCache<BeyondSearch>({ dispose: (s) => s.abort() });

/**
 * The search for `text`, from the cache when there is one, with its requests
 * started or repeated. `kind` searches only that kind (a chip of the search
 * page); `songs` adds songs to the overview.
 */
export function openBeyondSearch(text: string, { kind, songs = false, limit = 8 }: { kind?: BeyondKind; songs?: boolean; limit?: number } = {}): BeyondSearch {
  return untrack(() => {
    const key = JSON.stringify([text, kind ?? "", songs, limit]);
    const search = cache.get(key, () => {
      const kinds: BeyondKind[] = kind ? [kind] : songs ? ["artists", "albums", "tracks"] : ["artists", "albums"];
      const deezer: Source = {
        id: "deezer",
        mb: false,
        ask: (signal) => api.acqSearch(text, limit, { source: "deezer", type: kind, songs: !kind && songs, signal }),
      };
      const musicBrainz = kinds.map(
        (type): Source => ({ id: type, mb: true, ask: (signal) => api.acqSearch(text, limit, { type, broad: !kind, signal }) }),
      );
      return new BeyondSearch(text, [deezer, ...musicBrainz]);
    });
    // Only a different search text ends requests that are still running.
    for (const other of cache.values()) if (other.text !== text) other.abort();
    search.load();
    return search;
  });
}

function resolveFailed(e: unknown) {
  toast.show(e instanceof ApiError && e.status === 404 ? m.search_resolve_missing() : requests.errorText(e));
}

/** Fills in the MusicBrainz id of a Deezer artist. False when there is none; the person is told. */
export async function resolveArtist(hit: AcqArtistHit): Promise<boolean> {
  if (hit.mbid) return true;
  try {
    const found = await api.resolveArtist(hit.name);
    hit.mbid = found.mbid;
    hit.type ||= found.type;
    hit.disambiguation ||= found.disambiguation;
    hit.libraryId = found.libraryId ?? hit.libraryId;
    hit.monitored = found.monitored;
    hit.requested = found.requested;
    return true;
  } catch (e) {
    resolveFailed(e);
    return false;
  }
}

/** Fills in the MusicBrainz id of a Deezer album, like resolveArtist. */
export async function resolveAlbum(album: AcqAlbum, artist = album.artist): Promise<boolean> {
  if (album.mbid) return true;
  try {
    const found = await api.resolveAlbum(artist, album.title);
    album.mbid = found.mbid;
    album.artistMbid ||= found.artistMbid;
    album.artistLibraryId ??= found.artistLibraryId;
    if (found.status !== "none") {
      album.status = found.status;
      album.library = found.library ?? album.library;
    }
    return true;
  } catch (e) {
    resolveFailed(e);
    return false;
  }
}
