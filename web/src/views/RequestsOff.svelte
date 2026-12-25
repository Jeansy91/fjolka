<script lang="ts">
  // What the wishes pages show while the server has no Prowlarr or download client.
  import { m } from "../lib/paraglide/messages.js";
  import { session } from "../lib/session.svelte";
</script>

<div class="page">
  <section class="card box">
    <h1 class="page-title">{m.req_title()}</h1>
    <p class="muted">{m.req_off()}</p>
    {#if session.isAdmin}
      <a class="btn btn-primary" href="/admin/downloads">{m.dl_setup_link()}</a>
    {:else}
      <p class="muted">{m.req_off_member()}</p>
    {/if}
  </section>
</div>

<style>
  .box {
    padding: 40px;
    display: flex;
    flex-direction: column;
    gap: 20px;
    align-items: flex-start;
    max-width: 640px;
  }
  p {
    margin: 0;
  }
</style>
