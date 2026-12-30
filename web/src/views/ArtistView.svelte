<script lang="ts">
  import { m } from "../lib/paraglide/messages.js";
  import { api, type ArtistDetail, type SimilaritySource } from "../lib/api";
  import { player } from "../lib/player.svelte";
  import { requests } from "../lib/requests.svelte";
  import { prefs } from "../lib/prefs.svelte";
  import { RowScroll } from "../lib/rowScroll.svelte";
  import { toast } from "../lib/toast.svelte";
  import { artistNames, NAMES_SHOWN } from "../lib/artistNames";
  import AlbumRow from "../components/library/AlbumRow.svelte";
  import ArtistAvatar from "../components/library/ArtistAvatar.svelte";
  import Icon from "../components/ui/Icon.svelte";
  import InfoDialog from "../components/library/InfoDialog.svelte";
  import MissingAlbums from "../components/requests/MissingAlbums.svelte";
  import TrackRow from "../components/library/TrackRow.svelte";
  import NotFound from "./NotFound.svelte";
  import { downloads } from "../lib/downloads.svelte";
  import OfflineNotice from "../components/ui/OfflineNotice.svelte";

  let { id }: { id: number } = $props();

  let artist = $state<ArtistDetail | null>(null);
  let status = $state<"loading" | "ok" | "missing" | "error">("loading");
  let busy = $state(false);
  let showInfo = $state(false);
  const similarScroll = new RowScroll();

  $effect(() => {
    const ctrl = new AbortController();
    status = "loading";
    api
      .artist(id, ctrl.signal)
      .then((a) => {
        artist = a;
        status = "ok";
      })
      .catch((e) => {
        if (e.name === "AbortError") return;
        status = e.status === 404 ? "missing" : "error";
      });
    return () => ctrl.abort();
  });

  // The biography from artist.nfo wins; else Wikipedia in the UI language, else in the other one.
  const bioLang = $derived<"de" | "en" | null>(
    !artist || artist.nfoBio ? null : artist.bio[prefs.locale] ? prefs.locale : artist.bio.de ? "de" : artist.bio.en ? "en" : null,
  );
  const bio = $derived(artist?.nfoBio || (artist && bioLang ? artist.bio[bioLang] : null));
  const bioSource = $derived(artist && bioLang ? artist.wikipediaUrl[bioLang] : null);
  // Only online sources are credited; the person's own files need no note.
  const textCredit = $derived(!!bio && !!bioSource);
  const imageCredit = $derived(artist?.hasImage ? artist.imageCreditUrl : null);

  // The text shows three lines; a button reveals the rest when there is more.
  let bioEl = $state<HTMLElement>();
  let expanded = $state(false);
  let clamped = $state(false);
  $effect(() => {
    id;
    expanded = false;
  });
  $effect(() => {
    bio;
    const el = bioEl;
    if (!el) return;
    const measure = () => {
      if (!expanded) clamped = el.scrollHeight > el.clientHeight + 1;
    };
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  });

  function longDuration(ms: number) {
    const mins = Math.round(ms / 60000);
    const h = Math.floor(mins / 60);
    return h ? m.duration_hm({ h: String(h), m: String(mins % 60) }) : m.duration_m({ m: String(mins) });
  }

  const years = $derived(
    artist?.firstYear ? (artist.firstYear === artist.lastYear ? `${artist.firstYear}` : `${artist.firstYear}–${artist.lastYear}`) : "",
  );

  // Former and other names: a line under the name, all of them in the info dialog.
  const names = $derived(artist ? artistNames(artist) : null);
  const nameLine = $derived.by(() => {
    if (!names) return "";
    const few = (list: string[]) => list.slice(0, NAMES_SHOWN).join(", ");
    return [
      names.current && m.artist_now({ name: names.current }),
      names.former.length && m.artist_formerly({ names: few(names.former) }),
      names.other.length && m.artist_also_known({ names: few(names.other) }),
    ]
      .filter(Boolean)
      .join(" · ");
  });

  const infoRows = $derived(
    artist
      ? [
          { label: m.info_albums(), value: String(artist.albums.length) },
          { label: m.info_songs(), value: String(artist.trackCount) },
          { label: m.info_duration(), value: longDuration(artist.durationMs) },
          { label: m.info_years(), value: years },
          { label: m.info_genres(), value: artist.genres.join(", ") },
          { label: m.info_former_name(), value: names?.former.join("\n") ?? "" },
          { label: m.info_current_name(), value: names?.current ?? "" },
          { label: m.info_other_names(), value: names?.other.join("\n") ?? "" },
        ]
      : [],
  );
  const infoLinks = $derived(artist?.mbid ? [{ label: m.info_mb_artist(), href: `https://musicbrainz.org/artist/${artist.mbid}` }] : []);

  const sourceLabel: Record<SimilaritySource, () => string> = {
    listenbrainz: () => "ListenBrainz",
    lastfm: () => "Last.fm",
    local: () => m.similar_source_local(),
  };
  const sourceNames = (sources: SimilaritySource[]) => sources.map((s) => sourceLabel[s]()).join(", ");

  async function artistRadio() {
    if (!artist || busy) return;
    busy = true;
    try {
      if (!(await player.startRadio("artist", artist.id))) toast.show(m.radio_nothing());
    } catch {
      toast.show(m.radio_failed());
    } finally {
      busy = false;
    }
  }

  async function playAll(shuffle: boolean) {
    if (!artist || busy) return;
    busy = true;
    try {
      const tracks = await api.artistTracks(artist.id);
      if (shuffle) player.shuffle(tracks, `artist:${artist.id}`);
      else player.playTracks(tracks, 0, `artist:${artist.id}`);
    } finally {
      busy = false;
    }
  }
</script>

{#if downloads.offline && (status === "missing" || status === "error")}
  <OfflineNotice />
{:else if status === "missing"}
  <NotFound />
{:else if status === "error"}
  <div class="page"><p class="muted">{m.load_error()}</p></div>
{:else if artist}
  <div class="page">
    <header class="hero">
      <ArtistAvatar {artist} size="clamp(140px, 18vw, 220px)" sizes="220px" />
      <div class="info">
        <h1 class="page-title">{artist.name}</h1>
        {#if nameLine}
          <p class="names muted">{nameLine}</p>
        {/if}
        <p class="meta muted num">
          {m.album_count({ count: String(artist.albums.length) })} · {m.track_count({ count: String(artist.trackCount) })} · {longDuration(
            artist.durationMs,
          )}{years ? ` · ${years}` : ""}
          {#if artist.website}<span> ·&nbsp;</span><a class="ext muted" href={artist.website} target="_blank" rel="noopener noreferrer">{m.artist_website()}</a>{/if}
        </p>
        {#if artist.genres.length}
          <ul class="genres">
            {#each artist.genres as g (g)}<li>{g}</li>{/each}
          </ul>
        {/if}
        <div class="actions">
          <button type="button" class="btn btn-primary" disabled={busy} onclick={() => playAll(false)}>
            <Icon name="play" size={16} />{m.play_all()}
          </button>
          <button type="button" class="btn btn-secondary" disabled={busy} onclick={() => playAll(true)}>
            <Icon name="shuffle" size={16} />{m.shuffle()}
          </button>
          {#if !downloads.offline}
            <button type="button" class="btn btn-secondary" disabled={busy} onclick={artistRadio}>
              <Icon name="radio" size={16} />{m.artist_radio()}
            </button>
          {/if}
          <button type="button" class="icon-btn" aria-label={m.artist_info()} title={m.artist_info()} onclick={() => (showInfo = true)}>
            <Icon name="info" />
          </button>
        </div>
      </div>
    </header>

    {#if bio || imageCredit}
      <section class="bio">
        {#if bio}
          <p class="text" class:clamp={!expanded} lang={bioLang ?? ""} bind:this={bioEl} id="artist-bio">{bio}</p>
          {#if clamped || expanded}
            <button type="button" class="more" aria-expanded={expanded} aria-controls="artist-bio" onclick={() => (expanded = !expanded)}>
              {expanded ? m.artist_bio_less() : m.artist_bio_more()}
            </button>
          {/if}
        {/if}
        {#if textCredit || imageCredit}
          <p class="credit muted">
            {#if textCredit}
              {m.artist_credit_text()} <a href={bioSource} target="_blank" rel="noopener noreferrer">Wikipedia ({bioLang?.toUpperCase()})</a>,
              <a href="https://creativecommons.org/licenses/by-sa/4.0/" target="_blank" rel="noopener noreferrer">CC BY-SA 4.0</a>
            {/if}
            {#if imageCredit}
              {#if textCredit}·{/if}
              {m.artist_credit_image()}
              <a href={imageCredit} target="_blank" rel="noopener noreferrer">{artist.imageSource === "fanart" ? "fanart.tv" : "Wikipedia"}</a>
            {/if}
          </p>
        {/if}
      </section>
    {/if}

    {#if artist.topTracks.length}
      <section>
        <h2 class="section-title">{artist.topScope === "you" ? m.top_you() : m.top_everyone()}</h2>
        <ol class="card list">
          {#each artist.topTracks as t, i (t.id)}
            <TrackRow track={t} onplay={() => player.playTracks(artist!.topTracks, i, `artist:${artist!.id}`)} />
          {/each}
        </ol>
      </section>
    {/if}

    {#if artist.albums.length}
      <section>
        <AlbumRow title={m.artist_albums()} albums={artist.albums} href={`/artists/${artist.id}/albums`} />
      </section>
    {/if}

    {#if artist.mbid && !downloads.offline && requests.usable}
      <MissingAlbums artistId={artist.id} name={artist.name} />
    {/if}

    {#if artist.similar.length}
      {@const inLibrary = artist.similar.filter((s) => s.inLibrary && s.id !== undefined)}
      {@const others = artist.similar.filter((s) => !s.inLibrary || s.id === undefined)}
      <section aria-labelledby="similar-title">
        <h2 class="section-title" id="similar-title">{m.similar_artists()}</h2>
        {#if inLibrary.length}
          <ul class="similar fade-row" {@attach similarScroll.attach}>
            {#each inLibrary as s (s.id)}
              <li>
                <a href={`/artists/${s.id}`} title={m.similar_in_library_title({ sources: sourceNames(s.sources) })}>
                  <ArtistAvatar artist={{ id: s.id!, coverAlbumId: s.coverAlbumId ?? null, coverRev: s.coverRev, hasImage: s.hasImage, imageRev: s.imageRev }} size="112px" sizes="112px" />
                  <span class="name">{s.name}</span>
                </a>
              </li>
            {/each}
          </ul>
        {/if}
        {#if others.length}
          <ul class="chips" aria-label={m.similar_not_in_library()}>
            {#each others as s (s.mbid ?? s.name)}
              <li>
                {#if s.mbid}
                  <a
                    class="chip"
                    href={`https://musicbrainz.org/artist/${s.mbid}`}
                    target="_blank"
                    rel="noopener noreferrer"
                    title={`${m.musicbrainz_open({ name: s.name })} · ${m.similar_in_library_title({ sources: sourceNames(s.sources) })}`}>{s.name}</a
                  >
                {:else}
                  <span class="chip" title={m.similar_in_library_title({ sources: sourceNames(s.sources) })}>{s.name}</span>
                {/if}
              </li>
            {/each}
          </ul>
        {/if}
      </section>
    {/if}

    {#if artist.appearsOn.length}
      <section>
        <AlbumRow title={m.appears_on()} albums={artist.appearsOn} href={`/artists/${artist.id}/albums?appearsOn`} />
      </section>
    {/if}
  </div>
{/if}

{#if showInfo && artist}
  <InfoDialog title={m.artist_info()} subtitle={artist.name} rows={infoRows} links={infoLinks} unmatched={m.info_mb_artist_unmatched()} onclose={() => (showInfo = false)} />
{/if}

<style>
  .hero {
    display: flex;
    align-items: center;
    gap: 36px;
    margin-bottom: 40px;
  }
  .info {
    display: flex;
    flex-direction: column;
    gap: 12px;
    min-width: 0;
  }
  .page-title {
    font-size: clamp(36px, 5vw, 64px);
    letter-spacing: -0.03em;
    line-height: 1;
    overflow-wrap: anywhere;
  }
  .names {
    margin: 0;
    font-size: 16px;
    overflow-wrap: anywhere;
  }
  .meta {
    margin: 0;
    font-size: 16px;
  }
  .genres {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  .genres li {
    background: var(--fj-tint);
    padding: 4px 12px;
    border-radius: 14px;
    font-size: 13px;
    font-weight: 600;
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    margin-top: 4px;
  }
  .ext {
    font-weight: 600;
    white-space: nowrap;
  }
  .ext:hover {
    color: var(--fj-text);
    text-decoration: underline;
    text-underline-offset: 3px;
  }
  .bio {
    max-width: 760px;
    margin-top: -8px;
  }
  .bio .text {
    margin: 0;
    font-size: 15px;
    line-height: 1.6;
    overflow-wrap: anywhere;
    hyphens: auto;
  }
  .bio .text.clamp {
    display: -webkit-box;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 3;
    line-clamp: 3;
    overflow: hidden;
  }
  .more {
    min-height: 44px;
    padding: 0;
    background: none;
    border: 0;
    color: var(--fj-text);
    font: inherit;
    font-size: 14px;
    font-weight: 600;
    text-decoration: underline;
    text-underline-offset: 3px;
    cursor: pointer;
  }
  .credit {
    margin: 0;
    font-size: 12px;
    line-height: 1.5;
  }
  .credit a {
    text-decoration: underline;
    text-underline-offset: 2px;
  }
  .credit a:hover {
    color: var(--fj-text);
  }
  section {
    margin-bottom: 40px;
  }
  .section-title {
    margin-bottom: 16px;
  }
  .similar {
    list-style: none;
    /* Room for focus rings at the sides. */
    margin: 0 -5px;
    padding: 4px 5px 8px;
    scroll-padding-inline: var(--fj-fade-width);
    display: flex;
    gap: 20px;
    overflow-x: auto;
    scrollbar-width: none;
  }
  .similar li {
    flex: 0 0 112px;
    min-width: 0;
  }
  .similar a {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 10px;
    text-align: center;
  }
  .similar .name {
    max-width: 100%;
    font-size: 14px;
    font-weight: 600;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .similar a:hover .name {
    text-decoration: underline;
    text-underline-offset: 3px;
  }
  .chips {
    list-style: none;
    margin: 16px 0 0;
    padding: 0;
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  .chip {
    display: inline-flex;
    align-items: center;
    min-height: 32px;
    padding: 0 14px;
    border-radius: 16px;
    box-shadow: 0 0 0 1px var(--fj-line);
    color: var(--fj-muted);
    font-size: 13px;
    font-weight: 500;
  }
  a.chip {
    position: relative;
  }
  a.chip::after {
    content: "";
    position: absolute;
    inset: -6px -2px; /* a 44 px touch target around the small chip */
  }
  a.chip:hover {
    color: var(--fj-text);
  }
  .list {
    list-style: none;
    margin: 0;
    padding: 8px;
  }
  @media (max-width: 720px) {
    .hero {
      flex-direction: column;
      align-items: flex-start;
      gap: 20px;
    }
  }
</style>
