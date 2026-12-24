<script lang="ts">
  // One mix: collage, title, the artists it is built on, and its songs with
  // the reason each one is in it.
  import { m } from "../lib/paraglide/messages.js";
  import { api, type MixDetail } from "../lib/api";
  import { duration } from "../lib/format";
  import { mixArtists, mixTitle } from "../lib/mixes";
  import { player } from "../lib/player.svelte";
  import { reasonText } from "../lib/reasons";
  import Icon from "../components/ui/Icon.svelte";
  import MixCover from "../components/discover/MixCover.svelte";
  import TrackRow from "../components/library/TrackRow.svelte";
  import NotFound from "./NotFound.svelte";
  import { downloads } from "../lib/downloads.svelte";
  import DownloadButton from "../components/library/DownloadButton.svelte";
  import OfflineNotice from "../components/ui/OfflineNotice.svelte";

  let { id }: { id: number } = $props();

  let mix = $state<MixDetail | null>(null);
  let status = $state<"loading" | "ok" | "missing" | "error">("loading");

  $effect(() => {
    const ctrl = new AbortController();
    status = "loading";
    api
      .mix(id, ctrl.signal)
      .then((d) => {
        mix = d;
        status = "ok";
      })
      .catch((e) => {
        if (e.name === "AbortError") return;
        status = e.status === 404 ? "missing" : "error";
      });
    return () => ctrl.abort();
  });

  const tracks = $derived(mix?.tracks.map((t) => t.track) ?? []);
  const context = $derived(`mix:${id}`);
  const playingHere = $derived(player.current?.id);
</script>

{#if downloads.offline && (status === "missing" || status === "error")}
  <OfflineNotice />
{:else if status === "missing"}
  <div class="page gone">
    <h1 class="page-title">{m.mix_gone_title()}</h1>
    <p class="muted">{m.mix_gone_body()}</p>
    <a class="btn btn-secondary" href="/">{m.mix_to_discover()}</a>
  </div>
{:else if status === "error"}
  <div class="page"><p class="muted">{m.load_error()}</p></div>
{:else if mix}
  <div class="page" data-palette={mix.palette} class:discovery={mix.kind === "discovery"}>
    <header class="head">
      <div class="art">
        <MixCover {mix} size="clamp(168px, 24vw, 260px)" radius="26px" />
      </div>
      <div class="info">
        <span class="kind muted">{mix.kind === "discovery" ? m.mix_discovery_sub() : m.mixes_title()}</span>
        <h1 class="page-title">{mixTitle(mix)}</h1>
        <p class="byline">
          {#if mix.kind === "discovery"}
            {m.mix_lead_discovery()}
          {:else}
            <span class="artists">{mixArtists(mix)}</span>
            {#if mix.genre}<span class="chip">{mix.genre}</span>{/if}
          {/if}
        </p>
        <p class="muted meta num">{m.track_count({ count: String(mix.trackCount) })} · {duration(mix.durationMs)}</p>
        <div class="actions">
          <button type="button" class="btn btn-primary" onclick={() => player.playTracks(tracks, 0, context)}>
            <Icon name="play" size={16} />
            {m.play()}
          </button>
          <button type="button" class="btn btn-secondary" onclick={() => player.shuffle(tracks, context)}>
            <Icon name="shuffle" size={16} />
            {m.shuffle()}
          </button>
          <DownloadButton kind="mix" {id} name={mixTitle(mix)} tint />
        </div>
      </div>
    </header>

    <ol class="tracks card" aria-label={m.mix_why()}>
      {#each mix.tracks as t, i (t.track.id)}
        <TrackRow track={t.track} dislike="generated" reason={reasonText(t.reason)} onplay={() => player.playTracks(tracks, i, context)} />
      {/each}
    </ol>
  </div>
{:else}
  <div class="page" aria-busy="true"></div>
{/if}

<style>
  .head {
    --accent: var(--fj-block);
    display: flex;
    gap: 32px;
    align-items: flex-end;
    margin-bottom: 32px;
    padding: 20px;
    border-radius: 32px;
    background: color-mix(in srgb, var(--accent) 22%, var(--fj-surface));
  }
  [data-palette="1"] .head {
    --accent: var(--fj-alt);
  }
  [data-palette="2"] .head {
    --accent: color-mix(in srgb, var(--fj-block) 50%, var(--fj-alt));
  }
  [data-palette="3"] .head {
    --accent: color-mix(in srgb, var(--fj-block) 55%, var(--fj-text));
  }
  [data-palette="4"] .head {
    --accent: color-mix(in srgb, var(--fj-alt) 60%, var(--fj-text));
  }
  [data-palette="5"] .head {
    --accent: color-mix(in srgb, var(--fj-block) 40%, var(--fj-muted));
  }
  .discovery .head {
    --accent: var(--fj-text);
    background: var(--fj-surface);
    outline: 2px dashed var(--fj-text);
    outline-offset: -2px;
  }
  .info {
    display: flex;
    flex-direction: column;
    gap: 8px;
    min-width: 0;
  }
  .kind {
    font-size: 14px;
    font-weight: 600;
  }
  .byline {
    margin: 0;
    font-size: 17px;
    display: flex;
    flex-wrap: wrap;
    gap: 8px 12px;
    align-items: center;
  }
  .artists {
    font-weight: 600;
  }
  .chip {
    padding: 2px 12px;
    border-radius: 14px;
    background: var(--fj-bg);
    font-size: 13px;
    font-weight: 600;
  }
  .meta {
    margin: 0;
    font-size: 15px;
  }
  .actions {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
    margin-top: 6px;
  }
  .tracks {
    list-style: none;
    margin: 0;
    padding: 12px;
  }
  .gone {
    display: flex;
    flex-direction: column;
    gap: 12px;
    align-items: flex-start;
  }
  @media (max-width: 720px) {
    .head {
      flex-direction: column;
      align-items: stretch;
      gap: 18px;
      padding: 16px;
      border-radius: 26px;
    }
    .art {
      align-self: center;
    }
    .tracks {
      padding: 6px;
    }
  }
</style>
