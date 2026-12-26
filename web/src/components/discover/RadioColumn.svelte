<script lang="ts">
  // Discover on wide screens: radios of artists, started with one click.
  import { m } from "../../lib/paraglide/messages.js";
  import { api, type RadioStations } from "../../lib/api";
  import { pickStations } from "../../lib/stationPick";
  import { stationActive, stationReason, StationStarter } from "../../lib/stations.svelte";
  import ArtistAvatar from "../library/ArtistAvatar.svelte";
  import Icon from "../ui/Icon.svelte";

  // `empty` tells the page that there is nothing to show (none, or they failed
  // to load), so that the column gives up its place.
  let { empty = $bindable(false) }: { empty?: boolean } = $props();

  let stations = $state.raw<RadioStations | null>(null);
  const starter = new StationStarter();

  $effect(() => {
    const ctrl = new AbortController();
    api
      .radioStations(ctrl.signal)
      .then((s) => {
        stations = s;
        empty = !s.top.length && !s.fresh.length && !s.liked.length;
      })
      .catch((e) => {
        if (e.name !== "AbortError") empty = true;
      });
    return () => ctrl.abort();
  });

  // While loading, the two usual groups with nothing but placeholders.
  const groups = $derived.by(() => {
    const picked = stations && pickStations(stations);
    const all = [
      { key: "top", title: m.radio_section_top(), items: picked?.top ?? [] },
      { key: "fresh", title: m.radio_section_fresh(), items: picked?.fresh ?? [] },
      { key: "liked", title: m.radio_section_liked(), items: picked?.liked ?? [] },
    ];
    return picked ? all.filter((g) => g.items.length) : all.slice(0, 2);
  });
</script>

{#if !empty}
  <aside class="card radio" aria-labelledby="radio-column-title" aria-busy={!stations}>
    <div class="head">
      <h2 id="radio-column-title">{m.radio_column_title()}</h2>
      <a class="muted all" href="/radio">{m.see_all()}</a>
    </div>
    <div class="list">
      {#each groups as group (group.key)}
        <section aria-labelledby={`radio-column-${group.key}`}>
          <h3 class="muted" id={`radio-column-${group.key}`}>{group.title}</h3>
          {#if stations}
            <ul>
              {#each group.items as s (s.artist.id)}
                {@const active = stationActive(s)}
                {@const reason = active ? m.radio_playing() : stationReason(s)}
                {@const plays = active ? undefined : s.reason.playCount}
                <li class="station" class:active>
                  <ArtistAvatar artist={s.artist} size="46px" sizes="46px" />
                  <div class="meta">
                    <a class="name" href={`/artists/${s.artist.id}`}>{s.artist.name}</a>
                    <span class="why muted" title={reason}>{plays ? m.radio_top_reason_short({ count: String(plays) }) : reason}</span>
                  </div>
                  <button
                    type="button"
                    class="play"
                    aria-label={m.radio_start_artist({ name: s.artist.name })}
                    aria-busy={starter.starting === s.artist.id}
                    disabled={starter.starting !== null}
                    onclick={() => starter.start(s)}
                  >
                    <Icon name="play" size={18} />
                  </button>
                </li>
              {/each}
            </ul>
          {:else}
            <ul aria-hidden="true">
              {#each Array(4) as _, i (i)}
                <li class="station"><span class="skeleton avatar"></span><span class="skeleton line"></span></li>
              {/each}
            </ul>
          {/if}
        </section>
      {/each}
    </div>
  </aside>
{/if}

<style>
  .radio {
    display: flex;
    flex-direction: column;
    gap: 12px;
    min-width: 0;
    padding: 22px 0 14px;
    position: sticky;
    top: calc(var(--fj-header-h) + 28px);
    max-height: calc(100dvh - var(--fj-header-h) - var(--fj-player-h) - 56px);
    overflow: hidden;
  }
  .head {
    display: flex;
    justify-content: space-between;
    align-items: baseline;
    gap: 12px;
    padding: 0 22px;
  }
  h2 {
    font-size: 18px;
    font-weight: 600;
    letter-spacing: -0.01em;
  }
  .all {
    font-size: 14px;
    font-weight: 500;
    white-space: nowrap;
  }
  .all:hover {
    color: var(--fj-text);
  }
  /* Scrolls in a window too low for all rows. */
  .list {
    display: flex;
    flex-direction: column;
    gap: 12px;
    min-height: 0;
    overflow-y: auto;
    padding: 4px 14px;
  }
  h3 {
    margin: 0 8px 4px;
    font-size: 13px;
    font-weight: 600;
    letter-spacing: 0;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .station {
    display: flex;
    align-items: center;
    gap: 12px;
    height: 62px;
    padding: 8px;
    border-radius: 16px;
  }
  .station.active {
    background: var(--fj-tint);
  }
  .station > :global(:first-child) {
    flex-shrink: 0;
  }
  .meta {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  .name,
  .why {
    max-width: 100%;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .name {
    align-self: flex-start;
    font-size: 15px;
    font-weight: 600;
  }
  .name:hover {
    text-decoration: underline;
    text-underline-offset: 3px;
  }
  /* Inside the clipped box an outer ring would be cut off. */
  .name:focus-visible {
    outline-offset: -3px;
  }
  .why {
    font-size: 13px;
  }
  .play {
    flex-shrink: 0;
    width: 40px;
    height: 40px;
    padding: 0;
    border: 0;
    border-radius: 20px;
    background: var(--fj-tint);
    color: var(--fj-text);
    display: flex;
    align-items: center;
    justify-content: center;
  }
  /* The row has the tint already. */
  .active .play {
    background: var(--fj-surface);
  }
  .play:disabled {
    cursor: progress;
  }
  .play[aria-busy="true"] {
    opacity: 0.6;
  }
  .skeleton {
    background: var(--fj-track);
  }
  .avatar {
    width: 46px;
    height: 46px;
    border-radius: 50%;
  }
  .line {
    width: 55%;
    height: 14px;
    border-radius: 7px;
  }
</style>
