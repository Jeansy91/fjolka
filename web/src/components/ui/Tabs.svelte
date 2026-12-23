<script lang="ts">
  // Underlined tabs, as in the header and the library. Every tab is a link, so
  // the browser's back button and links to a tab work. The row scrolls sideways
  // when the tabs don't fit (phones) and keeps the active one in view.
  export interface TabItem {
    id: string;
    href: string;
    label: string;
    /** A number shown next to the label; hidden when 0 or missing. */
    badge?: number;
    /** `alert` stands out (something waits for you), `plain` is quiet. */
    tone?: "alert" | "plain";
  }

  let { tabs, active, label }: { tabs: TabItem[]; active: string; label: string } = $props();
  let nav: HTMLElement;

  $effect(() => {
    active;
    const el = nav?.querySelector<HTMLElement>("a.active");
    if (!el || nav.scrollWidth <= nav.clientWidth) return;
    nav.scrollTo({ left: el.offsetLeft - (nav.clientWidth - el.offsetWidth) / 2 });
  });
</script>

<nav bind:this={nav} class="tabs" aria-label={label}>
  {#each tabs as t (t.id)}
    <a href={t.href} class:active={active === t.id} aria-current={active === t.id ? "page" : undefined}>
      {t.label}
      {#if t.badge}<span class="badge num {t.tone ?? 'plain'}">{t.badge > 999 ? "999+" : t.badge}</span>{/if}
    </a>
  {/each}
</nav>

<style>
  .tabs {
    display: flex;
    gap: 28px;
    overflow-x: auto;
    scrollbar-width: none;
    border-bottom: 1px solid var(--fj-line);
    margin: 28px 0 4px;
  }
  .tabs::-webkit-scrollbar {
    display: none;
  }
  a {
    height: 48px;
    display: flex;
    align-items: center;
    gap: 8px;
    flex-shrink: 0;
    font-size: 16px;
    white-space: nowrap;
    color: var(--fj-muted);
    border-bottom: 3px solid transparent;
    margin-bottom: -1px;
  }
  a:hover {
    color: var(--fj-text);
  }
  a.active {
    color: var(--fj-text);
    font-weight: 600;
    border-bottom-color: var(--fj-text);
  }
  .badge {
    min-width: 22px;
    height: 22px;
    padding: 0 7px;
    border-radius: 11px;
    font-size: 12px;
    font-weight: 700;
    display: inline-flex;
    align-items: center;
    justify-content: center;
  }
  .badge.plain {
    background: var(--fj-tint);
    color: var(--fj-text);
  }
  .badge.alert {
    background: var(--fj-block);
    color: var(--fj-on-block);
  }

  @media (max-width: 720px) {
    .tabs {
      gap: 22px;
      margin-top: 22px;
    }
    a {
      font-size: 15px;
    }
  }
</style>
