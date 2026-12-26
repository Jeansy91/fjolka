<script lang="ts">
  // Title and side navigation of the settings and administration pages.
  import type { Snippet } from "svelte";
  import { RowScroll } from "../../lib/rowScroll.svelte";
  import Icon, { type IconName } from "./Icon.svelte";
  import "./sections.css";

  let {
    title,
    base,
    sections,
    active,
    children,
  }: {
    title: string;
    /** Path the sections live under, e.g. "/settings". */
    base: string;
    sections: { id: string; label: string; icon: IconName }[];
    active: string;
    children: Snippet;
  } = $props();

  // On narrow screens the section list scrolls sideways: keep the active one visible.
  let sideNav = $state<HTMLElement>();
  const sideScroll = new RowScroll();
  $effect(() => {
    active;
    sections.length; // a section may appear later
    sideNav?.querySelector<HTMLElement>("a.active")?.scrollIntoView({ block: "nearest", inline: "nearest" });
  });
</script>

<div class="page">
  <h1 class="page-title">{title}</h1>

  <div class="layout">
    <nav class="side fade-row" bind:this={sideNav} aria-label={title} {@attach sideScroll.attach}>
      {#each sections as s (s.id)}
        <a href={`${base}/${s.id}`} class:active={active === s.id} aria-current={active === s.id ? "page" : undefined}>
          <Icon name={s.icon} />
          <span>{s.label}</span>
        </a>
      {/each}
    </nav>

    <div class="content">
      {@render children()}
    </div>
  </div>
</div>

<style>
  .layout {
    margin-top: 28px;
    display: grid;
    grid-template-columns: 220px minmax(0, 720px);
    gap: 32px;
    align-items: start;
  }
  .content {
    display: flex;
    flex-direction: column;
    gap: 16px;
  }
  .side {
    display: flex;
    flex-direction: column;
    gap: 2px;
    position: sticky;
    top: calc(var(--fj-header-h) + 28px);
  }
  .side a {
    display: flex;
    align-items: center;
    gap: 12px;
    height: 44px;
    padding: 0 14px;
    border-radius: 22px;
    color: var(--fj-muted);
    font-size: 15px;
  }
  .side a:hover {
    color: var(--fj-text);
  }
  .side a.active {
    background: var(--fj-tint);
    color: var(--fj-text);
    font-weight: 600;
  }
  @media (max-width: 900px) {
    .layout {
      grid-template-columns: minmax(0, 1fr);
      gap: 16px;
    }
    .side {
      position: static;
      flex-direction: row;
      overflow-x: auto;
      scrollbar-width: none;
      scroll-padding-inline: var(--fj-fade-width);
    }
    .side a {
      flex-shrink: 0;
    }
  }
</style>
