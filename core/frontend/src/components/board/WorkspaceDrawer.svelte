<script lang="ts">
  import { store, type DrawerTool } from '../../lib/store.svelte'
  import { filePane } from '../../lib/filePaneState'
  import { explorerUI, setExplorerOpen } from '../../lib/explorerState.svelte'
  import { paneTabs } from '../../lib/paneTabs.svelte'
  import TerminalTab from './TerminalTab.svelte'
  import ResourcePane from '../viewer/ResourcePane.svelte'
  import BrowserPane from './BrowserPane.svelte'

  /*
  工区抽屉：推挤式右布局列（非悬浮 overlay），终端/资源/浏览器互斥显隐且常驻挂载保活。
  宽度定死主列、抽屉吃剩余全部；展开动画走 width，过渡期内层恒宽以免内容重排、xterm 反复 fit。
  */
  let { visible = true }: { visible?: boolean } = $props()

  const open = $derived(store.termDrawerOpen && visible)
  const tool = $derived(store.drawerTool)
  const TITLES: Record<string, string> = {
    term: '共享终端',
    file: '资源',
    browser: '共享浏览器',
  }
  const title = $derived(TITLES[tool] ?? TITLES.term)

  /* Escape 收抽屉（焦点在输入框/标注浮条时忽略——它们的 Esc 归自己） */
  function onKey(e: KeyboardEvent) {
    if (e.key !== 'Escape' || !open) return
    const el = document.activeElement
    if (el && (el.tagName === 'INPUT' || el.tagName === 'TEXTAREA')) return
    store.closeTermDrawer()
  }

  /* 拖拽脱离：拖出抽屉松手即在落点新建普通窗口（Windows 上临时窗口态会白屏，全程只用默认状态） */
  const ENTER = 8 // 越出抽屉边缘多少像素算进入脱离
  const EXIT = 16 // 拖回抽屉内多少像素算撤销（滞回，防边缘抖动）
  const SLOP = 6 // 小于此位移不判定（防误触）

  let drawerEl: HTMLElement | undefined = $state()
  let dragging = $state(false)
  let ghost = $state<{ x: number; y: number } | null>(null) // 脱离中的光标幽灵
  let drag: {
    pointerId: number
    originX: number
    originY: number
    startX: number
    startY: number
    rect: DOMRect
    tearing: boolean
  } | null = null

  /* 指针是否还在抽屉矩形内（margin 负 = 收缩，正 = 外扩） */
  function insideDrawer(sx: number, sy: number, margin: number): boolean {
    if (!drag) return true
    const { originX, originY, rect } = drag
    return (
      sx >= originX + rect.left - margin &&
      sx <= originX + rect.right + margin &&
      sy >= originY + rect.top - margin &&
      sy <= originY + rect.bottom + margin
    )
  }

  function beginDrag(e: PointerEvent) {
    if (!open || !drawerEl || drag) return
    const el = e.target as HTMLElement
    if (el.closest('button, input, textarea, [contenteditable]')) return
    drag = {
      pointerId: e.pointerId,
      originX: e.screenX - e.clientX, // 窗口屏幕原点（判定用 screenX/Y）
      originY: e.screenY - e.clientY,
      startX: e.screenX,
      startY: e.screenY,
      rect: drawerEl.getBoundingClientRect(),
      tearing: false,
    }
    dragging = true
    drawerEl.setPointerCapture(e.pointerId)
    e.preventDefault()
  }

  function moveDrag(e: PointerEvent) {
    if (!drag || e.pointerId !== drag.pointerId) return
    if (!drag.tearing) {
      if (Math.hypot(e.screenX - drag.startX, e.screenY - drag.startY) < SLOP) return
      if (insideDrawer(e.screenX, e.screenY, ENTER)) return
      drag.tearing = true
    }
    if (insideDrawer(e.screenX, e.screenY, -EXIT)) {
      drag.tearing = false // 拖回抽屉内：撤销脱离
      ghost = null
      return
    }
    ghost = { x: e.clientX, y: e.clientY }
  }

  /* popOut 弹出为独立窗口（按钮点击与拖拽脱离同一条路）：给落点就按落点摆
     （拖拽），不给就默认居中（按钮）。资源页带 tab 状态快照，浏览器 view
     随上报自动接管，终端靠 WS 重连续屏。 */
  function popOut(x?: number, y?: number) {
    const ez = (window as any).ez
    if (!ez?.popout) return
    ez.popout.open(tool, tool === 'file' ? filePane.serialize() : null, x, y)
    store.toolPoppedOut(tool)
    store.closeTermDrawer()
  }

  /* commit=false 用于 pointercancel / lostpointercapture 兜底 */
  function endDrag(e: PointerEvent, commit: boolean) {
    if (!drag || e.pointerId !== drag.pointerId) return
    const { tearing } = drag
    drag = null
    dragging = false
    ghost = null
    if (!tearing || !commit) return
    popOut(e.screenX, e.screenY)
  }

  /* 左缘拖拽定主列宽：写入 store.chatWidth（0 = 跟随默认公式）。
  主列保底 480、抽屉保底 640（主窗口 minWidth 与 desktop 壳同步） */
  let resizing = $state(false)
  let resize: { pointerId: number; startX: number; startChatW: number } | null = null

  /* 开/关抽屉时：①首次打开把主列宽落成固定 480px（即主列最小宽度，
  抽屉空间优先；落成 px 后拉窗口主列不再跟着变，是抽屉伸缩的锚点）；
  ②进入 300ms 动画窗，width 过渡仅在此期间启用，平时宽度即时跟随窗口/
  侧栏变化 */
  let animating = $state(false)
  $effect(() => {
    open
    if (open && !store.chatWidth) {
      store.chatWidth = 480
    }
    animating = true
    const timer = setTimeout(() => (animating = false), 300)
    return () => clearTimeout(timer)
  })

  /* 最后一个 tab 关掉即收抽屉：只认当前工具页 tab 数「有→无」这一跳——
     刚拉开时清单未到(0)、工具页本来空着、弹出窗里关的(本窗口数不变)都不算 */
  let lastTabs: Record<DrawerTool, number> = { term: 0, browser: 0, file: 0 }
  $effect(() => {
    const n = paneTabs[tool]
    const had = lastTabs[tool]
    lastTabs[tool] = n
    if (open && had > 0 && n === 0) store.closeTermDrawer()
  })

  function sidebarW(): number {
    if (!drawerEl) return 64
    const v = parseFloat(getComputedStyle(drawerEl).getPropertyValue('--sidebar-w'))
    return Number.isFinite(v) && v > 0 ? v : 64
  }

  function beginResize(e: PointerEvent) {
    if (!open || !drawerEl || resize) return
    resize = {
      pointerId: e.pointerId,
      startX: e.clientX,
      startChatW: window.innerWidth - sidebarW() - drawerEl.getBoundingClientRect().width,
    }
    resizing = true
    ;(e.currentTarget as HTMLElement).setPointerCapture(e.pointerId)
    e.preventDefault()
  }

  function moveResize(e: PointerEvent) {
    if (!resize || e.pointerId !== resize.pointerId) return
    const max = window.innerWidth - sidebarW() - 640
    store.chatWidth = Math.round(Math.max(480, Math.min(max, resize.startChatW + (e.clientX - resize.startX))))
  }

  function endResize(e: PointerEvent) {
    if (resize && e.pointerId === resize.pointerId) {
      resize = null
      resizing = false
    }
  }
</script>

<svelte:window onkeydown={onKey} />

{#if ghost}
  <!-- 脱离中的幽灵卡片（纯 DOM：拖拽期间不开窗口） -->
  <div class="ghost" style="left:{ghost.x}px;top:{ghost.y}px">{title}</div>
{/if}

<aside
  class="drawer"
  class:open
  class:animating
  class:dragging
  class:resizing
  role="complementary"
  aria-label="工作区"
  bind:this={drawerEl}
  style={store.chatWidth ? `--chat-w-pref:${store.chatWidth}px` : ''}
  onpointermove={moveDrag}
  onpointerup={(e) => endDrag(e, true)}
  onpointercancel={(e) => endDrag(e, false)}
  onlostpointercapture={(e) => endDrag(e, false)}
>
  {#if open}
    <div
      class="resizer"
      class:on={resizing}
      onpointerdown={beginResize}
      onpointermove={moveResize}
      onpointerup={endResize}
      onpointercancel={endResize}
      title="拖动调整宽度"
    ></div>
  {/if}
  <div class="inner">
    <div class="toolbar" title="按住拖出抽屉，成为独立窗口" onpointerdown={beginDrag}>
      <span class="grip" aria-hidden="true">
        <svg viewBox="0 0 16 16" fill="currentColor">
          <circle cx="5" cy="3" r="1.25" /><circle cx="11" cy="3" r="1.25" />
          <circle cx="5" cy="8" r="1.25" /><circle cx="11" cy="8" r="1.25" />
          <circle cx="5" cy="13" r="1.25" /><circle cx="11" cy="13" r="1.25" />
        </svg>
      </span>
      {#if tool === 'file'}
        <button
          class="pop"
          class:active={explorerUI.open}
          onclick={() => setExplorerOpen(!explorerUI.open)}
          title={explorerUI.open ? '收起目录面板' : '打开目录面板'}
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
            <rect x="3" y="4" width="18" height="16" rx="2" />
            <path d="M9 4v16" />
          </svg>
        </button>
      {/if}
      <button class="pop" onclick={() => popOut()} title="弹出为独立窗口（也可按住拖出）">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round">
          <path d="M15 4h5v5" />
          <path d="M20 4l-8 8" />
          <path d="M18 14v5a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V7a1 1 0 0 1 1-1h5" />
        </svg>
      </button>
      <button class="pop" onclick={() => store.closeTermDrawer()} title="收起抽屉（Esc）">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M6 6l6 6-6 6" />
          <path d="M13 6l6 6-6 6" />
        </svg>
      </button>
    </div>
    <div class="body" class:treedocked={tool === 'file' && explorerUI.open}>
      <div class="pane" class:hidden={tool !== 'term'}>
        <TerminalTab active={open && tool === 'term'} />
      </div>
      <div class="pane" class:hidden={tool !== 'file'}>
        <ResourcePane active={open && tool === 'file'} {animating} hosted />
      </div>
      <div class="pane" class:hidden={tool !== 'browser'}>
        <BrowserPane active={open && tool === 'browser'} {animating} />
      </div>
    </div>
  </div>
</aside>

<style>
  /* 中间线定主列宽（--chat-w，默认与最小宽度同为 480），抽屉吃掉剩余全部
  （100vw - 侧栏 - 主列）：窗口缩放时抽屉跟着伸缩、主列与中间线不动；
  抽屉保底 640：浏览器/终端/资源页都按这个下限布局，不允许再压 */
  .drawer {
    /* 主列优先让出宽度：窗口变窄时主列收缩，抽屉至少保留 640；
    但「侧栏展开(176)+主列保底(480)+640」超视口时（壳 minWidth 1184 按
    收起侧栏算的，展开即溢出）抽屉必须让位——封顶到主列保底后的剩余，
    底线 280 保住头部弹出/收起钮在窗内，不再顶出窗外 */
    --chat-w: min(var(--chat-w-pref, 480px), calc(100vw - var(--sidebar-w, 64px) - 640px));
    --pane-w: min(
      max(640px, calc(100vw - var(--sidebar-w, 64px) - var(--chat-w))),
      max(280px, calc(100vw - var(--sidebar-w, 64px) - 480px))
    );
    position: relative;
    flex: none;
    width: 0;
    overflow: hidden;
    background: var(--bg);
    border-left: 1px solid var(--line);
  }
  .drawer.open {
    width: var(--pane-w);
  }
  /* width 过渡只在开关抽屉的动画窗内启用：平时宽度随窗口/侧栏即时
  跟随（有过渡会滞后——main 先吃掉增量，中间线跳过去再弹回来） */
  .drawer.animating:not(.resizing) {
    transition: width 0.28s var(--ease-out);
  }
  /* 左缘调宽把手：细热区 + 悬停显形指示线 */
  .resizer {
    position: absolute;
    top: 0;
    bottom: 0;
    left: 0;
    width: 7px;
    z-index: 5;
    cursor: col-resize;
  }
  .resizer::after {
    content: '';
    position: absolute;
    top: 0;
    bottom: 0;
    left: 3px;
    width: 2px;
    background: transparent;
    transition: background var(--dur-fast) var(--ease-out);
  }
  .resizer:hover::after,
  .resizer.on::after {
    background: var(--accent-soft, var(--accent));
  }
  /* 内层恒宽（继承 --pane-w）：外层宽度过渡时内容不重排；窗口
  resize 时宽度变化随之更新，RO fit 跟随实际宽 */
  .inner {
    position: relative;
    display: flex;
    flex-direction: column;
    width: var(--pane-w);
    height: 100%;
  }
  /* 悬浮工具条：不占布局高度，停在抽屉右上角；按住可拖出成为独立窗口 */
  .toolbar {
    position: absolute;
    top: 5px;
    right: 8px;
    z-index: 50;
    display: flex;
    align-items: center;
    gap: 1px;
    padding: 2px;
    border: 1px solid var(--sel-border);
    border-radius: 8px;
    background: var(--bg-soft);
    box-shadow: var(--shadow-1);
    opacity: 0.85;
    cursor: grab;
    user-select: none;
    transition: opacity var(--dur-fast) var(--ease-out);
  }
  .toolbar:hover,
  .toolbar:focus-within {
    opacity: 1;
  }
  .drawer.dragging .toolbar {
    opacity: 1;
    cursor: grabbing;
  }
  .grip {
    flex: none;
    display: grid;
    place-items: center;
    padding: 0 2px;
    color: var(--faint);
  }
  .grip svg {
    width: 9px;
    height: 9px;
  }
  /* 脱离中的光标幽灵：跟着指针的幽灵卡片（拖拽期不开窗口） */
  .ghost {
    position: fixed;
    z-index: 60;
    transform: translate(-50%, -50%);
    pointer-events: none;
    padding: 6px 14px;
    border: 1px solid var(--accent-soft, var(--accent));
    border-radius: 10px;
    background: color-mix(in srgb, var(--bg) 80%, transparent);
    color: var(--accent, #2563eb);
    font-size: var(--font-size-ui);
    font-weight: 600;
    box-shadow: 0 6px 20px rgb(0 0 0 / 18%);
  }
  .pop {
    display: grid;
    place-items: center;
    width: 24px;
    height: 24px;
    border: none;
    background: transparent;
    color: var(--muted);
    border-radius: 6px;
    cursor: pointer;
    flex: none;
    transition:
      background var(--dur-fast) var(--ease-out),
      color var(--dur-fast) var(--ease-out);
  }
  .pop:hover {
    background: var(--line);
    color: var(--fg);
  }
  /* 目录面板开着：开关钮亮着（面板从标题栏正下方展开） */
  .pop.active {
    background: var(--accent-soft, color-mix(in srgb, #2563eb 10%, transparent));
    color: var(--accent, #2563eb);
  }
  .pop svg {
    width: 14px;
    height: 14px;
  }
  .toolbar .pop {
    width: 20px;
    height: 20px;
  }
  .body {
    flex: 1;
    min-height: 0;
    display: flex;
    flex-direction: column;
    padding: 6px;
    transition: padding 0.26s var(--ease-out); /* 与目录树收放同步 */
  }
  /* 目录钉住：树与内容各自成卡片，留白与其他工具页一致 */
  .body.treedocked {
    padding: 6px;
  }
  /* 工具页互斥显隐（pane 常驻保活——不进 {#if}） */
  .pane {
    flex: 1;
    min-height: 0;
    display: flex;
    flex-direction: column;
  }
  .pane.hidden {
    display: none;
  }
</style>
