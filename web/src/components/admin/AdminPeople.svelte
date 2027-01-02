<script lang="ts">
  // Administration → People: accounts, roles and their request rules.
  import { api, accountError, type RequestOverride, type RequestSettings, type Role, type User } from "../../lib/api";
  import { m } from "../../lib/paraglide/messages.js";
  import { prefs } from "../../lib/prefs.svelte";
  import { requests } from "../../lib/requests.svelte";
  import { session } from "../../lib/session.svelte";
  import Icon from "../ui/Icon.svelte";
  import Select from "../ui/Select.svelte";
  import UserAvatar from "../shell/UserAvatar.svelte";

  const dateFmt = $derived(new Intl.DateTimeFormat(prefs.locale, { dateStyle: "medium", timeStyle: "short" }));

  // People (admin)
  let users = $state<User[]>([]);
  let usersMsg = $state("");
  const loadUsers = () => api.users().then((u) => (users = u));
  // Per-person request rules; the server settings are the defaults.
  let overrides = $state<Record<number, RequestOverride>>({});
  let defaults = $state<RequestSettings | null>(null);
  async function loadOverrides() {
    try {
      const [list, def] = await Promise.all([api.requestOverrides(), api.requestSettings()]);
      overrides = Object.fromEntries(list.map((o) => [o.id, { approval: o.approval, weeklyQuota: o.weeklyQuota }]));
      defaults = def;
    } catch {
      /* acquisition is off on this server: no controls */
    }
  }
  $effect(() => {
    loadUsers();
    loadOverrides();
  });
  const ovr = (id: number): RequestOverride => overrides[id] ?? { approval: null, weeklyQuota: null };
  async function saveOverride(u: User, next: RequestOverride) {
    const before = overrides[u.id];
    overrides[u.id] = next;
    try {
      overrides[u.id] = await api.setRequestOverride(u.id, next);
      usersMsg = "";
    } catch {
      if (before) overrides[u.id] = before;
      else delete overrides[u.id];
      usersMsg = m.error_generic();
    }
  }
  function pickApproval(u: User, v: string) {
    saveOverride(u, { ...ovr(u.id), approval: v === "default" ? null : (v as "always" | "never") });
  }
  function pickQuota(u: User, v: string) {
    const n = v === "default" ? null : v === "unlimited" ? 0 : Math.max(defaults?.weeklyQuota ?? 0, 5);
    saveOverride(u, { ...ovr(u.id), weeklyQuota: n });
  }
  function typeQuota(u: User, e: Event) {
    const input = e.currentTarget as HTMLInputElement;
    const n = Number(input.value);
    if (!Number.isInteger(n) || n < 1 || n > 1000) {
      input.value = String(ovr(u.id).weeklyQuota ?? "");
      return;
    }
    if (n !== ovr(u.id).weeklyQuota) saveOverride(u, { ...ovr(u.id), weeklyQuota: n });
  }
  const quotaMode = (o: RequestOverride) => (o.weeklyQuota === null ? "default" : o.weeklyQuota === 0 ? "unlimited" : "number");
  const defaultApprovalText = (d: RequestSettings) => (d.approval === "always" ? m.user_req_yes() : m.user_req_no());
  const defaultQuotaText = (d: RequestSettings) => (d.weeklyQuota === 0 ? m.user_req_unlimited() : String(d.weeklyQuota));

  let adding = $state(false);
  let nu = $state({ username: "", displayName: "", password: "", role: "user" as Role });
  async function addUser(e: SubmitEvent) {
    e.preventDefault();
    try {
      await api.createUser(nu);
      nu = { username: "", displayName: "", password: "", role: "user" };
      usersMsg = "";
      adding = false;
      await loadUsers();
    } catch (err) {
      usersMsg = m[accountError(err)]();
    }
  }

  let menuFor = $state<number | null>(null);
  let confirmDelete = $state<number | null>(null);
  let resetFor = $state<number | null>(null);
  let resetPassword = $state("");

  async function setRole(u: User, role: Role) {
    menuFor = null;
    try {
      await api.updateUser(u.id, { role });
      usersMsg = "";
      await loadUsers();
    } catch (err) {
      usersMsg = m[accountError(err)]();
    }
  }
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
  async function doReset(e: SubmitEvent, u: User) {
    e.preventDefault();
    try {
      await api.updateUser(u.id, { password: resetPassword });
      resetFor = null;
      resetPassword = "";
      // A new password alone doesn't lock out somebody who added a second factor or passkey.
      usersMsg = [m.saved(), m.app_passwords_revoked(), ...(hasSecurity(u) ? [m.sec_password_keeps()] : [])].join(" ");
    } catch (err) {
      usersMsg = m[accountError(err)]();
    }
  }

  // For someone who lost their phone or passkeys.
  let confirmReset = $state<number | null>(null);
  const hasSecurity = (u: User) => !!u.twoFactor || (u.passkeys ?? 0) > 0;
  async function resetSecurity(u: User) {
    try {
      await api.resetLoginSecurity(u.id);
      confirmReset = null;
      usersMsg = m.sec_reset_done();
      await loadUsers();
    } catch (err) {
      usersMsg = m[accountError(err)]();
    }
  }

  function closeMenu(e: FocusEvent) {
    const next = e.relatedTarget as Node | null;
    if (!next || !(e.currentTarget as HTMLElement).contains(next)) menuFor = null;
  }
</script>

<div class="form-cards">
  <section class="card">
    <div class="head">
      <div>
        <h2>{m.users_section()}</h2>
        <p class="muted">{m.users_hint()}</p>
      </div>
      {#if !adding}
        <button type="button" class="btn btn-primary" onclick={() => (adding = true)}><Icon name="plus" />{m.add_user()}</button>
      {/if}
    </div>
    {#if usersMsg}<p class="note" role="status">{usersMsg}</p>{/if}

    {#if adding}
      <form class="add" onsubmit={addUser}>
        <div class="fields">
          <label><span>{m.username()}</span><input bind:value={nu.username} autocapitalize="none" spellcheck="false" required maxlength="64" autocomplete="off" /></label>
          <label><span>{m.display_name()}</span><input bind:value={nu.displayName} maxlength="64" autocomplete="off" /></label>
          <label><span>{m.password()}</span><input type="password" bind:value={nu.password} minlength="8" required autocomplete="new-password" /></label>
          <label>
            <span>{m.role()}</span>
            <Select
              bind:value={nu.role}
              label={m.role()}
              options={[
                { value: "user", label: m.role_user() },
                { value: "admin", label: m.role_admin() },
              ]}
            />
          </label>
        </div>
        <div class="row">
          <button type="submit" class="btn btn-primary">{m.add_user()}</button>
          <button type="button" class="btn btn-quiet" onclick={() => (adding = false)}>{m.cancel()}</button>
        </div>
      </form>
    {/if}

    <ul class="users">
      {#each users as u (u.id)}
        <li>
          <UserAvatar user={u} />
          <span class="who">
            <strong>
              {u.displayName}{u.id === session.user?.id ? ` (${m.you()})` : ""}
              {#if u.role === "admin"}<span class="badge">{m.admin_badge()}</span>{/if}
            </strong>
            {#if u.id !== session.user?.id && hasSecurity(u)}
              <span class="security">
                {#if u.twoFactor}<span class="tag">{m.sec_badge_2fa()}</span>{/if}
                {#if u.passkeys}<span class="tag">{u.passkeys === 1 ? m.sec_badge_passkey_one() : m.sec_badge_passkeys({ count: String(u.passkeys) })}</span>{/if}
              </span>
            {/if}
            <span class="muted small">
              {u.username} · {u.lastLoginAt ? m.last_login({ date: dateFmt.format(new Date(u.lastLoginAt)) }) : m.never_logged_in()}
            </span>
          </span>
          <!-- svelte-ignore a11y_no_static_element_interactions (focus tracking only) -->
          <div class="more" onfocusout={closeMenu} onkeydown={(e) => e.key === "Escape" && (menuFor = null)}>
            <button
              type="button"
              class="icon-btn quiet"
              aria-label={m.more_actions({ name: u.displayName })}
              aria-haspopup="menu"
              aria-expanded={menuFor === u.id}
              onclick={() => (menuFor = menuFor === u.id ? null : u.id)}
            >
              <Icon name="dots" />
            </button>
            {#if menuFor === u.id}
              <div class="menu card" role="menu">
                {#if u.role === "admin"}
                  <button role="menuitem" type="button" onclick={() => setRole(u, "user")}>{m.make_member()}</button>
                {:else}
                  <button role="menuitem" type="button" onclick={() => setRole(u, "admin")}>{m.make_admin()}</button>
                {/if}
                {#if u.id !== session.user?.id}
                  <button role="menuitem" type="button" onclick={() => ((resetFor = u.id), (resetPassword = ""), (menuFor = null))}>{m.reset_password()}</button>
                  {#if hasSecurity(u)}
                    <button role="menuitem" type="button" onclick={() => ((confirmReset = u.id), (menuFor = null))}>{m.sec_reset()}</button>
                  {/if}
                  <button role="menuitem" type="button" onclick={() => ((confirmDelete = u.id), (menuFor = null))}>{m.delete_user()}</button>
                {/if}
              </div>
            {/if}
          </div>
          {#if defaults && requests.usable}
            <div class="rules">
              {#if u.role === "admin"}
                <p class="muted small">{m.user_req_admin()}</p>
              {:else}
                {@const o = ovr(u.id)}
                <label>
                  <span class="small">{m.user_req_approval()}</span>
                  <Select
                    value={o.approval ?? "default"}
                    onchange={(v) => pickApproval(u, v)}
                    label={m.user_req_approval()}
                    options={[
                      { value: "default", label: m.user_req_default({ value: defaultApprovalText(defaults) }) },
                      { value: "always", label: m.user_req_yes() },
                      { value: "never", label: m.user_req_no() },
                    ]}
                  />
                </label>
                <label>
                  <span class="small">{m.user_req_quota()}</span>
                  <span class="pair">
                    <Select
                      value={quotaMode(o)}
                      onchange={(v) => pickQuota(u, v)}
                      label={m.user_req_quota()}
                      options={[
                        { value: "default", label: m.user_req_default({ value: defaultQuotaText(defaults) }) },
                        { value: "unlimited", label: m.user_req_unlimited() },
                        { value: "number", label: m.user_req_number() },
                      ]}
                    />
                    {#if o.weeklyQuota !== null && o.weeklyQuota > 0}
                      <input type="number" inputmode="numeric" min="1" max="1000" step="1" value={o.weeklyQuota} aria-label={m.user_req_quota()} onchange={(e) => typeQuota(u, e)} />
                      <span class="muted small">{m.user_req_per_week()}</span>
                    {/if}
                  </span>
                </label>
              {/if}
            </div>
          {/if}
          {#if confirmDelete === u.id}
            <div class="inline">
              <p class="small">{m.delete_user_confirm({ name: u.displayName })}</p>
              <div class="row">
                <button type="button" class="btn btn-primary" onclick={() => remove(u)}>{m.delete_user()}</button>
                <button type="button" class="btn btn-quiet" onclick={() => (confirmDelete = null)}>{m.cancel()}</button>
              </div>
            </div>
          {/if}
          {#if confirmReset === u.id}
            <div class="inline">
              <p class="small">{m.sec_reset_confirm({ name: u.displayName })}</p>
              <div class="row">
                <button type="button" class="btn btn-primary" onclick={() => resetSecurity(u)}>{m.sec_reset_submit()}</button>
                <button type="button" class="btn btn-quiet" onclick={() => (confirmReset = null)}>{m.cancel()}</button>
              </div>
            </div>
          {/if}
          {#if resetFor === u.id}
            <form class="inline" onsubmit={(e) => doReset(e, u)}>
              <label>
                <span>{m.new_password_for({ name: u.displayName })}</span>
                <input type="password" bind:value={resetPassword} autocomplete="new-password" minlength="8" required />
              </label>
              <div class="row">
                <button type="submit" class="btn btn-primary">{m.save()}</button>
                <button type="button" class="btn btn-quiet" onclick={() => (resetFor = null)}>{m.cancel()}</button>
              </div>
            </form>
          {/if}
        </li>
      {/each}
    </ul>
  </section>
</div>

<style>
  .head {
    display: flex;
    justify-content: space-between;
    align-items: flex-start;
    gap: 16px;
  }
  .head p {
    margin-top: 4px;
  }
  .add {
    background: var(--fj-bg);
    border-radius: 18px;
    padding: 20px;
  }
  .fields {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 14px;
  }
  .add input,
  .add :global(.fj-select-trigger) {
    background: var(--fj-surface);
  }
  .users {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .users li {
    display: grid;
    grid-template-columns: 44px minmax(0, 1fr) auto;
    align-items: center;
    gap: 14px;
    padding: 12px 0;
    border-top: 1px solid var(--fj-line);
  }
  .who {
    overflow-wrap: anywhere;
  }
  .badge {
    background: var(--fj-block);
    color: var(--fj-on-block);
    font-size: 12px;
    font-weight: 700;
    padding: 2px 10px;
    border-radius: 10px;
    flex-shrink: 0;
    overflow-wrap: normal;
    white-space: nowrap;
  }
  .security {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    margin-top: 4px;
  }
  .tag {
    background: var(--fj-tint);
    font-size: 12px;
    font-weight: 600;
    padding: 2px 10px;
    border-radius: 10px;
    white-space: nowrap;
  }
  .more {
    position: relative;
  }
  .quiet {
    box-shadow: none;
    background: transparent;
  }
  .quiet:hover {
    background: var(--fj-bg);
  }
  .menu {
    position: absolute;
    right: 0;
    top: 48px;
    min-width: 210px;
    padding: 6px;
    display: flex;
    flex-direction: column;
    z-index: 10;
  }
  .menu button {
    min-height: 44px;
    flex-shrink: 0;
    padding: 6px 12px;
    border: 0;
    border-radius: 12px;
    background: transparent;
    text-align: left;
    font-size: 15px;
  }
  .menu button:hover,
  .menu button:focus-visible {
    background: var(--fj-tint);
  }
  .rules {
    grid-column: 2 / -1;
    display: flex;
    flex-wrap: wrap;
    gap: 10px 16px;
  }
  .rules label {
    display: flex;
    flex-direction: column;
    gap: 4px;
    min-width: 0;
    flex: 1 1 200px;
  }
  .rules :global(.fj-select-trigger),
  .rules input {
    height: 44px;
    min-width: 0;
  }
  .rules .pair {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .rules .pair :global(.fj-select) {
    flex: 1 1 0;
  }
  .rules .pair input {
    flex: 0 0 84px;
    width: 84px;
  }
  @media (max-width: 720px) {
    .fields {
      grid-template-columns: 1fr;
    }
    .head {
      flex-direction: column;
    }
  }
</style>
