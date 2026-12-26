<script lang="ts">
  // What a page that needs the server shows while offline.
  import { m } from "../../lib/paraglide/messages.js";
  import { downloads } from "../../lib/downloads.svelte";

  // `inline`: inside a page that has its own margins.
  let { inline = false }: { inline?: boolean } = $props();
</script>

<div class:page={!inline}>
  <section class="card">
    <h2>{m.off_notice_title()}</h2>
    <p class="muted">{m.off_notice_body()}</p>
    {#if downloads.available}
      <a class="btn btn-secondary" href="/settings/downloads">{m.off_notice_link()}</a>
    {/if}
  </section>
</div>

<style>
  .card {
    max-width: 560px;
    padding: 24px;
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 10px;
  }
  h2 {
    font-size: 22px;
  }
  p {
    margin: 0;
  }
</style>
