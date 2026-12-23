<script lang="ts">
  // Administration → Requests: the default rules for wishes.
  import { api, type RequestSettings } from "../../lib/api";
  import { m } from "../../lib/paraglide/messages.js";

  // Requests (admin)
  let reqSettings = $state<RequestSettings | null>(null);
  let reqQuota = $state("0");
  let reqMsg = $state("");
  let reqOnline = $state(true);
  $effect(() => {
    api.requestSettings().then((s) => {
      reqSettings = s;
      reqQuota = String(s.weeklyQuota);
    }).catch(() => {});
    api.requestsInfo().then((i) => (reqOnline = i.online)).catch(() => {});
  });
  async function setApproval(approval: "always" | "never") {
    if (reqSettings?.approval === approval) return;
    try {
      reqSettings = await api.setRequestSettings({ approval });
      reqMsg = m.saved();
    } catch {
      reqMsg = m.error_generic();
    }
  }
  async function saveQuota(e: SubmitEvent) {
    e.preventDefault();
    const n = Number(reqQuota);
    if (!Number.isInteger(n) || n < 0 || n > 1000) {
      reqMsg = m.error_generic();
      return;
    }
    try {
      reqSettings = await api.setRequestSettings({ weeklyQuota: n });
      reqQuota = String(reqSettings.weeklyQuota);
      reqMsg = m.saved();
    } catch {
      reqMsg = m.error_generic();
    }
  }
</script>

<div class="form-cards">
  <section class="card">
    <h2>{m.req_set_title()}</h2>
    {#if reqSettings}
      <fieldset>
        <legend>{m.req_set_approval()}</legend>
        <div class="options">
          {#each [["always", m.req_set_always(), m.req_set_always_hint()], ["never", m.req_set_never(), m.req_set_never_hint()]] as [value, label, hint] (value)}
            <label class="option" class:on={reqSettings.approval === value}>
              <input type="radio" name="approval" {value} checked={reqSettings.approval === value} onchange={() => setApproval(value as "always" | "never")} />
              <span><strong>{label}</strong><small class="muted">{hint}</small></span>
            </label>
          {/each}
        </div>
      </fieldset>
      <form onsubmit={saveQuota}>
        <label>
          <span>{m.req_set_quota()}</span>
          <input bind:value={reqQuota} type="number" inputmode="numeric" min="0" max="1000" step="1" />
          <small class="muted">{m.req_set_quota_hint()}</small>
        </label>
        <div class="row">
          <button type="submit" class="btn btn-secondary" disabled={reqQuota === String(reqSettings.weeklyQuota)}>{m.save()}</button>
          {#if reqMsg}<span class="muted" role="status">{reqMsg}</span>{/if}
        </div>
      </form>
      {#if !reqOnline}<p class="note">{m.req_set_offline()}</p>{/if}
    {/if}
  </section>
</div>
