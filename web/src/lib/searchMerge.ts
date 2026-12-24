// Merges the hits of the two sources of the search beyond the library: Deezer,
// which is fast, and MusicBrainz, which knows the ids that wishing needs. The
// answers arrive one after another, so the order of what is already shown never
// changes: a hit that is there already is filled in, others are appended.
import { fold } from "./match.ts";
import type { AcqAlbum, AcqArtistHit, AcqSearch, AcqSongHit } from "./api/requests.ts";

/** What the merge adds to a hit: a stable {#each} key, and whether MusicBrainz has confirmed it. */
export type Merged<T> = T & { key: string; mb?: boolean };

export interface MergedSearch {
  artists: Merged<AcqArtistHit>[];
  albums: Merged<AcqAlbum>[];
  songs: Merged<AcqSongHit>[];
}

/** The folded title without notes in brackets such as "(Remastered)" or "[Live]". */
export function baseTitle(title: string): string {
  let s = title;
  let before;
  do {
    before = s;
    s = s.replace(/\([^()]*\)|\[[^[\]]*\]/g, " ");
  } while (s !== before);
  return fold(s) || fold(title);
}

interface Hit {
  mbid: string;
  deezerId?: string;
}

interface Rules<T> {
  /** Hits of the two sources with the same key are the same thing. */
  match: (hit: T) => string;
  /** Picks among several matching hits. */
  prefer?: (shown: T, hit: T) => boolean;
  /** Updates a shown hit with what came in. */
  fill: (shown: Merged<T>, hit: T) => void;
}

// Changes `list` in place, so that references and reactivity stay.
function mergeList<T extends Hit>(list: Merged<T>[], incoming: T[], rules: Rules<T>) {
  for (const hit of incoming) {
    const fromMb = !hit.deezerId;
    // The same hit of the same source, when asked again.
    let target = list.find((s) => (fromMb ? s.mb && s.mbid === hit.mbid : s.deezerId === hit.deezerId));
    if (!target && hit.mbid) target = list.find((s) => s.mbid === hit.mbid);
    if (!target) {
      // The hit of the other source; each one takes at most one.
      const key = rules.match(hit);
      const candidates = list.filter(
        (s) => (fromMb ? !s.mb : !s.deezerId) && (!s.mbid || !hit.mbid || s.mbid === hit.mbid) && rules.match(s) === key,
      );
      target = candidates.find((s) => rules.prefer?.(s, hit)) ?? candidates[0];
    }
    if (target) {
      rules.fill(target, hit);
      if (fromMb) target.mb = true;
      else target.deezerId ||= hit.deezerId;
      continue;
    }
    const key = hit.mbid || `dz-${hit.deezerId}`;
    if (!list.some((s) => s.key === key)) list.push({ ...hit, key, mb: fromMb });
  }
}

// Whether the incoming status, which may be "nothing", replaces the shown one.
// MusicBrainz answers by id and is believed; Deezer only counts for hits that
// MusicBrainz has not confirmed and that it knows at least as well.
function believes(shown: Merged<Hit>, hit: Hit) {
  if (!hit.deezerId) return true;
  return !shown.mb && (!shown.mbid || !!hit.mbid);
}

function fillArtist(shown: Merged<AcqArtistHit>, hit: AcqArtistHit) {
  if (believes(shown, hit)) {
    shown.monitored = hit.monitored;
    shown.requested = hit.requested;
  }
  shown.libraryId = hit.libraryId ?? shown.libraryId;
  shown.mbid ||= hit.mbid;
  shown.type ||= hit.type;
  shown.disambiguation ||= hit.disambiguation;
  shown.imageUrl ||= hit.imageUrl;
}

function fillAlbum(shown: Merged<AcqAlbum> | AcqAlbum, hit: AcqAlbum) {
  const trusted = believes(shown as Merged<AcqAlbum>, hit);
  // "Nothing" never takes back that one of the sources found it in the library.
  if (hit.status === "library" || (trusted && shown.status !== "library")) {
    shown.status = hit.status;
    shown.library = hit.library ?? shown.library;
  }
  // MusicBrainz knows types and dates better; Deezer only fills gaps.
  const fromMb = !hit.deezerId;
  if ((fromMb || !shown.primaryType) && hit.primaryType) {
    shown.primaryType = hit.primaryType;
    shown.secondaryTypes = hit.secondaryTypes;
  }
  if ((fromMb || !shown.year) && hit.year) {
    shown.year = hit.year;
    shown.firstReleaseDate = hit.firstReleaseDate;
  }
  shown.mbid ||= hit.mbid;
  shown.artistMbid ||= hit.artistMbid;
  shown.artistLibraryId ??= hit.artistLibraryId;
  shown.coverUrl ||= hit.coverUrl;
  shown.deezerId ||= hit.deezerId;
}

function fillSong(shown: Merged<AcqSongHit>, hit: AcqSongHit) {
  shown.libraryTrackId = hit.libraryTrackId ?? shown.libraryTrackId;
  shown.mbid ||= hit.mbid;
  shown.artistMbid ||= hit.artistMbid;
  shown.lengthMs ||= hit.lengthMs;
  const album = hit.album;
  if (!album) return;
  if (!shown.album) shown.album = album;
  else if (baseTitle(shown.album.title) === baseTitle(album.title)) fillAlbum(shown.album, album);
  // Another album: the shown one stays, unless MusicBrainz has something to tell about its own.
  else if (!hit.deezerId && album.status !== "none") shown.album = album;
}

const titleKey = (x: { title: string; artist: string }) => `${baseTitle(x.title)}\n${fold(x.artist)}`;

/** Adds the answer of one source to what is shown, changing `shown` in place. */
export function mergeSearch(shown: MergedSearch, answer: AcqSearch) {
  mergeList<AcqArtistHit>(shown.artists, answer.artists ?? [], { match: (a) => fold(a.name), fill: fillArtist });
  mergeList<AcqAlbum>(shown.albums, answer.albums ?? [], {
    match: titleKey,
    prefer: (a, b) => a.primaryType === b.primaryType,
    fill: fillAlbum,
  });
  mergeList<AcqSongHit>(shown.songs, answer.songs ?? [], { match: titleKey, fill: fillSong });
}
