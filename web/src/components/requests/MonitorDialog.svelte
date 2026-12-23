<script lang="ts">
  // Starts monitoring an artist: asks whether the older albums are loaded too,
  // then sends the request itself.
  import { m } from "../../lib/paraglide/messages.js";
  import type { AcqRequest } from "../../lib/api";
  import { requests } from "../../lib/requests.svelte";
  import { session } from "../../lib/session.svelte";
  import Modal from "../ui/Modal.svelte";
  import Switch from "../ui/Switch.svelte";

  let {
    mbid,
    name,
    missing,
    onclose,
    ondone,
  }: {
    mbid: string;
    name: string;
    /** Older albums missing from the library, when the caller knows it. */
    missing?: number;
    onclose: () => void;
    ondone: (req: AcqRequest, past: boolean) => void;
  } = $props();

  let past = $state(false);
  let busy = $state(false);

  // A member with a weekly quota needs an approval for the older albums, even if
  // their normal wishes are accepted right away.
  const quota = $derived(!session.isAdmin && (requests.info?.weeklyQuota ?? 0) > 0);
  const pending = $derived(!session.isAdmin && (requests.info?.approval === "always" || (quota && past)));

  async function confirm() {
    if (busy) return;
    busy = true;
    const req = await requests.submit("artist", mbid, name, past);
    // A refusal is told by a toast, which the open dialog would cover.
    if (req) ondone(req, past);
    onclose();
  }
</script>

<Modal title={pending ? m.req_monitor_request() : m.req_monitor()} subtitle={name} width={480} {onclose}>
  <p>{m.req_monitor_dialog_new()}</p>
  <div class="option">
    <div class="text">
      <span class="label" id="monitor-past-label">{m.req_monitor_past()}</span>
      <span class="muted hint">{m.req_monitor_past_hint()}</span>
      {#if missing}
        <span class="hint num">{missing === 1 ? m.req_monitor_past_missing_one() : m.req_monitor_past_missing_other({ count: String(missing) })}</span>
      {/if}
    </div>
    <Switch checked={past} labelledby="monitor-past-label" disabled={busy} onchange={(on) => (past = on)} />
  </div>
  {#if quota && past}
    <p class="info" role="status">{m.req_monitor_past_approval()}</p>
  {/if}
  {#snippet footer()}
    <button type="button" class="btn btn-secondary" onclick={onclose}>{m.cancel()}</button>
    <button type="button" class="btn btn-primary" disabled={busy} onclick={confirm}>
      {pending ? m.req_monitor_dialog_request() : m.req_monitor_dialog_confirm()}
    </button>
  {/snippet}
</Modal>

<style>
  p {
    margin: 0;
  }
  .option {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 16px;
  }
  .text {
    display: flex;
    flex-direction: column;
    gap: 4px;
    min-width: 0;
  }
  .label {
    font-weight: 600;
  }
  .hint {
    font-size: 14px;
  }
  .info {
    background: var(--fj-tint);
    padding: 12px 16px;
    border-radius: 14px;
    font-size: 14px;
  }
</style>
