<script lang="ts">
  import { onMount } from 'svelte'
  import pkg from '../../package.json'
  import { api, type AppConfig } from '../lib/api'
  import { store } from '../lib/store.svelte'
  import { timelineMode, setTimelineMode, type TimelineMode } from '../lib/timelineMode.svelte'

  const ez = (window as any).ez

  const TIMELINE_MODES: { key: TimelineMode; label: string; desc: string }[] = [
    { key: 'standard', label: '标准模式', desc: '连续 ≥2 个工具调用折成一条，思考默认收起' },
    { key: 'minimal', label: '极简模式', desc: '没有正文的思考与工具整段折成一条，直到出现正文' },
    { key: 'full', label: '全量模式', desc: '不折叠，每个工具单独一张卡' },
  ]

  /* 设置页 = 应用结构配置（服务端）+ 上下文管理 + 数据/配置文件路径。 */
  let cfg = $state<AppConfig | null>(null)
  let port = $state<number | ''>('')
  /* 数据目录不可改（挪盘走 ezharness.json 手改）：仅供 resolveWorkDir 解析相对工作目录 */
  let dataDir = $state('')
  let restarting = $state(false)
  let restartErr = $state('')
  let appChanged = $state(false)
  let showPaths = $state(false)

  /* core 进程状态：网页端只能看；桌面端经 IPC 停/启整个进程 */
  let coreStopped = $state(false)
  let coreOffline = $state(false)
  let coreBusy = $state(false)

  /* 上下文整理水位（模型窗口百分比；0 = 关闭自动整理，模型仍可主动调 trim_context 工具） */
  let percent = $state<number | ''>('')
  let origPercent = $state<number | null>(null)
  let origExtra = $state('')
  let savingThreshold = $state(false)

  /* 工作目录（terminal 默认执行目录；空 = 数据目录下 workspace/） */
  let workDir = $state('')
  let origWorkDir = $state('')
  let savingWorkDir = $state(false)

  /* 托盘常驻（桌面端点关闭 = 最小化到托盘；关窗时实时读取，即改即生效） */
  let closeToTray = $state(false)
  let savingTray = $state(false)

  /* 桌面通知（desktop 壳轮询读取 /api/notifications 与设置；开启后右下角弹系统通知） */
  let desktopNotify = $state(true)
  let notifySound = $state(true)
  let savingNotify = $state(false)

  /* 桌面悬浮球（desktop 壳启动时读取；保存成功后 IPC 通知主进程切显隐，web 端自动跳过） */
  let petEnabled = $state(true)
  let savingPet = $state(false)

  /* 开机自启动（OS 登录项是唯一事实源，不进后端设置；web/Linux/开发态
     拿到 supported:false 就不显示这一行） */
  let autoLaunch = $state(false)
  let autoLaunchOK = $state(false)
  let savingAutoLaunch = $state(false)

  /* 格式化配置文件：把后端全部配置 json 重写成规整结构，损坏的先备份 .bak
     再落默认值——修复手改/断电写坏的配置 */
  let formatting = $state(false)

  /* 调试模式（模型完整输入进日志；后端实时开关，即改即生效） */
  let debugMode = $state(false)
  let savingDebug = $state(false)

  /* 版本检查：结论在 store（启动静默查一次，这里手动查刷新它）——侧栏设置钮
     红点与下方版本区同源；本地仅留手动检查的转圈与失败原因 */
  let checking = $state(false)
  let updErr = $state('')
  const updNewer = $derived(store.updateAvailable)
  const updLatest = $derived(store.updateChecked && !store.updateAvailable)

  async function checkUpdate() {
    checking = true
    updErr = ''
    const r = await store.refreshUpdate()
    if (r.err) updErr = r.err
    checking = false
  }

  /* 单轮最大迭代次数（模型工具循环上限；0 = 默认 64，上限 512，随 Reassemble 生效） */
  let iters = $state<number | ''>('')
  let origIters = $state<number | null>(null)
  let savingIters = $state(false)

  /* 工具结果卸载阈值（字节；超过即卸载到文件只留摘要头，0 = 默认 10240，摘要头随阈值分档封顶 1KB，随 Reassemble 生效） */
  let offload = $state<number | ''>('')
  let origOffload = $state<number | null>(null)
  let savingOffload = $state(false)

  /* 顶栏搜索跳转：滚动到对应分区（消费后清空锚点） */
  $effect(() => {
    const anchor = store.jumpAnchor
    if (!anchor.startsWith('settings:')) return
    store.jumpAnchor = ''
    const target = anchor.slice('settings:'.length)
    if (target === 'paths') showPaths = true
    const el = document.getElementById(`set-${target}`)
    requestAnimationFrame(() => el?.scrollIntoView({ block: 'start', behavior: 'smooth' }))
  })

  /* 输入框直接显示实际生效路径：空配置 = 数据目录下 workspace/，相对路径按
     数据目录解析，与后端 ResolveWorkDir 一致 */
  function resolveWorkDir(spec: string): string {
    const raw = spec.trim()
    if (/^(?:[a-zA-Z]:[\\/]|[\\/])/.test(raw)) return raw
    const base = dataDir.replace(/[\\/]+$/, '')
    if (!base) return raw
    const sep = base.includes('\\') ? '\\' : '/'
    return raw ? `${base}${sep}${raw.replace(/^[.][\\/]/, '')}` : `${base}${sep}workspace`
  }

  onMount(async () => {
    try {
      cfg = await api.appConfig()
      port = cfg.port
      dataDir = cfg.dataDir
      appChanged = false
      coreOffline = false
    } catch {
      restartErr = '配置加载失败（后端不可达）'
      coreOffline = true
    }
    try {
      const st = await api.getSettings()
      percent = st.trimPercent ?? 75
      origPercent = st.trimPercent ?? 75
      const effectiveWorkDir = resolveWorkDir(st.workDir ?? '')
      workDir = effectiveWorkDir
      origWorkDir = effectiveWorkDir
      origExtra = st.systemExtra ?? ''
      closeToTray = st.closeToTray ?? false
      petEnabled = st.petEnabled ?? true
      desktopNotify = st.desktopNotify ?? true
      notifySound = st.notifySound ?? true
      debugMode = st.debugMode ?? false
      /* 0 = 用默认值：直接显示生效值，别让输入框停在 0 */
      const rawIters = st.maxIterations ?? 0
      iters = rawIters > 0 ? rawIters : 64
      origIters = iters
      const rawOffload = st.offloadThreshold ?? 0
      offload = rawOffload > 0 ? rawOffload : 10240
      origOffload = offload
    } catch {
      /* 上下文配置加载失败不阻塞页面 */
    }
    ez?.autolaunch
      ?.get?.()
      .then((r: any) => {
        autoLaunchOK = !!r?.supported
        autoLaunch = !!r?.enabled
      })
      .catch(() => {})
  })

  async function saveTray(v: boolean) {
    savingTray = true
    try {
      await api.saveSettings({ systemExtra: origExtra, closeToTray: v })
      closeToTray = v
    } catch {
      /* 保存失败回滚开关（下次加载以服务端为准） */
    } finally {
      savingTray = false
    }
  }

  async function savePet(v: boolean) {
    savingPet = true
    try {
      await api.saveSettings({ systemExtra: origExtra, petEnabled: v })
      petEnabled = v
      /* 保存成功才切窗口显隐（持久化走上面的直连 core，IPC 只管显示） */
      ez?.pet?.setEnabled?.(v)
    } catch {
      /* 保存失败回滚开关（下次加载以服务端为准） */
    } finally {
      savingPet = false
    }
  }

  async function saveNotify(patch: { desktopNotify?: boolean; notifySound?: boolean }) {
    savingNotify = true
    try {
      await api.saveSettings({ systemExtra: origExtra, ...patch })
      if (patch.desktopNotify !== undefined) desktopNotify = patch.desktopNotify
      if (patch.notifySound !== undefined) notifySound = patch.notifySound
    } catch {
      /* 保存失败回滚开关（下次加载以服务端为准） */
    } finally {
      savingNotify = false
    }
  }

  async function saveDebug(v: boolean) {
    savingDebug = true
    try {
      await api.saveSettings({ systemExtra: origExtra, debugMode: v })
      debugMode = v
    } catch {
      /* 保存失败回滚开关（下次加载以服务端为准） */
    } finally {
      savingDebug = false
    }
  }

  /* 开机自启动：set 回写后的实际状态（企业策略等写不进时如实回落），失败回滚 */
  async function saveAutoLaunch(v: boolean) {
    savingAutoLaunch = true
    try {
      const r = await ez?.autolaunch?.set?.(v)
      if (r) autoLaunch = !!r.enabled
    } catch {
      /* 保持原状态，下次进页面重查 */
    } finally {
      savingAutoLaunch = false
    }
  }

  /* 工作目录选文件夹：桌面壳原生对话框（ExplorerTree 同款），web 端无此按钮 */
  async function pickWorkDir() {
    const picked = await ez?.window?.pickDir?.()
    if (picked) workDir = picked.replaceAll('\\', '/')
  }

  /* 格式化：清空数据目录的全部配置、会话与数据，恢复首次运行状态（不可恢复） */
  async function formatConfig() {
    const ok = confirm(
      '格式化会删除数据目录下的全部内容：所有配置、会话、记忆、上传、快应用与工作区，并恢复首次运行状态。\n\n端口与数据目录位置会保留（否则本页立即失联）；此操作不可恢复，确定继续？',
    )
    if (!ok) return
    formatting = true
    try {
      const res = await api.formatAll()
      /* 配置回到默认（悬浮球默认开）：桌面壳的显隐随之复位 */
      ez?.pet?.setEnabled?.(true)
      store.showToast('正在格式化并重启服务…')
      if (!(await followNewGeneration(res))) {
        store.showToast('格式化已完成，但等待新服务超时，请手动刷新页面', 'err')
      }
    } catch (e) {
      store.showToast(`格式化失败：${e instanceof Error ? e.message : String(e)}`, 'err')
    } finally {
      formatting = false
    }
  }

  function checkChanged() {
    appChanged = !!cfg && String(port) !== String(cfg.port)
  }

  async function saveThreshold() {
    savingThreshold = true
    try {
      // systemExtra 回传原值：保存接口是整体语义，缺省会清空
      await api.saveSettings({
        systemExtra: origExtra,
        trimPercent: Math.min(Math.max(Number(percent) || 0, 0), 100),
      })
      origPercent = Math.min(Math.max(Number(percent) || 0, 0), 100)
      store.showToast('已保存（下一轮对话生效）')
    } catch (e) {
      store.showToast(`保存失败：${e instanceof Error ? e.message : String(e)}`, 'err')
    } finally {
      savingThreshold = false
    }
  }

  async function saveIters() {
    savingIters = true
    try {
      const v = Math.min(Math.max(Number(iters) || 0, 0), 512)
      await api.saveSettings({ systemExtra: origExtra, maxIterations: v })
      iters = v
      origIters = v
      store.showToast('已保存（下个对话轮生效）')
    } catch (e) {
      store.showToast(`保存失败：${e instanceof Error ? e.message : String(e)}`, 'err')
    } finally {
      savingIters = false
    }
  }

  async function saveOffload() {
    savingOffload = true
    try {
      const v = Math.min(Math.max(Number(offload) || 0, 0), 1048576)
      await api.saveSettings({ systemExtra: origExtra, offloadThreshold: v })
      offload = v
      origOffload = v
      store.showToast('已保存（下一轮对话生效）')
    } catch (e) {
      store.showToast(`保存失败：${e instanceof Error ? e.message : String(e)}`, 'err')
    } finally {
      savingOffload = false
    }
  }

  async function saveWorkDir() {
    savingWorkDir = true
    try {
      await api.saveSettings({ systemExtra: origExtra, workDir: workDir.trim() })
      origWorkDir = workDir.trim()
      store.showToast('已保存（下一轮对话生效）')
    } catch (e) {
      store.showToast(`保存失败：${e instanceof Error ? e.message : String(e)}`, 'err')
    } finally {
      savingWorkDir = false
    }
  }

  /* 换代（重启/格式化共用）：轮询 health.boot，新代就绪后刷新或跳转。
     返回 false = 超时未就绪，由调用方给提示。 */
  async function followNewGeneration(res: { url: string; boot: number }): Promise<boolean> {
    for (let i = 0; i < 120; i++) {
      await new Promise((r) => setTimeout(r, 500))
      try {
        const h = await api.appHealth(res.url)
        if (h.boot !== res.boot) continue
        if (res.url === location.origin) location.reload()
        else {
          /* 换端口 = 换 origin：localStorage 里的令牌不复用（令牌只在请求头
             里走，不进 URL）。cookie 按 host 生效，同 host 的只读请求仍通；
             写接口会 401，登录门随即让用户重新登录 */
          const q = new URLSearchParams()
          if (new URLSearchParams(location.search).has('desktop')) q.set('desktop', '1')
          const qs = q.toString()
          location.assign(`${res.url}/${qs ? `?${qs}` : ''}`)
        }
        return true
      } catch {
        /* 新代未就绪，继续轮询 */
      }
    }
    return false
  }

  async function restartApp() {
    restarting = true
    restartErr = ''
    try {
      const req: { port?: number } = {}
      if (String(port) !== String(cfg?.port)) req.port = Number(port)
      const res = await api.appRestart(req)
      if (!(await followNewGeneration(res))) restartErr = '等待新服务超时，请手动刷新页面'
    } catch (e) {
      restartErr = e instanceof Error ? e.message : String(e)
    } finally {
      restarting = false
    }
  }

  /* 运行时长只做展示，页面停留久了会偏旧；进程状态以每次进入设置页为准 */
  function fmtUptime(iso: string): string {
    const ms = Date.now() - Date.parse(iso)
    if (!Number.isFinite(ms) || ms < 0) return '—'
    const min = Math.floor(ms / 60000)
    if (min < 1) return '刚刚'
    if (min < 60) return `${min} 分钟`
    const h = Math.floor(min / 60)
    if (h < 24) return `${h} 小时 ${min % 60} 分`
    return `${Math.floor(h / 24)} 天 ${h % 24} 小时`
  }

  async function restartCore() {
    if (!ez?.core) return
    coreBusy = true
    const r = await ez.core.restart()
    if (r?.ok) location.reload()
    else {
      coreBusy = false
      store.showToast(`重启失败：${r?.error || '未知错误'}`, 'err')
    }
  }

  async function stopCore() {
    if (!ez?.core) return
    if (!confirm('停止后本页立即失去连接；需要点击「启动 core」或重开桌面端才能恢复。确定停止？')) return
    coreBusy = true
    const r = await ez.core.stop()
    coreBusy = false
    if (r?.ok) {
      coreStopped = true
      store.showToast('core 已停止')
    } else {
      store.showToast(`停止失败：${r?.error || '未知错误'}`, 'err')
    }
  }

  async function startCore() {
    if (!ez?.core) return
    coreBusy = true
    const r = await ez.core.start()
    if (r?.ok) location.reload()
    else {
      coreBusy = false
      store.showToast(`启动失败：${r?.error || '未知错误'}`, 'err')
    }
  }
</script>

<div class="page">
  <h1>设置</h1>

  <section id="set-core">
    <h2 title="core 是本机常驻服务：重启/停止作用于整个进程，会断开当前页面；网页端没有拉起进程的能力，只能用桌面端或命令行启停。">core 运行状态</h2>
    <div class="corerow">
      <span class="corestate" class:down={coreStopped || coreOffline}>
        <i></i>
        {coreStopped ? '已停止' : coreOffline ? '未连接' : '运行中'}
      </span>
      {#if cfg && !coreStopped && !coreOffline}
        <span class="coredetail">
          {cfg.version} · 127.0.0.1:{cfg.port} · PID {cfg.pid} · 已运行
          {fmtUptime(cfg.startedAt)}
        </span>
      {/if}
    </div>
    {#if coreStopped || coreOffline}
      {#if ez?.core}
        <button class="primary" disabled={coreBusy} onclick={startCore}>
          {coreBusy ? '启动中…' : coreStopped ? '启动 core' : '重新连接'}
        </button>
      {/if}
    {:else if ez?.core}
      <div class="coreacts">
        <button class="ghost" disabled={coreBusy} onclick={restartCore} title="重启整个 core 进程（会加载新构建的二进制），页面短暂断开后自动刷新">
          {coreBusy ? '处理中…' : '重启 core'}
        </button>
        <button class="ghost danger" disabled={coreBusy} onclick={stopCore}>停止 core</button>
      </div>
    {:else}
      <button class="ghost" disabled={restarting} onclick={restartApp}>
        {restarting ? '重启中…' : '重启服务'}
      </button>
    {/if}
  </section>

  <section id="set-server">
    <h2 title="端口是启动期配置，修改后需点「应用并重启」换代（进程内完成）；其余设置保存即生效，无需重启。监听一律 127.0.0.1 仅本机。数据目录挪盘：手改 ezharness.json 的 dataDir 后重启应用。">服务端配置</h2>
    <div class="grid2">
      <label class="field">
        <span>端口</span>
        <input type="number" bind:value={port} oninput={checkChanged} min="1" max="65535" />
      </label>
    </div>
    <button class="primary" disabled={restarting || !appChanged} onclick={restartApp}>
      {restarting ? '重启中…' : '应用并重启'}
    </button>
    {#if restartErr}
      <p class="err">{restartErr}</p>
    {/if}
  </section>

  <section id="set-context">
    <h2 title="上下文整理水位 = 模型上下文窗口 × 百分比：模型调用的 prompt tokens 超过即自动整理（早期对话就地折叠为摘要，立即生效，会话不变），换模型自动适配 （如 128K 窗口 × 75% = 96000）；0 表示关闭自动整理（模型仍可主动调用 trim_context 工具）。话题归档（总结归档开新会话）请用分支面板的「归档」按钮。">上下文管理</h2>
    <label class="field">
      <span>整理水位（%）</span>
      <input type="number" bind:value={percent} min="0" max="100" />
    </label>
    <button
      class="primary"
      disabled={savingThreshold || Number(percent) === origPercent}
      onclick={saveThreshold}
    >
      {savingThreshold ? '保存中…' : '保存水位'}
    </button>
    <label class="field">
      <span title="0 = 默认 64，上限 512">单轮最大迭代次数</span>
      <input type="number" bind:value={iters} min="0" max="512" />
    </label>
    <button
      class="primary"
      disabled={savingIters || Number(iters) === origIters}
      onclick={saveIters}
    >
      {savingIters ? '保存中…' : '保存迭代次数'}
    </button>
    <label class="field">
      <span title="超过即卸载到文件、上下文只留摘要头；0 = 默认 10240，上限 1MB；摘要头随阈值放宽但封顶 1KB">工具结果卸载阈值/字节</span>
      <input type="number" bind:value={offload} min="0" max="1048576" />
    </label>
    <button
      class="primary"
      disabled={savingOffload || Number(offload) === origOffload}
      onclick={saveOffload}
    >
      {savingOffload ? '保存中…' : '保存卸载阈值'}
    </button>
  </section>

  <section id="set-workdir">
    <h2 title="terminal 命令默认执行目录，模型草稿与命令产物落这里；空 = 数据目录下 workspace/，相对路径按数据目录解析，保存时目录不存在会自动创建。">工作目录</h2>
    <div class="grid2">
      <label class="field wide">
        <span>工作目录路径</span>
        <span class="tokenRow">
          <input type="text" bind:value={workDir} placeholder="空 = 数据目录下 workspace/" />
          {#if ez?.window?.pickDir}
            <button onclick={pickWorkDir} title="系统文件夹选择框">选择…</button>
          {/if}
        </span>
      </label>
    </div>
    <button
      class="primary"
      disabled={savingWorkDir || workDir.trim() === origWorkDir}
      onclick={saveWorkDir}
    >
      {savingWorkDir ? '保存中…' : '保存'}
    </button>
  </section>

  <section id="set-display">
    <h2 title="只影响前端怎么画时间线，不改对话数据；即时生效，刷新后保持。">对话显示</h2>
    {#each TIMELINE_MODES as m (m.key)}
      <label class="switch-row" title={m.desc}>
        <span>{m.label}</span>
        <input
          type="radio"
          name="timelineMode"
          checked={timelineMode.current === m.key}
          onchange={() => setTimelineMode(m.key)}
        />
      </label>
    {/each}
  </section>

  <section id="set-window">
    <h2 title="托盘常驻：点关闭 = 隐藏窗口到托盘（后端继续运行），从托盘图标恢复或退出；变更即时生效。悬浮球右键可关闭，关闭后在此重新开启。">桌面窗口</h2>
    <label class="switch-row">
      <span>关闭时最小化到托盘</span>
      <input
        type="checkbox"
        checked={closeToTray}
        disabled={savingTray}
        onchange={(e) => saveTray((e.currentTarget as HTMLInputElement).checked)}
      />
    </label>
    <label class="switch-row">
      <span>桌面悬浮球</span>
      <input
        type="checkbox"
        checked={petEnabled}
        disabled={savingPet}
        onchange={(e) => savePet((e.currentTarget as HTMLInputElement).checked)}
      />
    </label>
    {#if autoLaunchOK}
      <label class="switch-row">
        <span>开机自启动</span>
        <input
          type="checkbox"
          checked={autoLaunch}
          disabled={savingAutoLaunch}
          onchange={(e) => saveAutoLaunch((e.currentTarget as HTMLInputElement).checked)}
        />
      </label>
    {/if}
  </section>

  <section id="set-notify">
    <h2 title="桌面通知：有新的待处理请求（工具审批 / 提问 / 计划确认 / 电脑操作 / 接管请求等）时，在屏幕右下角弹系统通知；点击通知回到主窗口。仅桌面端生效。">桌面通知</h2>
    <label class="switch-row" title="开启后右下角弹系统通知">
      <span>桌面通知提醒</span>
      <input
        type="checkbox"
        checked={desktopNotify}
        disabled={savingNotify}
        onchange={(e) => saveNotify({ desktopNotify: (e.currentTarget as HTMLInputElement).checked })}
      />
    </label>
    {#if desktopNotify}
      <div class="sub-config">
        <label class="switch-row sub" title="弹出通知时播放系统提示音">
          <span>提示音</span>
          <input
            type="checkbox"
            checked={notifySound}
            disabled={savingNotify}
            onchange={(e) => saveNotify({ notifySound: (e.currentTarget as HTMLInputElement).checked })}
          />
        </label>
      </div>
    {/if}
  </section>

  <section id="set-debug">
    <h2 title="调试模式：把每次发给模型的完整输入（消息 + 工具清单）写进 data/logs/core-日期.log，排查上下文问题用；关闭时日志不记模型输入。dev.bat 启动时默认开启。">调试</h2>
    <label class="switch-row">
      <span>模型输入进日志</span>
      <input
        type="checkbox"
        checked={debugMode}
        disabled={savingDebug}
        onchange={(e) => saveDebug((e.currentTarget as HTMLInputElement).checked)}
      />
    </label>
  </section>

  <section id="set-update">
    <h2 class:dot={!!updNewer} title="启动时自动检查一次，也可手动检查 GitHub 最新 release；只报版本与发布页入口，下载安装仍在发布页完成，应用内不自动更新。">
      版本与更新
      {#if updNewer}<i class="updot"></i>{/if}
    </h2>
    <div class="updaterow">
      <span class="ver">
        <i>ezharness-{pkg.version}</i>
        {#if updNewer}
          <b class="state new">发现新版本 {updNewer.latest}</b>
        {:else if updLatest}
          <b class="state ok">✓ 已是最新</b>
        {/if}
      </span>
      <span class="actions">
        {#if updNewer}
          <a class="dl" href={updNewer.url} target="_blank" rel="noreferrer">前往下载</a>
        {/if}
        <button class="check" onclick={() => void checkUpdate()} disabled={checking}>
          {#if checking}<i class="spin"></i>{/if}
          {checking ? '检查中…' : '检查更新'}
        </button>
      </span>
    </div>
    {#if updErr}
      <p class="err">检查失败：{updErr}</p>
    {/if}
  </section>

  <section id="set-paths">
    <button
      class="fold"
      title="ezharness 不用数据库——所有数据就是数据目录下的一堆文件，改坏了删掉对应文件即可复位。"
      onclick={() => (showPaths = !showPaths)}
    >
      数据文件位置
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" class:open={showPaths}>
        <path d="M9 6l6 6-6 6" />
      </svg>
    </button>
        {#if showPaths}
      <div class="paths">
        {#if cfg}
          {#each cfg.paths as p (p.file)}
            <div class="path-row">
              <span class="label">{p.label}<i>{p.file}</i></span>
              <span class="value">{p.path}</span>
            </div>
          {/each}
          <div class="path-row">
            <span class="label">长期记忆<i>memory/longterm</i></span>
            <span class="value">{cfg.memory.longterm}</span>
          </div>
          <div class="path-row">
            <span class="label">技能<i>memory/skills</i></span>
            <span class="value">{cfg.memory.skills}</span>
          </div>
          <div class="path-row">
            <span class="label">会话<i>sessions/</i></span>
            <span class="value">{cfg.memory.topics}</span>
          </div>
        {:else}
          <div class="path-row pending">
            <span>—</span>
          </div>
        {/if}
      </div>
      <div class="fixbar">
        <span class="fixtext">
          <b>格式化（清空全部数据）</b>
          <i>删除数据目录下的全部内容：配置、会话、记忆、上传、快应用与工作区，恢复首次运行状态；不可恢复（端口与数据目录位置保留）</i>
        </span>
        <button class="ghost danger" onclick={formatConfig} disabled={formatting}>
          {formatting ? '格式化中…' : '格式化'}
        </button>
      </div>
    {/if}
  </section>
</div>

<style>

  h1 {
    font-size: var(--font-size-page);
    font-weight: 700;
  }
  section {
    display: flex;
    flex-direction: column;
    gap: 12px;
    scroll-margin-top: 28px;
  }
  h2 {
    font-size: var(--font-size-section);
    font-weight: 600;
    color: var(--muted);
  }
  /* 有新版本：标题旁红点（与侧栏设置钮红点同源同款） */
  h2.dot {
    position: relative;
    color: var(--fg);
  }
  .updot {
    position: absolute;
    top: -1px;
    margin-left: 6px;
    width: 7px;
    height: 7px;
    border-radius: 50%;
    background: #e74c3c;
  }
  .err {
    font-size: var(--font-size-ui);
    color: var(--danger);
  }
  /* 版本检查行：与开关行同款 bordered 行——左版本号+状态，右操作；
     「前往下载」实底主按钮、「检查更新」细边次按钮 */
  .updaterow {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 16px;
    border: 1px solid var(--line);
    border-radius: 10px;
    padding: 10px 14px;
  }
  .ver {
    display: inline-flex;
    align-items: baseline;
    gap: 10px;
    min-width: 0;
  }
  .ver i {
    font-family: var(--font-mono);
    font-style: normal;
    font-size: var(--font-size-section);
    color: var(--fg);
  }
  .state {
    font-size: var(--font-size-small);
    font-weight: 600;
    white-space: nowrap;
  }
  .state.ok {
    color: var(--muted);
  }
  .state.new {
    color: #f0883e;
  }
  .actions {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    flex: none;
  }
  .check {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    border: 1px solid var(--line-strong);
    border-radius: 8px;
    padding: 6px 14px;
    font-size: var(--font-size-ui);
    line-height: 1.35;
    color: var(--fg);
    transition:
      border-color var(--dur-fast) var(--ease-out),
      background var(--dur-fast) var(--ease-out);
  }
  .check:not(:disabled):hover {
    background: var(--bg-soft);
  }
  .check:disabled {
    cursor: default;
  }
  /* 手动检查转圈：与 ToolBlock 同款 spinner */
  .spin {
    flex: none;
    width: 10px;
    height: 10px;
    border: 1.5px solid color-mix(in srgb, var(--fg) 25%, transparent);
    border-top-color: var(--fg);
    border-radius: 50%;
    animation: spin 0.8s linear infinite;
  }
  @keyframes spin {
    to {
      transform: rotate(1turn);
    }
  }
  .dl {
    display: inline-flex;
    align-items: center;
    border: 1px solid var(--line-strong);
    border-radius: 8px;
    padding: 6px 14px;
    font-size: var(--font-size-ui);
    line-height: 1.35;
    font-weight: 500;
    background: var(--bg-invert);
    color: var(--fg-invert);
    text-decoration: none;
  }
  /* core 状态行：状态点 + 进程信息，操作按钮在下一行 */
  .corerow {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px 14px;
    border: 1px solid var(--line);
    border-radius: 10px;
    padding: 10px 14px;
  }
  .corestate {
    display: inline-flex;
    align-items: center;
    gap: 7px;
    flex: none;
    font-size: var(--font-size-section);
    font-weight: 600;
  }
  .corestate i {
    width: 7px;
    height: 7px;
    border-radius: 50%;
    background: #3fb950;
  }
  .corestate.down i {
    background: var(--danger);
  }
  .coredetail {
    min-width: 0;
    font-family: var(--font-mono);
    font-size: var(--font-size-ui);
    color: var(--muted);
    overflow-wrap: anywhere;
  }
  .coreacts {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .grid2 {
    display: grid;
    grid-template-columns: 1fr 1.6fr;
    gap: 12px;
  }
  .field.wide {
    grid-column: 1 / -1;
  }
  .switch-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 16px;
    font-size: var(--font-size-section);
    color: var(--fg);
    border: 1px solid var(--line);
    border-radius: 10px;
    padding: 10px 14px;
    cursor: pointer;
  }
  .switch-row input {
    width: 16px;
    height: 16px;
    accent-color: var(--bg-invert);
    cursor: pointer;
  }
  /* 展开的子配置（如桌面通知开启后的提示音）：缩进 + 左侧竖线，从属于上一行 */
  .sub-config {
    display: flex;
    flex-direction: column;
    gap: 8px;
    margin-left: 14px;
    padding-left: 14px;
    border-left: 2px solid var(--line);
  }
  .switch-row.sub {
    padding: 8px 12px;
    font-size: var(--font-size-ui);
  }
  .field {
    display: flex;
    flex-direction: column;
    gap: 5px;
    font-size: var(--font-size-ui);
    color: var(--muted);
  }
  .tokenRow {
    display: flex;
    gap: 8px;
    align-items: stretch;
  }
  .tokenRow input {
    flex: 1;
    min-width: 0;
    user-select: text;
  }
  /* 行内小按钮（复制/重置/选择…）：与输入框同高的描边按钮，别只剩裸文字 */
  .tokenRow button {
    flex: none;
    border: 1px solid var(--line-strong);
    border-radius: 8px;
    background: var(--bg);
    color: var(--fg);
    padding: 0 14px;
    font-size: var(--font-size-section);
    transition: background var(--dur-fast) var(--ease-out);
  }
  .tokenRow button:hover:not(:disabled) {
    background: var(--bg-soft);
  }
  input {
    border: 1px solid var(--line);
    border-radius: 8px;
    padding: 8px 10px;
    font-family: var(--font-mono);
    font-size: var(--font-size-section);
    outline: none;
    background: var(--bg);
    color: var(--fg);
    transition: border-color var(--dur-fast) var(--ease-out);
  }
  input:focus {
    border-color: var(--line-strong);
  }
  .primary {
    align-self: flex-start;
    border: 1px solid var(--line-strong);
    background: var(--bg-invert);
    color: var(--fg-invert);
    border-radius: 8px;
    padding: 8px 18px;
    font-size: var(--font-size-section);
    font-weight: 500;
  }
  .fold {
    display: flex;
    align-items: center;
    gap: 6px;
    border: none;
    background: transparent;
    padding: 0;
    font-size: var(--font-size-section);
    font-weight: 700;
    color: var(--muted);
  }
  .fold svg {
    width: 13px;
    height: 13px;
    transition: transform var(--dur-fast) var(--ease-out);
  }
  .fold svg.open {
    transform: rotate(90deg);
  }
  .paths {
    display: flex;
    flex-direction: column;
    border: 1px solid var(--line);
    border-radius: 12px;
    overflow: hidden;
  }
  /* 格式化配置文件行：左侧说明、右侧描边按钮（与版本检查行同款 bordered 行） */
  .fixbar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 16px;
    border: 1px solid var(--line);
    border-radius: 12px;
    padding: 10px 14px;
  }
  .fixtext {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }
  .fixtext b {
    font-size: var(--font-size-section);
    font-weight: 600;
  }
  .fixtext i {
    font-style: normal;
    font-size: var(--font-size-ui);
    color: var(--muted);
  }
  .ghost {
    flex: none;
    border: 1px solid var(--line-strong);
    border-radius: 8px;
    background: transparent;
    color: var(--fg);
    padding: 6px 14px;
    font-size: var(--font-size-section);
    transition: background var(--dur-fast) var(--ease-out);
  }
  .ghost:hover:not(:disabled) {
    background: var(--bg-soft);
  }
  .ghost:disabled {
    opacity: 0.5;
    cursor: default;
  }
  /* 不可恢复的破坏性操作：红色描边 */
  .ghost.danger {
    border-color: color-mix(in srgb, var(--danger) 45%, var(--line));
    color: var(--danger);
  }
  .ghost.danger:hover:not(:disabled) {
    background: color-mix(in srgb, var(--danger) 8%, transparent);
  }
  .path-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 20px;
    padding: 10px 14px;
  }
  .path-row + .path-row {
    border-top: 1px solid var(--line);
  }
  .label {
    display: flex;
    flex-direction: column;
    font-size: var(--font-size-ui);
    color: var(--fg);
    white-space: nowrap;
  }
  .label i {
    font-style: normal;
    font-family: var(--font-mono);
    font-size: var(--font-size-small);
    color: var(--faint);
  }
  .value {
    font-family: var(--font-mono);
    font-size: var(--font-size-ui);
    color: var(--muted);
    text-align: right;
    overflow-wrap: anywhere;
  }
  .pending {
    padding: 18px 14px;
    font-size: var(--font-size-ui);
    color: var(--faint);
    font-family: var(--font-mono);
  }
</style>
