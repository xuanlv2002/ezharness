<script lang="ts">
  import { onMount } from 'svelte'
  import Logo from './Logo.svelte'
  import AppLogo from './AppLogo.svelte'
  import { api, type AppEntry } from '../lib/api'
  import { store } from '../lib/store.svelte'
  import { openAppInside } from '../lib/apps'
  import { quickApp } from '../lib/quickApp.svelte'

  type View = 'chat' | 'pinboard' | 'models' | 'media' | 'memory' | 'skills' | 'sessions' | 'cua' | 'capabilities' | 'tools' | 'app' | 'callbacks' | 'mcp' | 'security' | 'settings'

  let {
    view,
    expanded,
    onNavigate,
    onToggle,
  }: {
    view: View
    expanded: boolean
    onNavigate: (v: View) => void
    onToggle: () => void
  } = $props()

  const items: { key: View; label: string; icon: string }[] = [
    {
      key: 'chat',
      label: '对话',
      icon: '<path d="M21 11.5a8.5 8.5 0 0 1-8.5 8.5c-1.3 0-2.6-.25-3.7-.7L3 21l1.7-4.3A8.5 8.5 0 1 1 21 11.5z"/>',
    },
    {
      key: 'pinboard',
      label: '便签',
      icon: '<rect x="4" y="4" width="16" height="16" rx="2"/><path d="M8 9h8M8 13h5"/>',
    },
    {
      key: 'models',
      label: '模型',
      icon: '<rect x="7" y="7" width="10" height="10" rx="2"/><path d="M12 2v3M12 19v3M2 12h3M19 12h3M5 5l2 2M17 17l2 2M19 5l-2 2M7 17l-2 2"/>',
    },
    {
      key: 'memory',
      label: '长期记忆',
      icon: '<path d="M12 6.5C10.5 5 8.5 4.5 4.5 4.5v13c4 0 6 .5 7.5 2 1.5-1.5 3.5-2 7.5-2v-13c-4 0-6 .5-7.5 2z"/><path d="M12 6.5v13"/>',
    },
    {
      key: 'skills',
      label: '技能',
      icon: '<path d="M12 3l1.9 5.6L20 10l-5 3.6L16.5 20 12 16.6 7.5 20 9 13.6 4 10l6.1-1.4L12 3z"/>',
    },
    {
      key: 'sessions',
      label: '会话',
      icon: '<path d="M4 5h16v10H8l-4 4V5z"/><path d="M8 9h8M8 12h5"/>',
    },
    {
      key: 'tools',
      label: '快应用',
      icon: '<path d="M13 2L4.5 13h6L11 22l8.5-11h-6L13 2z"/>',
    },
    {
      key: 'callbacks',
      label: '回调',
      icon: '<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>',
    },
    {
      key: 'media',
      label: '多媒体',
      icon: '<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M3 9h18"/><path d="M10 12.5l5 3-5 3z"/>',
    },
    {
      key: 'mcp',
      label: 'MCP',
      icon: '<circle cx="5" cy="12" r="2"/><circle cx="19" cy="5" r="2"/><circle cx="19" cy="19" r="2"/><path d="M7 12h4M11 12l6-6M11 12l6 6"/>',
    },
    {
      key: 'cua',
      label: '电脑操作',
      icon: '<rect x="3" y="4" width="18" height="12" rx="2"/><path d="M8 20h8M12 16v4"/>',
    },
    {
      key: 'security',
      label: '安全',
      icon: '<path d="M12 3l7 3v5c0 4.5-3 8-7 10-4-2-7-5.5-7-10V6l7-3z"/>',
    },
    {
      key: 'capabilities',
      label: '能力',
      icon: '<rect x="4" y="4" width="7" height="7" rx="1.5"/><rect x="13" y="4" width="7" height="7" rx="1.5"/><rect x="4" y="13" width="7" height="7" rx="1.5"/><rect x="13" y="13" width="7" height="7" rx="1.5"/>',
    },
  ]

  /* 工作面（对话 + 便签 + agent 产出的应用类：快应用/回调/多媒体）与 harness 配置分两组；
  设置不入数组——底部固定钮独立渲染 */
  const work = items.filter(
    (i) => i.key === 'chat' || i.key === 'pinboard' || i.key === 'tools' || i.key === 'callbacks' || i.key === 'media',
  )
  const config = items.filter((i) => !work.includes(i))

  /* ── 钉住的快应用：与桌面小助手同一份 pin 名单（api.pinApp 共用），
     单独一块挂在对话组与 harness 组之间；点击在主窗口内嵌打开
     （QuickAppView 承载，不弹独立窗口）── */
  let pinnedApps = $state<AppEntry[]>([])

  async function refreshPinned() {
    try {
      const { apps } = await api.getApps()
      pinnedApps = (apps ?? []).filter((a) => a.pinned)
    } catch {
      /* 后端不可达保持现状 */
    }
  }

  onMount(() => {
    void refreshPinned()
    /* 快应用页钉/取消/卸载后广播；侧栏同窗监听即时跟上 */
    window.addEventListener('ez:apps-changed', () => void refreshPinned())
  })

  async function openApp(a: AppEntry) {
    try {
      await openAppInside(a.name)
      onNavigate('app')
    } catch (err) {
      store.showToast(`打开快应用失败：${(err as Error).message}`, 'err')
    }
  }
</script>

<nav class="menu" class:expanded>
  <div class="logo" title="ezharness">
    <Logo size={32} />
    <span class="brand">ezharness</span>
  </div>

  {#each work as it (it.key)}
    <button
      class="nav"
      class:active={view === it.key}
      onclick={() => onNavigate(it.key)}
      title={it.label}
    >
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
        {@html it.icon}
      </svg>
      <span class="label">{it.label}</span>
    </button>
  {/each}

  <!-- 钉住的快应用：独立一块（对话组与 harness 组之间），点击即启动 -->
  {#if pinnedApps.length}
    <div class="group-sep"></div>
    {#each pinnedApps as a (a.name)}
      <button
        class="nav app"
        class:active={view === 'app' && quickApp.current?.name === a.name}
        onclick={() => void openApp(a)}
        title={`打开快应用：${a.title || a.name}`}
      >
        <AppLogo size={18} name={a.name} title={a.title} icon={a.icon ?? ''} />
        <span class="label">{a.title || a.name}</span>
      </button>
    {/each}
  {/if}

  <div class="group-sep"></div>
  <span class="group-title">harness</span>

  {#each config as it (it.key)}
    <button
      class="nav"
      class:active={view === it.key}
      onclick={() => onNavigate(it.key)}
      title={it.label}
    >
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
        {@html it.icon}
      </svg>
      <span class="label">{it.label}</span>
    </button>
  {/each}

  <div class="spacer"></div>

  <button
    class="nav"
    class:active={view === 'settings'}
    onclick={() => onNavigate('settings')}
    title="设置"
  >
    <span class="navicon">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
        <circle cx="12" cy="12" r="3" />
        <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09a1.65 1.65 0 0 0-1-1.51 1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09a1.65 1.65 0 0 0 1.51-1 1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33h.01a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51h.01a1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82v.01a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" />
      </svg>
      {#if store.updateAvailable}<i class="updot" title="有新版本，进设置查看"></i>{/if}
    </span>
    <span class="label">设置</span>
  </button>

  <div class="sep"></div>
  <button class="nav collapse" onclick={onToggle} title={expanded ? '收起菜单' : '展开菜单'}>
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
      <path d={expanded ? 'M15 5l-7 7 7 7' : 'M9 5l7 7-7 7'} />
    </svg>
    <span class="label">{expanded ? '收起' : '展开'}</span>
  </button>
</nav>

<style>
  .menu {
    flex: none;
    width: 64px;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 6px;
    padding: 14px 10px;
    background: var(--bg-soft);
    overflow: hidden;
    transition: width var(--dur-in) var(--ease-out);
  }
  .menu.expanded {
    width: 176px;
    align-items: stretch;
  }
  .logo {
    display: flex;
    align-items: center;
    gap: 0;
    height: 36px;
    margin-bottom: 8px;
    padding: 0 3px;
    transition: gap var(--dur-in) var(--ease-out);
  }
  .menu.expanded .logo {
    gap: 10px;
  }
  .brand {
    font-size: var(--font-size-section);
    font-weight: 700;
    color: var(--fg);
    white-space: nowrap;
    max-width: 0;
    opacity: 0;
    overflow: hidden;
    transition:
      max-width var(--dur-in) var(--ease-out),
      opacity var(--dur-fast) var(--ease-out);
  }
  .menu.expanded .brand {
    max-width: 120px;
    opacity: 1;
  }
  .nav {
    display: flex;
    align-items: center;
    gap: 0;
    height: 36px;
    padding: 0 7px;
    border: none;
    background: transparent;
    border-radius: 9px;
    color: var(--muted);
    white-space: nowrap;
    /* 高亮/悬停瞬时切换（不淡入淡出）：切页时高亮与重页面挂载同帧，
       再叠一段过渡看着就像菜单在闪 */
    transition: gap var(--dur-in) var(--ease-out);
  }
  .menu.expanded .nav {
    padding: 0 9px;
  }
  .nav svg {
    flex: none;
    width: 18px;
    height: 18px;
  }
  /* 设置钮图标容器：有新版本时图标右上角挂红点（收起/展开两态都在图标角上） */
  .navicon {
    position: relative;
    display: inline-flex;
    flex: none;
  }
  .updot {
    position: absolute;
    top: -3px;
    right: -5px;
    width: 7px;
    height: 7px;
    border-radius: 50%;
    background: #e74c3c;
  }
  .nav:hover {
    background: var(--hover-bg);
    color: var(--fg);
  }
  .nav.active {
    background: var(--sel-bg);
    color: var(--fg);
    box-shadow: var(--sel-shadow);
  }
  .label {
    font-size: var(--font-size-section);
    max-width: 0;
    opacity: 0;
    overflow: hidden;
    transition:
      max-width var(--dur-in) var(--ease-out),
      opacity var(--dur-fast) var(--ease-out);
  }
  .menu.expanded .label {
    max-width: 100px;
    opacity: 1;
  }
  .menu.expanded .nav {
    gap: 11px;
  }
  .spacer {
    flex: 1;
  }
  /* ── 钉住的快应用入口：与 nav 同规格；头像走 AppLogo（无 icon 回落
     首字块，不再用闪电占位）── */
  .group-sep {
    flex: none;
    height: 1px;
    align-self: stretch;
    margin: 8px 8px 6px;
    background: var(--line);
  }
  .group-title {
    font-size: var(--font-size-small);
    font-weight: 600;
    letter-spacing: 0.08em;
    text-transform: uppercase;
    color: var(--faint);
    padding: 0 9px;
    max-height: 0;
    opacity: 0;
    overflow: hidden;
    transition:
      max-height var(--dur-in) var(--ease-out),
      opacity var(--dur-fast) var(--ease-out),
      margin var(--dur-in) var(--ease-out);
  }
  .menu.expanded .group-title {
    max-height: 18px;
    opacity: 1;
    margin-bottom: 4px;
  }
  .sep {
    flex: none;
    height: 1px;
    align-self: stretch;
    margin: 6px 4px 0;
    background: var(--line);
  }
  .collapse {
    padding: 0 7px;
    margin-top: 6px;
  }
  .menu.expanded .collapse {
    padding: 0 9px;
  }
</style>
