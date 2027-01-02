<script lang="ts">
  // Two-factor sign-in and passkeys: both come from one request, and adding a passkey needs to know
  // whether a code is due.
  import { onMount } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import { api, type LoginSecurity } from "../../lib/api";
  import PasskeysCard from "./PasskeysCard.svelte";
  import TwoFactorCard from "./TwoFactorCard.svelte";

  // How many passkeys the person has, for the password form above these cards.
  let { passkeyCount = $bindable(0) }: { passkeyCount?: number } = $props();

  let security = $state<LoginSecurity | null>(null);
  let failed = $state(false);

  async function load() {
    try {
      security = await api.loginSecurity();
      passkeyCount = security.passkeys.length;
      failed = false;
    } catch {
      failed = true;
    }
  }
  onMount(() => {
    load();
  });
</script>

{#if security}
  <TwoFactorCard twoFactor={security.twoFactor} reload={load} />
  <PasskeysCard {security} reload={load} />
{:else if failed}
  <section class="card">
    <p class="muted">{m.error_generic()}</p>
  </section>
{/if}
