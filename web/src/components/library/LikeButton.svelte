<script lang="ts">
  import { m } from "../../lib/paraglide/messages.js";
  import type { Track } from "../../lib/api";
  import { likes } from "../../lib/likes.svelte";
  import Icon from "../ui/Icon.svelte";

  let { track, size = 18 }: { track: Track; size?: number } = $props();
  const liked = $derived(likes.isLiked(track));
</script>

<button
  type="button"
  class="like"
  class:liked
  aria-pressed={liked}
  aria-label={liked ? m.unlike() : m.like()}
  title={liked ? m.unlike() : m.like()}
  onclick={(e) => {
    e.stopPropagation();
    likes.toggle(track);
  }}
>
  <Icon name="heart" {size} solid={liked} />
</button>

<style>
  .like {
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
  .like:hover {
    color: var(--fj-text);
  }
  .like.liked {
    color: var(--fj-text);
  }
</style>
