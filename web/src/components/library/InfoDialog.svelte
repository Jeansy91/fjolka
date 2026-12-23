<script lang="ts">
  // Details of an album or artist, and its pages on MusicBrainz.
  import { m } from "../../lib/paraglide/messages.js";
  import Icon from "../ui/Icon.svelte";
  import Modal from "../ui/Modal.svelte";

  let {
    title,
    subtitle,
    rows,
    links,
    unmatched,
    onclose,
  }: {
    title: string;
    subtitle: string;
    /** Rows without a value are left out; "\n" separates lines. */
    rows: { label: string; value: string }[];
    links: { label: string; href: string }[];
    /** Shown instead of the links when there is no match. */
    unmatched: string;
    onclose: () => void;
  } = $props();
</script>

<Modal {title} {subtitle} width={520} {onclose}>
  <dl>
    {#each rows.filter((r) => r.value) as r (r.label)}
      <dt class="muted">{r.label}</dt>
      <dd class="num">{r.value}</dd>
    {/each}
  </dl>
  <section>
    <h3>MusicBrainz</h3>
    <p class="muted">{m.info_mb_about()}</p>
    {#if links.length}
      <ul>
        {#each links as l (l.href)}
          <li>
            <a href={l.href} target="_blank" rel="noopener noreferrer"><span>{l.label}</span><Icon name="external" /></a>
          </li>
        {/each}
      </ul>
    {:else}
      <p>{unmatched}</p>
    {/if}
  </section>
</Modal>

<style>
  dl {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr);
    gap: 8px 20px;
    margin: 0;
    flex-shrink: 0;
  }
  dd {
    margin: 0;
    white-space: pre-line;
    overflow-wrap: anywhere;
  }
  section {
    flex-shrink: 0;
    border-top: 1px solid var(--fj-line);
    padding-top: 16px;
  }
  h3 {
    font-size: 16px;
  }
  p {
    margin: 6px 0 0;
    font-size: 14px;
    line-height: 1.5;
  }
  ul {
    list-style: none;
    margin: 12px 0 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  a {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    min-height: 48px;
    padding: 8px 14px;
    border-radius: 14px;
    background: var(--fj-bg);
    font-weight: 600;
  }
  a:hover {
    background: var(--fj-tint);
  }
  a :global(svg) {
    flex-shrink: 0;
  }
</style>
