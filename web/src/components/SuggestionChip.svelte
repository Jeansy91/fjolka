<script lang="ts">
  import { m } from "../lib/paraglide/messages.js";
  import Icon from "./Icon.svelte";

  // Marks a song that is a suggestion between the songs of a playlist and not part of it.
</script>

<span class="chip"><Icon name="sparkle" size={12} />{m.playlist_suggestion()}</span>

<style>
  .chip {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    flex-shrink: 0;
    height: 20px;
    padding: 0 8px 0 6px;
    border-radius: 10px;
    background: var(--fj-alt-tint);
    color: var(--fj-text);
    font-size: 12px;
    font-weight: 600;
    line-height: 1;
    white-space: nowrap;
  }
</style>
