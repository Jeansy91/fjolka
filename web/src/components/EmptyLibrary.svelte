<script lang="ts">
  import { m } from "../lib/paraglide/messages.js";
  import { api, type ScanStatus } from "../lib/api";
  import { session } from "../lib/session.svelte";

  // Shown when the library has no albums. Offers a scan and reports progress.
  let { onfinished }: { onfinished: () => void } = $props();

  let status = $state<ScanStatus | null>(null);

  $effect(() => {
    let timer: ReturnType<typeof setTimeout>;
    let stopped = false;
    const poll = async () => {
      try {
        const s = await api.scanStatus();
        const wasRunning = status?.running;
        status = s;
        if (wasRunning && !s.running) onfinished();
      } catch {
        /* server unreachable; keep polling */
      }
      if (!stopped) timer = setTimeout(poll, status?.running ? 1000 : 5000);
    };
    poll();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  });

  async function scan() {
    await api.startScan();
    status = { ...(status ?? { seen: 0, added: 0, updated: 0, removed: 0, failed: 0 }), running: true };
  }
</script>

<section class="card empty">
  <h1 class="page-title">{m.empty_library_title()}</h1>
  <p class="muted">{m.empty_library_body()}</p>
  {#if status?.error}
    <p class="error">{status.error}</p>
  {/if}
  {#if session.isAdmin}
    <button type="button" class="btn btn-primary" disabled={status?.running} onclick={scan}>
      {status?.running ? m.scan_running({ seen: String(status.seen) }) : m.scan_now()}
    </button>
  {/if}
</section>

<style>
  .empty {
    padding: 40px;
    display: flex;
    flex-direction: column;
    gap: 14px;
    align-items: flex-start;
    max-width: 720px;
  }
  p {
    margin: 0;
    font-size: 16px;
    line-height: 1.5;
  }
  .error {
    font-family: ui-monospace, monospace;
    font-size: 14px;
  }
</style>
