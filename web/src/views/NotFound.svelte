<script lang="ts">
  import { m } from "../lib/paraglide/messages.js";
</script>

<div class="page">
  <section class="card box">
    <h1 class="page-title">{m.not_found()}</h1>
    <a class="btn btn-primary" href="/">{m.back_home()}</a>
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
</style>
