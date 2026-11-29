<script lang="ts">
  /*
  图片预览器（只读）：SVG 保持矢量缩放、GIF/动图保持动画，不改写文件。
  适合不适合画板编辑的格式；PNG/JPG 等仍走画板。
  */

  import type { ResTab } from '../registry'
  import { store } from '../../../lib/store.svelte'

  let { tab }: { tab: ResTab; active?: boolean } = $props()

  let fit = $state(true)
  const src = $derived(
    '/api/workspace/file?path=' + encodeURIComponent(tab.path ?? '') + (tab.rev ? `&v=${tab.rev}` : ''),
  )

  function insertToChat() {
    if (!tab.path) return
    store.pendingFileRef = { path: tab.path, items: [] }
    store.jumpView = 'chat'
  }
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
  <button type="button" class="addbtn" onclick={insertToChat} title="把文件作为引用插入对话输入框">
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
      <path d="M12 5v14M5 12h14" />
    </svg>
    插入对话
  </button>
</div>

<style>
  .viewer {
    position: relative;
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
  .addbtn {
    position: absolute;
    top: 8px;
    right: 8px;
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 4px 10px;
    border: 1px solid var(--line);
    border-radius: 8px;
    background: var(--bg);
    color: var(--muted);
    font-size: var(--font-size-small);
    cursor: pointer;
    box-shadow: var(--shadow-1);
  }
  .addbtn:hover {
    background: var(--hover-bg);
    color: var(--fg);
  }
  .addbtn svg {
    width: 12px;
    height: 12px;
  }
</style>
