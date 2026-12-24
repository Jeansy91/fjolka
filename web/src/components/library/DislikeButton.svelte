<script lang="ts">
  import { m } from "../../lib/paraglide/messages.js";
  import type { Track } from "../../lib/api";
  import { likes } from "../../lib/likes.svelte";
  import { toggleDislike } from "../../lib/ratings";
  import Icon from "../ui/Icon.svelte";

  let { track, size = 18 }: { track: Track; size?: number } = $props();
  const disliked = $derived(likes.isDisliked(track));
</script>

<button
  type="button"
  class="dislike"
  class:disliked
  aria-pressed={disliked}
  aria-label={disliked ? m.undislike() : m.dislike()}
  title={disliked ? m.undislike() : m.dislike()}
  onclick={(e) => {
    e.stopPropagation();
    toggleDislike(track);
  }}
>
  <Icon name="thumbdown" {size} solid={disliked} />
</button>

<style>
  .dislike {
    width: 44px;
    height: 44px;
    border: 0;
    border-radius: 22px;
    background: transparent;
    color: var(--fj-muted);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
    padding: 0;
  }
  .dislike:hover,
  .dislike.disliked {
    color: var(--fj-text);
  }
</style>
