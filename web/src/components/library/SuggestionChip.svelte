<script lang="ts">
  import { m } from "../../lib/paraglide/messages.js";
  import Icon from "../ui/Icon.svelte";

  // Marks a song that is a suggestion between the songs of a playlist and not part of it.
</script>

<span class="chip" title={m.playlist_suggestion()}><Icon name="sparkle" size={12} /><span class="label">{m.playlist_suggestion()}</span></span>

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
  /* On narrow screens only the sparkle stays, so the title keeps its room. */
  @media (max-width: 720px) {
    .chip {
      width: 20px;
      padding: 0;
      justify-content: center;
    }
    .label {
      position: absolute;
      width: 1px;
      height: 1px;
      overflow: hidden;
      clip-path: inset(50%);
      white-space: nowrap;
    }
  }
</style>
