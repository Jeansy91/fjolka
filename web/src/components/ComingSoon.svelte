<script lang="ts">
  import { m } from "../lib/paraglide/messages.js";

  let { title, body }: { title: string; body: string } = $props();
</script>

<div class="page">
  <section class="card soon">
    <span class="badge">{m.coming_soon()}</span>
    <h1 class="page-title">{title}</h1>
    <p class="muted">{body}</p>
  </section>
</div>

<style>
  .soon {
    padding: 40px;
    max-width: 640px;
    display: flex;
    flex-direction: column;
    gap: 14px;
    align-items: flex-start;
  }
  .badge {
    background: var(--fj-block);
    color: var(--fj-on-block);
    font-size: 13px;
    font-weight: 700;
    padding: 4px 12px;
    border-radius: 12px;
  }
  p {
    margin: 0;
    font-size: 16px;
    line-height: 1.5;
  }
</style>
