<script lang="ts">
  // The passkeys card of the security settings. Where passkeys can't work it says why; the ones that
  // exist are listed and can be removed everywhere.
  import { tick } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import { getLocale } from "../../lib/paraglide/runtime.js";
  import { api, accountError, ApiError, type LoginSecurity, type Passkey } from "../../lib/api";
  import { currentPasskeySupport } from "../../lib/passkeys";
  import { prefs } from "../../lib/prefs.svelte";
  import { toast } from "../../lib/toast.svelte";
  import GuideWizard, { type Step } from "../ui/GuideWizard.svelte";
  import Icon from "../ui/Icon.svelte";
  import AddPasskeyDialog from "./AddPasskeyDialog.svelte";

  let { security, reload }: { security: LoginSecurity; reload: () => Promise<void> } = $props();

  const support = currentPasskeySupport();
  const dateFmt = $derived(new Intl.DateTimeFormat(prefs.locale, { dateStyle: "medium", timeStyle: "short" }));
  const list = $derived(security.passkeys);
  const full = $derived(list.length >= security.maxPasskeys);

  let adding = $state(false);
  let guide = $state<"setup" | "how" | null>(null);
  let renaming = $state<number | null>(null);
  let newName = $state("");
  let confirmRemove = $state<number | null>(null);
  let error = $state("");
  let heading = $state<HTMLElement>();

  // The documentation site (website/): English at the root, German under /de/.
  const proxyDocs = $derived(`https://jeansy91.github.io/fjolka/${getLocale() === "de" ? "de/" : ""}admin/reverse-proxy/`);
  const setupSteps = $derived<Step[]>([
    { title: m.pk_g1_title(), text: m.pk_g1_text() },
    { title: m.pk_g2_title(), text: m.pk_g2_text(), link: { href: proxyDocs, label: m.pk_g2_link() } },
    { title: m.pk_g3_title(), text: m.pk_g3_text() },
    { title: m.pk_g4_title(), text: m.pk_g4_text() },
  ]);
  const howSteps = $derived<Step[]>([
    { title: m.pk_how1_title(), text: m.pk_how1_text() },
    { title: m.pk_how2_title(), text: m.pk_how2_text() },
    { title: m.pk_how3_title(), text: m.pk_how3_text() },
    { title: m.pk_how4_title(), text: m.pk_how4_text() },
  ]);

  async function rename(e: SubmitEvent, p: Passkey) {
    e.preventDefault();
    try {
      await api.renamePasskey(p.id, newName.trim());
      renaming = null;
      error = "";
      await reload();
    } catch (err) {
      error = err instanceof ApiError && err.code === "invalid_name" ? m.pk_name_invalid() : m[accountError(err)]();
    }
  }

  async function remove(p: Passkey) {
    try {
      await api.deletePasskey(p.id);
      confirmRemove = null;
      error = "";
      await reload();
      await tick();
      heading?.focus();
    } catch (err) {
      error = m[accountError(err)]();
    }
  }

  const focus = (el: HTMLElement) => el.focus();
</script>

<section class="card">
  <h2 bind:this={heading} tabindex="-1"><Icon name="lock" size={20} /> {m.pk_title()}</h2>
  <p>{m.pk_intro()}</p>
  {#if !security.twoFactor.enabled}<p class="muted small">{m.pk_hint_2fa()}</p>{/if}

  {#if list.length}
    <ul>
      {#each list as p (p.id)}
        <li>
          {#if renaming === p.id}
            <form class="rename" onsubmit={(e) => rename(e, p)}>
              <input bind:value={newName} maxlength="64" required autocomplete="off" aria-label={m.pk_name()} {@attach focus} />
              <div class="row">
                <button type="submit" class="btn btn-primary" disabled={!newName.trim()}>{m.save()}</button>
                <button type="button" class="btn btn-quiet" onclick={() => (renaming = null)}>{m.cancel()}</button>
              </div>
            </form>
          {:else}
            <span class="who">
              <strong>{p.name}</strong>
              <span class="muted small">
                {m.apps_created({ date: dateFmt.format(new Date(p.createdAt)) })} · {p.lastUsedAt ? m.apps_last_used({ date: dateFmt.format(new Date(p.lastUsedAt)) }) : m.apps_never_used()}
              </span>
              {#if !p.here}<span class="small">{m.pk_only_at({ address: p.origin })}</span>{/if}
            </span>
            {#if confirmRemove === p.id}
              <div class="confirm">
                <p class="small">{m.pk_remove_confirm({ name: p.name })}</p>
                <div class="row">
                  <button type="button" class="btn btn-primary" onclick={() => remove(p)}>{m.pk_remove()}</button>
                  <button type="button" class="btn btn-quiet" onclick={() => (confirmRemove = null)}>{m.cancel()}</button>
                </div>
              </div>
            {:else}
              <div class="actions">
                <button type="button" class="btn btn-quiet" aria-label={`${m.pk_rename()}: ${p.name}`} onclick={() => ((renaming = p.id), (newName = p.name), (confirmRemove = null))}>{m.pk_rename()}</button>
                <button type="button" class="btn btn-quiet" aria-label={`${m.pk_remove()}: ${p.name}`} onclick={() => (confirmRemove = p.id)}>{m.pk_remove()}</button>
              </div>
            {/if}
          {/if}
        </li>
      {/each}
    </ul>
  {:else if support === "ok"}
    <p class="muted">{m.pk_empty()}</p>
  {/if}
  {#if error}<p class="note" role="alert">{error}</p>{/if}

  {#if support === "ok"}
    <div class="row main">
      <button type="button" class="btn btn-primary" disabled={full} onclick={() => (adding = true)}><Icon name="plus" />{m.pk_add()}</button>
      <button type="button" class="btn btn-quiet" onclick={() => (guide = "how")}><Icon name="info" />{m.pk_how_open()}</button>
    </div>
    {#if full}<p class="muted small">{m.pk_limit({ max: String(security.maxPasskeys) })}</p>{/if}
  {:else}
    <p class="note">{support === "android_app" ? m.pk_in_app() : support === "unsupported" ? m.pk_old_browser() : m.pk_need_https()}</p>
    {#if support === "insecure" || support === "ip_address"}
      <div class="row">
        <button type="button" class="btn btn-secondary" onclick={() => (guide = "setup")}>{m.pk_guide_open()}</button>
      </div>
    {/if}
  {/if}
</section>

{#if adding}
  <AddPasskeyDialog
    needsCode={security.twoFactor.enabled}
    onclose={() => (adding = false)}
    onunsure={reload}
    onadded={() => {
      toast.show(m.pk_added());
      reload();
    }}
  />
{/if}
{#if guide}
  <GuideWizard title={guide === "setup" ? m.pk_guide_title() : m.pk_how_open()} steps={guide === "setup" ? setupSteps : howSteps} onclose={() => (guide = null)} />
{/if}

<style>
  p {
    line-height: 1.45;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  li {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 8px 14px;
    padding: 12px 0;
    border-top: 1px solid var(--fj-line);
  }
  .who {
    flex: 1 1 240px;
    overflow-wrap: anywhere;
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    /* The quiet buttons have no fill: their text lines up with the list. */
    margin-right: -12px;
  }
  .actions .btn {
    padding: 0 12px;
  }
  .confirm {
    flex: 1 1 100%;
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .rename {
    flex: 1 1 100%;
  }
  .rename .row {
    margin-top: -6px;
  }
  @media (max-width: 480px) {
    .row.main {
      flex-direction: column;
      align-items: stretch;
    }
  }
  @media (max-width: 720px) {
    .actions {
      margin: 0 0 0 -12px;
    }
  }
</style>
