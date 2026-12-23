<script lang="ts">
  // A person's profile picture, or their initial on a flat tint.
  import { avatarUrl } from "../../lib/api";

  let {
    user,
    size = 44,
  }: {
    user: { id: number; username: string; displayName: string; avatarRev: number };
    /** Edge length in px. */
    size?: number;
  } = $props();

  const initial = $derived((user.displayName || user.username).charAt(0).toUpperCase());
  const url = $derived(user.avatarRev > 0 ? avatarUrl(user) : "");
  // The picture that did not load; a new one is tried again.
  let failed = $state("");
</script>

<span class="avatar" style:--size="{size}px" style:font-size={size > 44 ? `${size * 0.375}px` : undefined} aria-hidden="true">
  {#if url && url !== failed}
    <img src={url} alt="" onerror={() => (failed = url)} />
  {:else}
    {initial}
  {/if}
</span>

<style>
  .avatar {
    width: var(--size);
    height: var(--size);
    border-radius: 50%;
    overflow: hidden;
    background: var(--fj-alt-tint);
    display: flex;
    align-items: center;
    justify-content: center;
    font-weight: 700;
    flex-shrink: 0;
  }
  img {
    width: 100%;
    height: 100%;
    object-fit: cover;
  }
</style>
