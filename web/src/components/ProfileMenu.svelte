<script lang="ts">
  import { m } from "../lib/paraglide/messages.js";
  import { devices } from "../lib/devices.svelte";
  import { player } from "../lib/player.svelte";
  import { session } from "../lib/session.svelte";

  let open = $state(false);
  const user = $derived(session.user);
  const initial = $derived((user?.displayName || user?.username || "?").charAt(0).toUpperCase());

  async function logout() {
    open = false;
    // First the devices (they need the session and what plays), then stop.
    const left = devices.signOut();
    player.signOut();
    await left;
    await session.logout();
  }

  function onFocusOut(e: FocusEvent) {
    const next = e.relatedTarget as Node | null;
    if (!next || !(e.currentTarget as HTMLElement).contains(next)) open = false;
  }
</script>

<!-- svelte-ignore a11y_no_static_element_interactions (focus tracking only; controls inside are real buttons and links) -->
<div class="profile" onfocusout={onFocusOut} onkeydown={(e) => e.key === "Escape" && (open = false)}>
  <button
    type="button"
    class="icon-btn avatar"
    aria-label={m.profile()}
    aria-haspopup="menu"
    aria-expanded={open}
    title={user?.displayName}
    onclick={() => (open = !open)}>{initial}</button
  >
  {#if open && user}
    <div class="menu card" role="menu">
      <div class="who">
        <strong>{user.displayName}</strong>
        <span class="muted">{user.username} · {user.role === "admin" ? m.role_admin() : m.role_user()}</span>
      </div>
      <a role="menuitem" href="/settings" onclick={() => (open = false)}>{m.settings()}</a>
      <button role="menuitem" type="button" onclick={logout}>{m.logout()}</button>
    </div>
  {/if}
</div>

<style>
  .profile {
    position: relative;
  }
  .avatar {
    background: var(--fj-alt-tint);
    box-shadow: none;
    font-weight: 700;
  }
  .menu {
    position: absolute;
    right: 0;
    top: 52px;
    min-width: 220px;
    padding: 8px;
    display: flex;
    flex-direction: column;
    z-index: 30;
  }
  .who {
    display: flex;
    flex-direction: column;
    padding: 8px 12px 12px;
    border-bottom: 1px solid var(--fj-line);
    margin-bottom: 6px;
    font-size: 15px;
  }
  .who .muted {
    font-size: 13px;
  }
  a,
  button {
    display: flex;
    align-items: center;
    height: 44px;
    padding: 0 12px;
    border: 0;
    border-radius: 12px;
    background: transparent;
    font-size: 15px;
    text-align: left;
  }
  a:hover,
  button:hover,
  a:focus-visible,
  button:focus-visible {
    background: var(--fj-tint);
  }
</style>
