<script lang="ts">
  // Administration → Chromecast: the own Cast receiver for everyone on the server.
  import { api, ApiError } from "../../lib/api";
  import { cast } from "../../lib/cast.svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import { toast } from "../../lib/toast.svelte";
  import GuideWizard, { type Step } from "../ui/GuideWizard.svelte";

  // The own Cast receiver ID (admins), so devices show "Fjolka".
  let castAppId = $state("");
  let castAppBusy = $state(false);
  let castAppGuide = $state(false);
  const castAppSteps = $derived<Step[]>([
    { title: m.cast_a1_title(), text: m.cast_a1_text(), link: { href: "https://cast.google.com/publish", label: m.cast_a1_link() }, hint: m.cast_a1_hint() },
    { title: m.cast_a2_title(), items: [m.cast_a2_a(), m.cast_a2_b(), m.cast_a2_c(), m.cast_a2_d()] },
    { title: m.cast_a3_title(), items: [m.cast_a3_a(), m.cast_a3_b(), m.cast_a3_c()], hint: m.cast_a3_hint() },
    { title: m.cast_a4_title(), text: m.cast_a4_text(), hint: m.cast_a4_hint() },
  ]);
  $effect(() => {
    api
      .castConfig()
      .then((c) => (castAppId = c.appId))
      .catch(() => toast.show(m.load_error()));
  });
  async function saveCastApp(e: SubmitEvent) {
    e.preventDefault();
    castAppBusy = true;
    try {
      castAppId = (await api.setCastAppId(castAppId)).appId;
      cast.useReceiver(castAppId);
      toast.show(cast.connected ? m.cast_app_saved_later() : m.saved());
    } catch (err) {
      toast.show(err instanceof ApiError && err.status === 400 ? m.cast_app_invalid() : m.error_generic());
    }
    castAppBusy = false;
  }
</script>

<div class="form-cards">
  <section class="card">
    <h2>{m.cast_section()}</h2>
    <form onsubmit={saveCastApp}>
      <label>
        {m.cast_app_label()}
        <input type="text" bind:value={castAppId} placeholder={m.cast_app_placeholder()} autocomplete="off" autocapitalize="characters" spellcheck="false" />
        <small class="muted">{m.cast_app_hint()}</small>
      </label>
      <div class="row">
        <button type="submit" class="btn btn-primary" disabled={castAppBusy}>{m.save()}</button>
        <button type="button" class="btn btn-secondary" onclick={() => (castAppGuide = true)}>{m.cast_app_guide_open()}</button>
      </div>
    </form>
  </section>
</div>
{#if castAppGuide}
  <GuideWizard title={m.cast_app_guide_title()} steps={castAppSteps} onclose={() => (castAppGuide = false)} />
{/if}
