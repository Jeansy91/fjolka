<script lang="ts">
  // The two-factor card of the security settings.
  import { tick } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import type { LoginSecurity } from "../../lib/api";
  import { prefs } from "../../lib/prefs.svelte";
  import { toast } from "../../lib/toast.svelte";
  import Icon from "../ui/Icon.svelte";
  import TwoFactorConfirm from "./TwoFactorConfirm.svelte";
  import TwoFactorWizard from "./TwoFactorWizard.svelte";

  let { twoFactor, reload }: { twoFactor: LoginSecurity["twoFactor"]; reload: () => Promise<void> } = $props();

  const dateFmt = $derived(new Intl.DateTimeFormat(prefs.locale, { dateStyle: "medium" }));
  let wizard = $state(false);
  let action = $state<"codes" | "disable" | null>(null);
  let heading = $state<HTMLElement>();
  const left = $derived(twoFactor.recoveryCodesLeft);

  // The button that opened the dialog may be gone by now.
  async function close() {
    const disabled = action === "disable" && !twoFactor.enabled;
    wizard = false;
    action = null;
    if (disabled) toast.show(m.tfa_disabled());
    await tick();
    heading?.focus();
  }
</script>

<section class="card">
  <h2 bind:this={heading} tabindex="-1"><Icon name="shield" size={20} /> {m.two_factor_title()}</h2>
  {#if twoFactor.enabled}
    <div class="state">
      <p class="on">
        <Icon name="check" size={20} />
        <span>{twoFactor.enabledAt ? m.tfa_on_since({ date: dateFmt.format(new Date(twoFactor.enabledAt)) }) : m.tfa_on()}</span>
      </p>
      <p class="muted">{left === 1 ? m.tfa_codes_left_one() : m.tfa_codes_left({ count: String(left) })}</p>
    </div>
    {#if left <= 3}<p class="note">{left === 0 ? m.tfa_codes_none() : m.tfa_codes_low()}</p>{/if}
    <div class="row main">
      <button type="button" class="btn btn-secondary" onclick={() => (action = "codes")}>{m.tfa_new_codes()}</button>
      <button type="button" class="btn btn-quiet" onclick={() => (action = "disable")}>{m.tfa_disable()}</button>
    </div>
    <p class="muted small">{m.tfa_apps_note()}</p>
  {:else}
    <p>{m.tfa_intro()}</p>
    <div class="row">
      <button type="button" class="btn btn-primary" onclick={() => (wizard = true)}>{m.tfa_setup()}</button>
    </div>
  {/if}
</section>

{#if wizard}
  <TwoFactorWizard onclose={close} onenabled={reload} />
{/if}
{#if action}
  <TwoFactorConfirm {action} onclose={close} onchanged={reload} />
{/if}

<style>
  p {
    line-height: 1.45;
  }
  .state {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .on {
    display: flex;
    align-items: center;
    gap: 10px;
    font-weight: 600;
    font-size: 17px;
  }
  @media (max-width: 480px) {
    .row.main {
      flex-direction: column;
      align-items: stretch;
    }
  }
</style>
