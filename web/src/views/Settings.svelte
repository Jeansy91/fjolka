<script lang="ts">
  import { m } from "../lib/paraglide/messages.js";
  import { api, accountError, ApiError, type Role, type ScanStatus, type User } from "../lib/api";
  import { prefs } from "../lib/prefs.svelte";
  import { session } from "../lib/session.svelte";

  // Profile
  let displayName = $state(session.user?.displayName ?? "");
  let profileMsg = $state("");
  async function saveProfile(e: SubmitEvent) {
    e.preventDefault();
    try {
      session.user = await api.updateMe(displayName);
      profileMsg = m.saved();
    } catch (err) {
      profileMsg = m[accountError(err)]();
    }
  }

  // Password
  let current = $state("");
  let next = $state("");
  let passwordMsg = $state("");
  async function savePassword(e: SubmitEvent) {
    e.preventDefault();
    try {
      await api.changePassword(current, next);
      current = next = "";
      passwordMsg = m.password_changed();
    } catch (err) {
      passwordMsg = err instanceof ApiError && err.status === 403 ? m.wrong_current_password() : m[accountError(err)]();
    }
  }

  // Library scan (admin)
  let scan = $state<ScanStatus | null>(null);
  $effect(() => {
    if (!session.isAdmin) return;
    let timer: ReturnType<typeof setTimeout>;
    let stopped = false;
    const poll = async () => {
      try {
        scan = await api.scanStatus();
      } catch {
        /* ignore */
      }
      if (!stopped) timer = setTimeout(poll, scan?.running ? 1000 : 10000);
    };
    poll();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  });
  async function startScan() {
    await api.startScan().catch(() => {});
    scan = await api.scanStatus();
  }

  // People (admin)
  let users = $state<User[]>([]);
  let usersMsg = $state("");
  const loadUsers = () => api.users().then((u) => (users = u));
  $effect(() => {
    if (session.isAdmin) loadUsers();
  });

  let nu = $state({ username: "", displayName: "", password: "", role: "user" as Role });
  async function addUser(e: SubmitEvent) {
    e.preventDefault();
    try {
      await api.createUser(nu);
      nu = { username: "", displayName: "", password: "", role: "user" };
      usersMsg = "";
      await loadUsers();
    } catch (err) {
      usersMsg = m[accountError(err)]();
    }
  }

  async function setRole(u: User, role: Role) {
    try {
      await api.updateUser(u.id, { role });
      usersMsg = "";
      await loadUsers();
    } catch (err) {
      usersMsg = m[accountError(err)]();
    }
  }

  let confirmDelete = $state<number | null>(null);
  async function remove(u: User) {
    try {
      await api.deleteUser(u.id);
      confirmDelete = null;
      usersMsg = "";
      await loadUsers();
    } catch (err) {
      usersMsg = m[accountError(err)]();
    }
  }

  let resetFor = $state<number | null>(null);
  let resetPassword = $state("");
  async function doReset(e: SubmitEvent, u: User) {
    e.preventDefault();
    try {
      await api.updateUser(u.id, { password: resetPassword });
      resetFor = null;
      resetPassword = "";
      usersMsg = m.saved();
    } catch (err) {
      usersMsg = m[accountError(err)]();
    }
  }

  const dateFmt = $derived(new Intl.DateTimeFormat(prefs.locale, { dateStyle: "medium", timeStyle: "short" }));
</script>

<div class="page">
  <h1 class="page-title">{m.settings()}</h1>

  <div class="grid">
    <section class="card">
      <h2 class="section-title">{m.profile_section()}</h2>
      <form onsubmit={saveProfile}>
        <label><span>{m.display_name()}</span><input bind:value={displayName} maxlength="64" autocomplete="name" /></label>
        <div class="row">
          <button type="submit" class="btn btn-primary">{m.save()}</button>
          {#if profileMsg}<span class="muted" role="status">{profileMsg}</span>{/if}
        </div>
      </form>
    </section>

    <section class="card">
      <h2 class="section-title">{m.change_password()}</h2>
      <form onsubmit={savePassword}>
        <label><span>{m.current_password()}</span><input type="password" bind:value={current} autocomplete="current-password" required /></label>
        <label>
          <span>{m.new_password()}</span>
          <input type="password" bind:value={next} autocomplete="new-password" minlength="8" required />
          <small class="muted">{m.password_hint()}</small>
        </label>
        <div class="row">
          <button type="submit" class="btn btn-primary">{m.save()}</button>
          {#if passwordMsg}<span class="muted" role="status">{passwordMsg}</span>{/if}
        </div>
      </form>
    </section>

    {#if session.isAdmin}
      <section class="card">
        <h2 class="section-title">{m.library_section()}</h2>
        <p class="muted">{m.scan_hint()}</p>
        {#if scan?.error}<p class="error">{scan.error}</p>{/if}
        <div class="row">
          <button type="button" class="btn btn-primary" disabled={scan?.running} onclick={startScan}>
            {scan?.running ? m.scan_running({ seen: String(scan.seen) }) : m.scan_now()}
          </button>
        </div>
      </section>

      <section class="card wide">
        <h2 class="section-title">{m.users_section()}</h2>
        <p class="muted">{m.users_hint()}</p>
        {#if usersMsg}<p class="status" role="status">{usersMsg}</p>{/if}
        <ul class="users">
          {#each users as u (u.id)}
            <li>
              <span class="avatar" aria-hidden="true">{(u.displayName || u.username).charAt(0).toUpperCase()}</span>
              <span class="who">
                <strong>{u.displayName}{u.id === session.user?.id ? ` (${m.you()})` : ""}</strong>
                <span class="muted small">
                  {u.username} · {u.role === "admin" ? m.role_admin() : m.role_user()} ·
                  {u.lastLoginAt ? m.last_login({ date: dateFmt.format(new Date(u.lastLoginAt)) }) : m.never_logged_in()}
                </span>
              </span>
              <span class="actions">
                {#if u.role === "admin"}
                  <button type="button" class="btn btn-ghost" onclick={() => setRole(u, "user")}>{m.make_member()}</button>
                {:else}
                  <button type="button" class="btn btn-ghost" onclick={() => setRole(u, "admin")}>{m.make_admin()}</button>
                {/if}
                {#if u.id !== session.user?.id}
                  <button type="button" class="btn btn-ghost" onclick={() => ((resetFor = resetFor === u.id ? null : u.id), (resetPassword = ""))}>{m.reset_password()}</button>
                  {#if confirmDelete === u.id}
                    <button type="button" class="btn btn-danger" onclick={() => remove(u)}>{m.delete_user()}</button>
                    <button type="button" class="btn btn-ghost" onclick={() => (confirmDelete = null)}>{m.cancel()}</button>
                  {:else}
                    <button type="button" class="btn btn-ghost" onclick={() => (confirmDelete = u.id)}>{m.delete_user()}</button>
                  {/if}
                {/if}
              </span>
              {#if confirmDelete === u.id}
                <p class="confirm small">{m.delete_user_confirm({ name: u.displayName })}</p>
              {/if}
              {#if resetFor === u.id}
                <form class="reset" onsubmit={(e) => doReset(e, u)}>
                  <label>
                    <span>{m.new_password_for({ name: u.displayName })}</span>
                    <input type="password" bind:value={resetPassword} autocomplete="new-password" minlength="8" required />
                  </label>
                  <button type="submit" class="btn btn-primary">{m.save()}</button>
                </form>
              {/if}
            </li>
          {/each}
        </ul>

        <form class="add" onsubmit={addUser}>
          <h3>{m.add_user()}</h3>
          <div class="fields">
            <label><span>{m.username()}</span><input bind:value={nu.username} autocapitalize="none" spellcheck="false" required maxlength="64" autocomplete="off" /></label>
            <label><span>{m.display_name()}</span><input bind:value={nu.displayName} maxlength="64" autocomplete="off" /></label>
            <label><span>{m.password()}</span><input type="password" bind:value={nu.password} minlength="8" required autocomplete="new-password" /></label>
            <label>
              <span>{m.role()}</span>
              <select bind:value={nu.role}>
                <option value="user">{m.role_user()}</option>
                <option value="admin">{m.role_admin()}</option>
              </select>
            </label>
          </div>
          <div class="row"><button type="submit" class="btn btn-primary">{m.add_user()}</button></div>
        </form>
      </section>
    {/if}
  </div>
</div>

<style>
  .grid {
    margin-top: 24px;
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(320px, 1fr));
    gap: 24px;
    align-items: start;
  }
  .wide {
    grid-column: 1 / -1;
  }
  section {
    padding: 28px 32px;
    display: flex;
    flex-direction: column;
    gap: 14px;
  }
  p {
    margin: 0;
  }
  form {
    display: flex;
    flex-direction: column;
    gap: 14px;
  }
  label {
    display: flex;
    flex-direction: column;
    gap: 6px;
    font-weight: 600;
    font-size: 14px;
  }
  small,
  .small {
    font-weight: 400;
    font-size: 13px;
  }
  .row {
    display: flex;
    align-items: center;
    gap: 14px;
    flex-wrap: wrap;
  }
  .error,
  .status {
    background: var(--fj-tint);
    padding: 10px 14px;
    border-radius: 12px;
    font-size: 14px;
  }
  .users {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
  }
  .users li {
    display: grid;
    grid-template-columns: 44px minmax(0, 1fr) auto;
    align-items: center;
    gap: 14px;
    padding: 12px 0;
    border-bottom: 1px solid var(--fj-line);
  }
  .users li > .confirm,
  .users li > .reset {
    grid-column: 2 / -1;
  }
  .reset {
    flex-direction: row;
    align-items: flex-end;
  }
  .reset label {
    flex: 1;
  }
  .avatar {
    width: 44px;
    height: 44px;
    border-radius: 22px;
    background: var(--fj-alt-tint);
    display: flex;
    align-items: center;
    justify-content: center;
    font-weight: 700;
  }
  .who {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .actions {
    display: flex;
    gap: 4px;
    flex-wrap: wrap;
    justify-content: flex-end;
  }
  .btn-ghost {
    background: transparent;
    color: var(--fj-text);
    padding: 0 14px;
    font-weight: 500;
    font-size: 14px;
  }
  .btn-ghost:hover {
    background: var(--fj-bg);
  }
  .btn-danger {
    background: var(--fj-text);
    color: var(--fj-bg);
    padding: 0 14px;
    font-size: 14px;
  }
  .add {
    margin-top: 10px;
  }
  h3 {
    font-size: 16px;
    letter-spacing: -0.01em;
  }
  .fields {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
    gap: 14px;
  }
  @media (max-width: 720px) {
    section {
      padding: 22px 18px;
    }
    .users li {
      grid-template-columns: 44px minmax(0, 1fr);
    }
    .actions {
      grid-column: 1 / -1;
      justify-content: flex-start;
    }
  }
</style>
