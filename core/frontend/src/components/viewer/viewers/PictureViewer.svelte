<script lang="ts">
  /*
  图片预览器（只读）：SVG 保持矢量缩放、GIF/动图保持动画，不改写文件。
  适合不适合画板编辑的格式；PNG/JPG 等仍走画板。
  */

  import type { ResTab } from '../registry'

  let { tab }: { tab: ResTab; active?: boolean } = $props()

  let fit = $state(true)
  const src = $derived(
    '/api/workspace/file?path=' + encodeURIComponent(tab.path ?? '') + (tab.rev ? `&v=${tab.rev}` : ''),
  )
</script>

<div class="viewer">
  <button
    type="button"
    class="stage"
    class:fit
    onclick={() => (fit = !fit)}
    title={fit ? '点击查看原始尺寸' : '点击适应窗口'}
  >
    <img {src} alt={tab.name} />
  </button>
</div>

<style>
  .viewer {
    display: flex;
    flex-direction: column;
    height: 100%;
    min-height: 0;
    border: 1px solid var(--line);
    border-radius: 12px;
    overflow: hidden;
    /* 棋盘底：透明 SVG/动图也能看清边界 */
    background-color: var(--bg-soft);
    background-image: repeating-conic-gradient(
      color-mix(in srgb, var(--fg) 3%, transparent) 0% 25%,
      transparent 0% 50%
    );
    background-size: 16px 16px;
  }
  .stage {
    flex: 1;
    min-height: 0;
    padding: 16px;
    border: none;
    background: transparent;
    overflow: auto;
    display: grid;
    place-items: center;
    cursor: zoom-in;
  }
  .stage:not(.fit) {
    cursor: zoom-out;
    place-items: start;
  }
  .stage img {
    display: block;
  }
  .stage.fit img {
    max-width: 100%;
    max-height: 100%;
    object-fit: contain;
  }
  .stage:not(.fit) img {
    max-width: none;
    max-height: none;
  }
</style>
