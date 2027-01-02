<script lang="ts">
  // A wish that waits for approval: admins decide, members can withdraw theirs.
  import { m } from "../../lib/paraglide/messages.js";
  import { api, type AcqRequest } from "../../lib/api";
  import { ago } from "../../lib/format";
  import { prefs } from "../../lib/prefs.svelte";
  import type { Board } from "./board.svelte";
  import RequestThumb from "./RequestThumb.svelte";

  let { board, request: r, online }: { board: Board; request: AcqRequest; online: boolean } = $props();

  let rejecting = $state(false);
  let reason = $state("");
  const approve = () => board.guarded(() => api.approveRequest(r.id));
  async function reject() {
    await board.guarded(() => api.rejectRequest(r.id, reason.trim()));
    rejecting = false;
  }
  const meta = $derived(
    [
      r.kind === "album" ? r.artist : m.req_monitor(),
      board.admin ? m.req_by({ name: r.user.name }) : "",
      ago(r.createdAt, prefs.locale),
      r.past ? m.req_with_past() : "",
    ]
      .filter(Boolean)
      .join(" · "),
  );
</script>

<li class="row">
  <RequestThumb request={r} {online} />
  <div class="main">
    <span class="title">{r.title}</span>
    <span class="meta" class:wrap={r.past}>{meta}</span>
    {#if rejecting}
      <form
        class="reason"
        onsubmit={(e) => {
          e.preventDefault();
          reject();
        }}
      >
        <label class="visually-hidden" for={`reason-${r.id}`}>{m.req_reject_reason()}</label>
        <input id={`reason-${r.id}`} bind:value={reason} placeholder={m.req_reject_reason()} maxlength="500" />
        <button type="submit" class="btn btn-secondary">{m.req_reject_confirm()}</button>
        <button type="button" class="btn btn-quiet" onclick={() => (rejecting = false)}>{m.cancel()}</button>
      </form>
    {/if}
  </div>
  {#if !rejecting}
    <div class="side">
      {#if board.admin}
        <button type="button" class="btn btn-primary" onclick={approve}>{m.req_approve()}</button>
        <button
          type="button"
          class="btn btn-quiet"
          onclick={() => {
            rejecting = true;
            reason = "";
          }}>{m.req_reject()}</button
        >
      {:else}
        <button type="button" class="btn btn-quiet" onclick={() => board.guarded(() => api.removeRequest(r.id))}>{m.req_cancel()}</button>
      {/if}
    </div>
  {/if}
</li>
