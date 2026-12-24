<!-- A card that is still loading, as high as PlaylistCard. -->
<div class="sk" aria-hidden="true">
  <span class="cover"></span>
  <span class="text">
    <span class="line title">&nbsp;</span>
    <span class="line sub">&nbsp;</span>
  </span>
</div>

<style>
  .sk {
    display: flex;
    flex-direction: column;
    gap: 10px;
    min-width: 0;
    padding: 10px 10px 14px;
    border-radius: 26px;
    background: var(--fj-surface);
    box-shadow: 0 0 0 1px var(--fj-line);
  }
  .cover {
    aspect-ratio: 1;
    border-radius: 18px;
    background: var(--fj-track);
  }
  .text {
    display: flex;
    flex-direction: column;
    gap: 2px;
    padding: 0 6px;
  }
  .line {
    border-radius: 8px;
    background: var(--fj-track);
  }
  .title {
    font-size: 17px;
    width: 80%;
  }
  .sub {
    font-size: 14px;
    width: 55%;
  }
</style>
