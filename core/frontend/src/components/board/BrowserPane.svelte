<script lang="ts">
  import { onDestroy, onMount } from 'svelte'
  import { paneTabs } from '../../lib/paneTabs.svelte'

  /* 共享浏览器抽屉页（desktop 专用）：本页只是 UI 框架，真实页面由主进程
     WebContentsView 渲染贴靠——标签与导航操作全部经 IPC 转发主进程。 */

  let { active = false, animating = false }: { active?: boolean; animating?: boolean } = $props()

  type TabInfo = {
    id: string; name: string; desc?: string; origin: string; url: string; title: string; loading: boolean; active: boolean; ai?: boolean; busy?: boolean
    /* 页面持有者：ai=某会话持有（已上输入锁，用户只能点接管）；user=用户已接管（AI 被拒） */
    holder?: { kind: 'ai' | 'user'; label?: string } | null
  }

  /* desktop 壳能力（preload 注入；web 端 undefined） */
  function ezBrowser(): any | undefined {
    return (window as any).ez?.browser
  }

  let tabs = $state<TabInfo[]>([])
  let current = $state('')
  let addressValue = $state('')
  let addressFocused = false
  let content: HTMLElement | undefined = $state()
  let ro: ResizeObserver | undefined

  /* 当前标签与 AI 忙碌锁：AI 占用期间地址栏禁用（主进程 IPC 同样拒绝导航，
     这里只是把锁表达在输入框上）。占用 = 正在执行调用 或 本轮持有者。 */
  const curTab = $derived(tabs.find((t) => t.id === current))
  const aiHolds = $derived(curTab?.holder?.kind === 'ai')
  const userHolds = $derived(curTab?.holder?.kind === 'user')
  const busy = $derived(!!curTab?.busy || aiHolds)

  /* 地址栏跟随当前标签 url（未在编辑时） */
  $effect(() => {
    const url = curTab?.url ?? ''
    if (!addressFocused) addressValue = url
  })

  function syncTabs(payload: string) {
    try {
      tabs = JSON.parse(payload)
    } catch {
      return
    }
    /* 当前激活标签以主进程为准（它决定显示哪个视图）：跟着 active 走，
       标签条高亮与地址栏才和页面一致。不做"本地猜"——新建/关闭后本地猜
       会出现页面切了而地址栏没换。用户点标签条是反向（pickTab 上报），
       下一帧的清单再确认回来。 */
    const a = tabs.find((t) => t.active)
    current = a ? a.id : ''
    /* 清单每次变化都重报一次 rect：视图归属只认上报，窗口刚被显示/重排过
       时重报一次即重新认领。隐藏的浏览器页量出的是零/极小矩形，会被主进程
       的 <10 守卫挡掉，不会跟真正上屏的那个抢。 */
    reportRect()
  }

  function submitAddress() {
    if (!current || busy || !addressValue.trim()) return
    ezBrowser()?.navigate(current, addressValue.trim())
    ;(document.activeElement as HTMLElement | null)?.blur()
  }

  /* 内容区 rect 上报：ResizeObserver + 窗口 resize（主进程 setBounds 依据）。
     抽屉宽度过渡期间不上报（保持视图隐藏，见下面的 effect）。 */
  function reportRect() {
    if (!content || animating) return
    const rect = content.getBoundingClientRect()
    if (rect.width < 10 || rect.height < 10) return
    ezBrowser()?.reportRect({ x: Math.round(rect.left), y: Math.round(rect.top), width: Math.round(rect.width), height: Math.round(rect.height) })
  }

  onMount(async () => {
    const api = ezBrowser()
    if (!api) return // web 端降级提示（模板分支）
    api.onTabs((_payload: string) => syncTabs(_payload))
    /* 视图被摘出窗口（弹窗关闭/拖拽取消）后回挂：重新上报一次 rect */
    api.onRefreshRect?.(() => requestAnimationFrame(reportRect))
    syncTabs(await api.list())
    ro = new ResizeObserver(reportRect)
    if (content) ro.observe(content)
    requestAnimationFrame(reportRect)
  })

  /* 标签数上报顶栏角标 */
  $effect(() => (paneTabs.browser = tabs.length))

  onDestroy(() => {
    ro?.disconnect()
    paneTabs.browser = 0
  })

  /* 抽屉显隐/过渡联动视图贴靠：过渡期间报零矩形**把视图藏起来**——真实内容是
     原生 WebContentsView，跟不上 CSS 等宽动画（逐帧 IPC setBounds 必然滞后一拍，
     看着就是抖）；藏起来期间面板是纯 DOM，等宽动画丝滑。过渡结束（animating 变
     false）再报真实矩形贴上去。切换工具时若抽屉宽度也变了同样适用。 */
  $effect(() => {
    const api = ezBrowser()
    if (!api) return
    if (!active || animating) {
      api.reportRect({ x: 0, y: 0, width: 0, height: 0 })
      return
    }
    reportRect()
  })

  /* 用户点标签条才算"切换意图"：只在这里告诉主进程。不做 $effect 跟随
     current——激活标签以主进程为准，跟随会把主进程的状态再回写一遍，
     两个窗口各自回写就变成互相打断的 select 风暴（日志里成对出现的
     `select <- win#1 / win#2` 就是它）。 */
  function pickTab(id: string) {
    if (id === current) return
    current = id
    ezBrowser()?.select?.(id)
  }
</script>

<!-- onfocus：窗口被点回来时重报一次 rect 重新认领视图（宿主会被别的窗口让位时
     抢走，光靠尺寸变化不会自发重报） -->
<svelte:window onresize={reportRect} onfocus={reportRect} />

<div class="browser-pane">
  {#if !ezBrowser()}
    <div class="fallback">
      <p>浏览器抽屉仅桌面端（ezharness desktop）可用</p>
      <p class="sub">桌面端运行时 AI 的浏览器操作实时显现在此抽屉；web/终端下 AI 使用无头浏览器，无画面共见</p>
    </div>
  {:else}
    <div class="strip">
      {#each tabs as t (t.id)}
        <button
          class="strip-item"
          class:active={current === t.id}
          class:busy={t.busy}
          onclick={() => pickTab(t.id)}
          title="{t.name}{t.desc ? ` · ${t.desc}` : ''} · 来源 {t.origin || '?'}{t.busy ? ' · AI 正在操作此页面' : ''} · {t.url}"
        >
          {#if t.busy}
            <span class="lock" title="AI 操作中">
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">
                <rect x="5" y="11" width="14" height="9" rx="2" />
                <path d="M8 11V8a4 4 0 1 1 8 0v3" />
              </svg>
            </span>
          {/if}
          <span class="dot" class:loading={t.loading}></span>
          <span class="name">{t.title || t.name}</span>
          {#if t.ai}<span class="ai">AI</span>{/if}
          {#if t.holder?.kind === 'user'}
            <span class="ownbtn" role="button" tabindex="0" title="交还 AI：允许 AI 继续操作这个页面" onclick={(e) => { e.stopPropagation(); ezBrowser()?.releaseTab?.(t.id) }}>交还 AI</span>
          {:else if t.holder?.kind === 'ai'}
            <span class="ownbtn take" role="button" tabindex="0" title="接管：立即收回控制权，AI 对这个页面的操作会被拒绝" onclick={(e) => { e.stopPropagation(); ezBrowser()?.takeOver?.(t.id) }}>AI 操作中 · 接管</span>
          {/if}
          <span class="x" onclick={(e) => { e.stopPropagation(); ezBrowser().close(t.id) }} role="button" tabindex="-1" title="关闭">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round">
              <path d="M6 6l12 12M18 6L6 18" />
            </svg>
          </span>
        </button>
      {/each}
      <button class="new" onclick={() => ezBrowser().create()} title="新建标签">+</button>
    </div>

    <form class="address" onsubmit={(e) => { e.preventDefault(); submitAddress() }}>
      <button
        class="reload"
        type="button"
        disabled={!current || busy}
        onclick={() => ezBrowser()?.reload(current)}
        title={busy ? 'AI 操作中，暂不能刷新' : '刷新当前页面'}
      >
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M21 12a9 9 0 1 1-2.6-6.3" />
          <path d="M21 3v6h-6" />
        </svg>
      </button>
      <input
        type="text"
        bind:value={addressValue}
        disabled={busy}
        placeholder={userHolds ? '你已接管这个页面（AI 的操作已暂停）' : aiHolds ? 'AI 操作中，页面已锁定' : current ? '输入网址回车导航' : '新建标签后可导航'}
        onfocus={() => (addressFocused = true)}
        onblur={() => (addressFocused = false)}
        spellcheck="false"
        autocomplete="off"
      />
      {#if busy}
        <span class="busytag" title="AI 正在操作此页面：页面输入已锁定（鼠标/键盘无效），点标签上的「接管」才能自己操作">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">
            <rect x="5" y="11" width="14" height="9" rx="2" />
            <path d="M8 11V8a4 4 0 1 1 8 0v3" />
          </svg>
          AI 操作中
        </span>
      {:else if curTab?.loading}
        <span class="spinner" title="加载中"></span>
      {/if}
    </form>

    <!-- 内容区占位：WebContentsView 贴靠于此（主进程管理，页面不可见） -->
    <div class="content" bind:this={content}>
      {#if !tabs.length}
        <div class="empty">
          <p>还没有打开的页面，点上方 + 新建</p>
        </div>
      {/if}
    </div>
  {/if}
</div>

<style>
  .browser-pane {
    display: flex;
    flex-direction: column;
    height: 100%;
    min-height: 0;
  }
  .strip {
    display: flex;
    align-items: center;
    gap: 4px;
    flex-wrap: wrap;
    flex: none;
    padding: 0 0 6px;
  }
  .strip-item {
    display: flex;
    align-items: center;
    gap: 6px;
    border: none;
    border-radius: 8px;
    background: transparent;
    padding: 4px 10px;
    font-size: var(--font-size-ui);
    color: var(--muted);
    transition:
      background var(--dur-fast) var(--ease-out),
      color var(--dur-fast) var(--ease-out),
      box-shadow var(--dur-fast) var(--ease-out);
  }
  .strip-item:hover {
    background: var(--hover-bg);
    color: var(--fg);
  }
  .strip-item.active {
    background: var(--bg-soft);
    color: var(--fg);
    font-weight: 600;
    box-shadow: var(--shadow-1);
  }
  /* AI 桥调用正在该标签执行：锁形标识 + 强调色描边（呼吸提示），
     用户此刻别抢着操作，避免人机同时动一张页面 */
  .strip-item.busy {
    outline: 1px solid var(--accent);
    outline-offset: -1px;
    animation: busypulse 1.6s ease-in-out infinite;
  }
  .lock {
    display: grid;
    place-items: center;
    width: 13px;
    height: 13px;
    color: var(--accent);
    flex: none;
  }
  .lock svg {
    width: 11px;
    height: 11px;
  }
  /* AI 建的标签的来源徽标（busy 只是执行瞬间的锁，ai 是常驻标识） */
  .ai {
    flex: none;
    font-size: 9px;
    line-height: 1;
    font-weight: 600;
    padding: 2px 4px;
    border-radius: 4px;
    background: color-mix(in srgb, var(--accent) 14%, transparent);
    color: var(--accent);
  }
  .busytag {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    flex: none;
    font-size: var(--font-size-ui);
    color: var(--accent);
  }
  .busytag svg {
    width: 12px;
    height: 12px;
  }
  @keyframes busypulse {
    50% {
      box-shadow: 0 0 0 3px color-mix(in srgb, var(--accent) 18%, transparent);
    }
  }
  .name {
    max-width: 160px;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .dot {
    width: 7px;
    height: 7px;
    border-radius: 50%;
    background: #2ecc71;
    flex: none;
  }
  .dot.loading {
    background: #f1c40f;
    animation: pulse 1s ease-in-out infinite;
  }
  .x {
    display: grid;
    place-items: center;
    width: 16px;
    height: 16px;
    border-radius: 5px;
    color: var(--faint);
  }
  .x:hover {
    background: var(--line);
    color: var(--fg);
  }
  .x svg {
    width: 9px;
    height: 9px;
  }
  .new {
    display: grid;
    place-items: center;
    width: 24px;
    height: 24px;
    margin-left: 6px;
    border: none;
    background: transparent;
    border-radius: 6px;
    color: var(--muted);
    font-size: var(--font-size-body);
    line-height: 1;
  }
  .new:hover {
    background: var(--line);
    color: var(--fg);
  }
  .address {
    display: flex;
    align-items: center;
    gap: 8px;
    flex: none;
    margin: 0 0 6px;
    border: 1px solid var(--line);
    border-radius: 10px;
    background: var(--bg-soft);
    padding: 0 10px;
  }
  .address:focus-within {
    border-color: var(--accent-soft, var(--accent));
  }
  .address input {
    flex: 1;
    border: none;
    outline: none;
    background: transparent;
    font-size: var(--font-size-ui);
    font-family: var(--font-mono);
    color: var(--fg);
    padding: 7px 0;
  }
  .address input::placeholder {
    color: var(--faint);
  }
  /* 页面持有者的状态钮：AI 占用时可点接管，接管后转为「交还 AI」 */
  .ownbtn {
    flex: none;
    padding: 1px 6px;
    border-radius: 999px;
    font-size: 10px;
    line-height: 1.5;
    cursor: pointer;
    background: var(--bg-soft);
    color: var(--fg);
  }
  .ownbtn.take {
    background: color-mix(in srgb, var(--accent) 16%, var(--bg));
    color: var(--accent);
    font-weight: 600;
  }
  .ownbtn:hover {
    filter: brightness(1.08);
  }
  .address input:disabled {
    color: var(--faint);
    cursor: not-allowed;
  }
  .spinner {
    width: 12px;
    height: 12px;
    border-radius: 50%;
    border: 2px solid var(--line);
    border-top-color: var(--accent);
    animation: spin 0.8s linear infinite;
    flex: none;
  }
  /* 地址栏刷新钮：AI 操作标签时锁住（与地址栏同一把锁） */
  .reload {
    flex: none;
    display: grid;
    place-items: center;
    width: 22px;
    height: 22px;
    border: none;
    border-radius: 6px;
    background: transparent;
    color: var(--faint);
    cursor: pointer;
    transition:
      color var(--dur-fast) var(--ease-out),
      background var(--dur-fast) var(--ease-out);
  }
  .reload svg {
    width: 13px;
    height: 13px;
  }
  .reload:hover:not(:disabled) {
    color: var(--fg);
    background: var(--bg-soft);
  }
  .reload:disabled {
    opacity: 0.45;
    cursor: default;
  }
  .content {
    position: relative;
    border-radius: 10px;
    overflow: hidden;
    flex: 1;
    min-height: 0;
    border: 1px solid var(--line);
    border-radius: 12px;
    background: #fff;
    overflow: hidden;
  }
  .empty {
    position: absolute;
    inset: 0;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 12px;
    color: var(--faint);
    font-size: var(--font-size-section);
  }
  .fallback {
    margin: auto;
    text-align: center;
    color: var(--muted);
    font-size: var(--font-size-body);
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .fallback .sub {
    font-size: var(--font-size-ui);
    color: var(--faint);
  }
  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }
  @keyframes pulse {
    50% {
      opacity: 0.35;
    }
  }
</style>
