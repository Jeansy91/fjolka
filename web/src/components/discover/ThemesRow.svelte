<script lang="ts">
  // One scrolling row on the start page: the genre playlists made for the
  // person, their own themes, and the tile that starts a new theme.
  import { m } from "../../lib/paraglide/messages.js";
  import { api, type Theme, type ThemeSuggestion } from "../../lib/api";
  import { player } from "../../lib/player.svelte";
  import { router } from "../../lib/router.svelte";
  import { toast } from "../../lib/toast.svelte";
  import { discoveryRange } from "../../lib/discoveryRange.svelte";
  import { RowScroll } from "../../lib/rowScroll.svelte";
  import Icon from "../ui/Icon.svelte";
  import RowArrows from "../ui/RowArrows.svelte";
  import ThemeCard from "./ThemeCard.svelte";
  import ThemeDialog from "./ThemeDialog.svelte";

  let forYou = $state<Theme[]>([]);
  let mine = $state<Theme[]>([]);
  let suggestions = $state<ThemeSuggestion[]>([]);
  // A ready-made playlist the person already has as their own theme (e.g.
  // kept, or typed the same) is not shown twice.
  const forYouShown = $derived(
    forYou.filter((f) => !mine.some((t) => t.name.toLocaleLowerCase() === f.name.toLocaleLowerCase())),
  );
  let status = $state<"loading" | "ok" | "error">("loading");
  let creating = $state(false);
  let playing = $state<number | null>(null);
  const scroll = new RowScroll();

  // The playlists follow the stored discovery range, so a change of it loads
  // them again (the server mixes them anew).
  $effect(() => {
    discoveryRange.saved;
    const ctrl = new AbortController();
    api
      .themes(ctrl.signal)
      .then((r) => {
        forYou = r.forYou;
        mine = r.mine;
        suggestions = r.suggestions;
        status = "ok";
      })
      .catch((e) => {
        if (e.name !== "AbortError") status = "error";
      });
    return () => ctrl.abort();
  });

  async function play(t: Theme) {
    if (playing !== null) return;
    playing = t.id;
    try {
      const d = await api.theme(t.id);
      player.playTracks(
        d.tracks.map((x) => x.track),
        0,
        `theme:${t.id}`,
      );
    } catch {
      toast.show(m.theme_play_failed());
    } finally {
      playing = null;
    }
  }
</script>

<section class="row" aria-labelledby="themes-title" aria-busy={status === "loading"}>
  <div class="row-head">
    <h2 class="section-title" id="themes-title">{m.themes_title()}</h2>
    <RowArrows {scroll} />
  </div>
  {#if status === "error"}
    <p class="muted">{m.theme_failed()}</p>
  {:else if status === "loading"}
    <div class="theme-row" aria-hidden="true">
      {#each Array(4) as _, i (i)}<div class="skeleton"></div>{/each}
    </div>
  {:else}
    <div class="theme-row fade-row bleeds" {@attach scroll.attach}>
      <button type="button" class="create" onclick={() => (creating = true)}>
        <span class="plus" aria-hidden="true"><Icon name="plus" size={26} /></span>
        <span class="title">{m.themes_new()}</span>
        <span class="sub">{m.themes_new_sub()}</span>
      </button>
      {#each mine as t (t.id)}
        <ThemeCard theme={t} busy={playing !== null} onplay={() => play(t)} />
      {/each}
      {#each forYouShown as t (t.id)}
        <ThemeCard theme={t} busy={playing !== null} onplay={() => play(t)} />
      {/each}
    </div>
  {/if}
</section>

{#if creating}
  <ThemeDialog
    {suggestions}
    onclose={() => (creating = false)}
    ondone={(t) => {
      creating = false;
      router.go(`/themes/${t.id}`);
    }}
  />
{/if}

<style>
  .row {
    display: flex;
    flex-direction: column;
    gap: 14px;
  }
  .row-head {
    display: flex;
    justify-content: space-between;
    align-items: baseline;
  }
  .theme-row {
    display: flex;
    gap: 16px;
    overflow-x: auto;
    scroll-snap-type: x proximity;
    /* Room for focus rings, and a little air above the scrollbar. */
    padding: 5px 5px 10px;
    margin: -5px;
    scroll-padding-inline: var(--fj-fade-width);
  }
  .theme-row > :global(*) {
    flex: 0 0 188px;
    scroll-snap-align: start;
  }
  .skeleton {
    height: 268px;
    border-radius: 26px;
    background: var(--fj-track);
  }
  .create {
    display: flex;
    flex-direction: column;
    justify-content: flex-end;
    gap: 2px;
    padding: 14px 16px;
    min-height: 44px;
    border: 0;
    border-radius: 26px;
    background: var(--fj-alt-tint);
    color: var(--fj-text);
    text-align: left;
    font: inherit;
  }
  .create:hover {
    background: color-mix(in srgb, var(--fj-alt) 30%, var(--fj-alt-tint));
  }
  .create:focus-visible {
    outline: 3px solid var(--fj-text);
    outline-offset: 2px;
  }
  .plus {
    width: 56px;
    height: 56px;
    border-radius: 28px;
    background: var(--fj-block);
    color: var(--fj-on-block);
    display: flex;
    align-items: center;
    justify-content: center;
    margin-bottom: auto;
  }
  .title {
    font-size: 17px;
    font-weight: 700;
    letter-spacing: -0.01em;
  }
  .sub {
    font-size: 14px;
    line-height: 1.3;
    color: var(--fj-muted);
  }
  @media (max-width: 720px) {
    .theme-row {
      gap: 12px;
      margin-inline: calc(-1 * var(--fj-gutter));
      padding-inline: var(--fj-gutter);
      scroll-padding-inline: var(--fj-gutter);
    }
    .theme-row > :global(*) {
      flex-basis: 168px;
    }
    .skeleton {
      height: 230px;
    }
  }
</style>
