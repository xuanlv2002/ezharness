<script lang="ts">
  import { onMount } from 'svelte'
  import pkg from '../package.json'
  import { store } from './lib/store.svelte'
  import { pinEditing, pinRedo, pinUndo, pinboardBusy, reloadPinboard } from './lib/pinboard.svelte'
  import { filePane } from './lib/filePaneState'
  import Sidebar from './components/Sidebar.svelte'
  import TitleBar from './components/TitleBar.svelte'
  import ChatView from './components/ChatView.svelte'
  import ModelsView from './components/ModelsView.svelte'
  import MediaView from './components/media/MediaView.svelte'
  import PinboardView from './components/pinboard/PinboardView.svelte'
  import PinQuickWindow from './components/pinboard/PinQuickWindow.svelte'
  import MemoryView from './components/MemoryView.svelte'
  import CapabilitiesView from './components/CapabilitiesView.svelte'
  import CuaView from './components/CuaView.svelte'
  import ToolsView from './components/ToolsView.svelte'
  import QuickAppView from './components/QuickAppView.svelte'
  import CallbacksView from './components/CallbacksView.svelte'
  import McpView from './components/McpView.svelte'
  import SecurityView from './components/SecurityView.svelte'
  import SettingsView from './components/SettingsView.svelte'
  import WorkspaceDrawer from './components/board/WorkspaceDrawer.svelte'
  import TerminalTab from './components/board/TerminalTab.svelte'
  import ResourcePane from './components/viewer/ResourcePane.svelte'
  import BrowserPane from './components/board/BrowserPane.svelte'
  import AssistantPet from './components/AssistantPet.svelte'
  import CuaOverlay from './components/CuaOverlay.svelte'
  import NoticeWindow from './components/NoticeWindow.svelte'
  import { ensureAuth } from './lib/auth'

  let view = $state<'chat' | 'pinboard' | 'models' | 'media' | 'memory' | 'skills' | 'sessions' | 'cua' | 'capabilities' | 'tools' | 'app' | 'callbacks' | 'mcp' | 'security' | 'settings'>('chat')
  let expanded = $state(false)

  /* 弹出窗口（ez:popout 创建）：只渲染单个工具 pane 的轻布局，无会话/
     SSE（三个 pane 均不依赖 bootstrap），系统标题栏负责宽高/全屏 */
  const popoutView = new URLSearchParams(location.search).get('popout')
  /* 桌面宠物（ez:pet 创建）：只有头像 + 状态角标（AssistantPet 内自轮询
  notifications/topics，不走 bootstrap/SSE/store） */
  const petView = new URLSearchParams(location.search).get('pet') === '1'
  /* 电脑接管提示覆盖层（desktop 主进程 ?cua=1）：透明置顶不抢焦点，只展示 */
  const cuaView = new URLSearchParams(location.search).get('cua') === '1'
  /* 独立通知窗（铃铛球打开）：复用 NoticePanel + store 轮询，不 bootstrap */
  const noticeView = new URLSearchParams(location.search).get('notice') === '1'
  /* 便签小窗（便签球打开）：只轮询便签板，不 bootstrap/SSE */
  const pinsView = new URLSearchParams(location.search).get('pins') === '1'
  const ez = (window as any).ez

  /* 资源页弹出侧：状态变化防抖上报主进程（关窗回流取最新快照） */
  let pushTimer: ReturnType<typeof setTimeout> | undefined
  function pushFileState(json: string) {
    clearTimeout(pushTimer)
    pushTimer = setTimeout(() => ez?.popout?.push('file', json), 300)
  }

  onMount(() => {
    /* 桌面宠物：无 bootstrap / SSE / store（状态感知在 AssistantPet 内轮询） */
    if (petView) return
    /* 电脑接管提示覆盖层：状态由主进程推送，不 bootstrap */
    if (cuaView) return
    /* 独立通知窗：自管 refreshBranches/refreshNotices 轮询，不 bootstrap */
    if (noticeView) return
    /* 便签小窗：只轮询便签板 */
    if (pinsView) return
    if (popoutView) {
      /* 弹出窗口：装载初始状态 + 接收主窗口转发的外部定位请求 */
      if (popoutView === 'file') {
        void ez?.popout?.take('file').then((json: string | null) => {
          if (json) filePane.restore(json)
        })
      }
      ez?.popout?.onSignal((name: string, value: string) => {
        if (name === 'file') store.fileFocus = value
        else if (name === 'dir') store.dirFocus = value
        else if (name === 'draft') store.fileDraftSrc = value
        else if (name === 'term') store.termFocus = value
      })
      return
    }
    /* 主窗口：弹窗关窗回流（重开抽屉带回状态）+ 弹出清单同步 */
    ez?.popout?.onClosed((view: string, stateJson: string | null) => store.popoutClosed(view, stateJson))
    void store.syncPopoutTools()
    /* 独立通知窗点条目 → 主进程亮起主窗并转发跳转载荷 */
    ez?.notice?.onJump?.((ref: { rootId: string; forkId: string; id: string; target: string }) =>
      void store.jumpToNoticeRef(ref),
    )
    /* 便签小窗点条目 → 主进程亮起主窗并转发卡片 id（空 = 只开便签页）。
       小窗里可能刚完成/排过序：不定位卡片时先拉最新板；定位卡片由
       PinboardView 拉完再提层，免得提层被随后返回的旧板盖掉 */
    ez?.pin?.onJump?.((cardId: string) => {
      store.pinFocus = cardId
      store.jumpView = 'pinboard'
      if (!cardId && !pinboardBusy()) void reloadPinboard()
    })
    /* 会话凭证失效（别处吊销/格式化）：静默换一枚令牌后刷新页面。
       并发轮询会同时 401，只让第一个请求触发重登 */
    let relogging = false
    const onAuthExpired = () => {
      if (relogging) return
      relogging = true
      void ensureAuth()
        .then(() => location.reload())
        .catch((e) => {
          relogging = false
          console.error('自动登录失败', e)
        })
    }
    window.addEventListener('ez-auth-expired', onAuthExpired)
    void store.bootstrap().catch((e) => {
      console.error('bootstrap 失败', e)
      store.showToast(`启动失败：${(e as Error).message}`, 'err')
    })
    // 窗口重新聚焦时刷新（skill/MCP 可能在别的窗口或本机文件系统被改；
    // 后台分支的运行/审批状态不经当前 SSE，聚焦时拉取）
    const onFocus = () => {
      if (view === 'chat') {
        void store.refreshStatus()
        void store.refreshBranches()
      }
    }
    window.addEventListener('focus', onFocus)
    return () => {
      window.removeEventListener('focus', onFocus)
      window.removeEventListener('ez-auth-expired', onAuthExpired)
    }
  })

  /* 便签落盘级撤销/重做（Ctrl+Z / Ctrl+Shift+Z / Ctrl+Y）：焦点不在
     输入框/编辑器、且没有便签正在编辑时接管——编辑中的原生撤销优先，
     保存落盘后的回退走这里 */
  function onPinUndoKey(e: KeyboardEvent) {
    if (petView || noticeView || pinsView || popoutView || cuaView) return
    if (!(e.ctrlKey || e.metaKey)) return
    const k = e.key.toLowerCase()
    if (k !== 'z' && k !== 'y') return
    if (pinEditing()) return
    const t = e.target as HTMLElement | null
    if (t && (t.tagName === 'INPUT' || t.tagName === 'TEXTAREA' || t.isContentEditable)) return
    const redo = k === 'y' || e.shiftKey
    const label = redo ? pinRedo() : pinUndo()
    if (!label) return
    e.preventDefault()
    store.showToast(`${redo ? '已重做' : '已撤销'}：${label}`)
  }

  // 当前页面同步给 store（顶栏工具键判断抽屉可不可见用）
  $effect(() => (store.view = view))

  // 进入对话页即刷新：MCP/记忆等页面改动开关或 skill 后，右上角状态卡实时反映
  $effect(() => {
    if (!popoutView && !petView && view === 'chat') void store.refreshStatus()
  })

  // 通知跳页请求（本地记忆通知 → 打开记忆页）
  $effect(() => {
    if (store.jumpView) {
      view = store.jumpView
      store.jumpView = ''
    }
  })
</script>

<svelte:window onkeydown={onPinUndoKey} />

<!-- 全局提示：所有页面的复制/保存/失败反馈只在这里出现，不挤动布局 -->
{#if store.toastText}
  <div class="app-toast" class:err={store.toastKind === 'err'}>{store.toastText}</div>
{/if}

{#if cuaView}
  <CuaOverlay />
{:else if petView}
  <AssistantPet />
{:else if noticeView}
  <NoticeWindow />
{:else if pinsView}
  <PinQuickWindow />
{:else if popoutView}
  <div class="popout-pane">
    {#if popoutView === 'term'}
      <TerminalTab active={true} />
    {:else if popoutView === 'file'}
      <ResourcePane active={true} push={pushFileState} />
    {:else if popoutView === 'browser'}
      <BrowserPane active={true} />
    {/if}
  </div>
{:else}
<div class="shell">
  <TitleBar onNavigate={(v) => (view = v as typeof view)} sidebarWidth={expanded ? 176 : 64} />
  <div class="app" class:expanded>
    <Sidebar view={view} expanded={expanded} onNavigate={(v) => (view = v)} onToggle={() => (expanded = !expanded)} />
    <main>
      <!-- 对话页常驻挂载（切页只隐藏不卸载）：消息列表整树重建是切页
           闪顿的主因，常驻后滚动位置也保留。其余页面按需挂载，对话
           视图时下面的 {#if} 整链不渲染（否则会落进 else 的设置页） -->
      <div class="keepchat" class:hidden={view !== 'chat'}>
        <ChatView />
      </div>
      {#if view !== 'chat'}
        {#if view === 'pinboard'}
          <PinboardView />
        {:else if view === 'models'}
          <ModelsView />
        {:else if view === 'media'}
          <MediaView />
        {:else if view === 'memory'}
          <MemoryView section="longterm" onNavigate={(v) => (view = v as typeof view)} />
        {:else if view === 'skills'}
          <MemoryView section="skills" onNavigate={(v) => (view = v as typeof view)} />
        {:else if view === 'sessions'}
          <MemoryView section="sessions" onNavigate={(v) => (view = v as typeof view)} />
        {:else if view === 'capabilities'}
          <CapabilitiesView />
        {:else if view === 'cua'}
          <CuaView />
        {:else if view === 'tools'}
          <ToolsView />
        {:else if view === 'app'}
          <QuickAppView />
        {:else if view === 'callbacks'}
          <CallbacksView />
        {:else if view === 'mcp'}
          <McpView />
        {:else if view === 'security'}
          <SecurityView />
        {:else}
          <SettingsView />
        {/if}
      {/if}
    </main>
    <!-- 工作区抽屉（终端/文件/画板三工具页）：推挤式右布局列（.app flex
    行内，打开挤窄 main；pane 常驻挂载保活）。只在对话页上屏：内嵌快应用
    页整列交给应用，不沿用对话页的抽屉开合状态 -->
    <WorkspaceDrawer visible={view === 'chat'} />
  </div>
</div>

<footer class="brand-foot" class:away={view === 'chat' && store.termDrawerOpen}>
  <a href="https://github.com/xuanlv2002/ezharness" target="_blank" rel="noreferrer">ezharness-{pkg.version}</a>
  <span>·</span>
  <a href="https://github.com/xuanlv2002/ezloop" target="_blank" rel="noreferrer">powered by ezloop</a>
</footer>

{/if}

<style>
  /* 全局提示：标题栏左上角的纯文本，不占页面布局；超长省略 */
  .app-toast {
    position: fixed;
    top: 7px;
    left: 14px;
    z-index: 5000;
    max-width: min(320px, 40vw);
    color: var(--muted);
    font-size: var(--font-size-ui);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    pointer-events: none;
    animation: float-in var(--dur-fast) var(--ease-out) both;
  }
  .app-toast.err {
    color: var(--danger);
  }
  /* 弹出窗口的单工具布局：撑满（padding 对齐抽屉 body） */
  .popout-pane {
    display: flex;
    flex-direction: column;
    height: 100%;
    min-height: 0;
    padding: 10px 12px 12px 16px;
  }
  .shell {
    display: flex;
    flex-direction: column;
    height: 100%;
  }
  .app {
    --sidebar-w: 64px; /* 工作区抽屉宽度联动基数（expanded 时覆写） */
    display: flex;
    flex: 1;
    min-height: 0;
    /* 内容区左上角的圆角要露出这层灰，而不是窗口白底 */
    background: var(--bg-soft);
  }
  .app.expanded {
    --sidebar-w: 176px;
  }
  main {
    flex: 1;
    /* 主列手机宽下限：抽屉展开时主列压到 480（与窗口 minWidth 840 =
    480 + 64 侧栏 + 280 抽屉保底 + 余量 对齐）防内容挤碎 */
    min-width: 480px;
    min-height: 0;
    display: flex;
    flex-direction: column;
    background: var(--bg);
    /* 与窗口左上圆角呼应，避免白色直角紧贴灰色顶栏/侧栏 */
    border-top-left-radius: 10px;
  }
  /* 对话页常驻挂载的承载层：占满 main，隐藏时整层 display:none */
  .keepchat {
    flex: 1;
    min-height: 0;
    display: flex;
  }
  .keepchat.hidden {
    display: none;
  }
  .brand-foot {
    position: fixed;
    right: 12px;
    bottom: 8px;
    z-index: 50;
    display: flex;
    gap: 6px;
    font-size: var(--font-size-small);
    color: var(--faint);
    user-select: none;
    opacity: 0.45;
    transition: opacity var(--dur-fast) var(--ease-out);
  }
  .brand-foot:hover {
    opacity: 1;
  }
  /* 工作区抽屉打开时避让：右下角会与抽屉底部操作区重叠 */
  .brand-foot.away {
    opacity: 0;
    pointer-events: none;
  }
  .brand-foot a {
    color: var(--faint);
    text-decoration: none;
    border-bottom: 1px dotted transparent;
    transition: color var(--dur-fast) var(--ease-out);
  }
  .brand-foot a:hover {
    color: var(--accent);
  }
</style>
