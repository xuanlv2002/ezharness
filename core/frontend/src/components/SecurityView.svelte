<script lang="ts">
  import { onMount } from 'svelte'
  import { api, type ApproveLevel, type AuthSession, type OpenapiAuditEntry, type OpenapiToken } from '../lib/api'
  import { store } from '../lib/store.svelte'

  /* 安全：agent 操作管控（一行一策略，键=工具名或"工具名:action"；三类名单 + 档位），保存即时生效 */
  type Level = ApproveLevel
  type ListKind = 'command' | 'path' | 'mcpTool'

  const LABELS: Record<Level, string> = { ask: '审批', black: '黑名单', white: '白名单', auto: '免审' }
  const FULL: Record<Level, string> = {
    ask: '每次审批',
    black: '黑名单审批：名单外的操作直接放行',
    white: '白名单免审：仅名单内的操作放行',
    auto: '全部免审',
  }
  const listMeta: Record<ListKind, { label: string; ph: string }> = {
    command: { label: '命令词（白名单=前缀放行，黑名单=包含拦审）', ph: 'git status' },
    path: { label: '路径前缀（命中即免审）', ph: 'C:/Users/me/projects' },
    mcpTool: { label: 'server 或 server.tool', ph: 'github.create_issue' },
  }

  /* 档位可用集与名单类型都来自接口给的配置项定义（listKind），不在前端按 key
     硬编码——否则新增工具/动作时这里漏一个，它在安全页上就配不了对应档位。 */
  function levelsOf(kind: ListKind | undefined): Level[] {
    if (kind === 'path') return ['ask', 'white', 'auto']
    if (kind === 'command' || kind === 'mcpTool') return ['ask', 'black', 'white', 'auto']
    return ['ask', 'auto']
  }
  const baseOf = (key: string) => key.split(':')[0]

  /* 一行 = 一条配置项定义 + 它当前的值（用户改过用用户的，没改过用默认） */
  interface RuleRow {
    key: string
    desc: string
    listKind: ListKind | undefined
    level: Level
    list: string[]
  }

  /* 分组展示：文件 / 终端 / 浏览器 / MCP / 系统自带（未知工具归系统自带） */
  const GROUPS: { key: string; label: string; desc: string }[] = [
    { key: 'file', label: '文件工具', desc: '读写与编辑本机文件' },
    { key: 'term', label: '终端工具', desc: '一次性命令与共享终端' },
    { key: 'browser', label: '浏览器工具', desc: '共享浏览器操控' },
    { key: 'media', label: '多媒体工具', desc: '图片 / 语音 / 视频生成与任务查询' },
    { key: 'mcp', label: 'MCP 工具', desc: '外部 MCP server 提供的工具' },
    { key: 'system', label: '系统自带工具', desc: '分身 / 快应用等内置能力' },
  ]

  function groupOf(key: string): string {
    const base = baseOf(key)
    if (base === 'grep' || /^(read|write|edit)_file$/.test(base)) return 'file'
    if (base === 'terminal' || base.startsWith('term_')) return 'term'
    if (base.startsWith('browser_')) return 'browser'
    if (base === 'media') return 'media'
    if (base.startsWith('mcp')) return 'mcp'
    return 'system'
  }

  let rules = $state<RuleRow[]>([])
  let loaded = $state(false)
  let saving = $state(false)
  let newList = $state<Record<string, string>>({})
  /* 电脑操作（computer use）全局允许应用：会话总开关打开后，名单内的应用
     无需确认卡即可操作；名单外的由模型调 request_compute_use 申请，同意后只进本会话白名单 */
  let cuaApps = $state<string[]>([])
  let newCuaApp = $state('')

  const hasList = (lv: Level) => lv === 'black' || lv === 'white'

  onMount(async () => {
    await reload()
  })

  /* reload 重新拉配置项与值——保存时遇到 skipped（旧项）后用它把失效项从界面移除 */
  async function reload() {
    try {
      /* 配置项来自代码（接口给全集 + 默认值 + 顺序），值来自文件（只有改过的项）。
         老用户的文件里没有某个新项 → 它照样在这里出现，值是代码默认。 */
      const { items, values, cuaAllowedApps } = await api.getSecurity()
      rules = [...items]
        .sort((a, b) => a.order - b.order)
        .map((it) => {
          const v = values[it.key]
          return {
            key: it.key,
            desc: it.desc,
            listKind: it.listKind || undefined,
            level: v?.level ?? it.defaultLevel,
            list: v?.list ?? it.defaultList ?? [],
          }
        })
      cuaApps = [...(cuaAllowedApps ?? [])]
    } catch {
      store.showToast('策略加载失败（后端不可达）', 'err')
    }
    loaded = true
    void loadCreds()
  }

  /* ---- 凭证管理：OpenAPI 令牌 / 登录会话 / 审计 ---- */
  let oaTokens = $state<OpenapiToken[]>([])
  let sessions = $state<AuthSession[]>([])
  let audit = $state<OpenapiAuditEntry[]>([])
  const LIST_PREVIEW = 5
  let sessionsExpanded = $state(false)
  const visibleSessions = $derived(sessionsExpanded ? sessions : sessions.slice(0, LIST_PREVIEW))
  let auditExpanded = $state(false)
  const visibleAudit = $derived(auditExpanded ? audit : audit.slice(0, LIST_PREVIEW))
  let newOaName = $state('')
  let creatingOa = $state(false)

  async function loadCreds(): Promise<void> {
    try {
      const [t, s, a] = await Promise.all([api.openapiTokens(), api.authSessions(), api.openapiAudit()])
      oaTokens = [...t.tokens].reverse()
      sessions = [...s.sessions].reverse()
      audit = a.entries
    } catch {
      store.showToast('凭证信息加载失败', 'err')
    }
  }

  async function createOa(): Promise<void> {
    if (creatingOa) return
    creatingOa = true
    try {
      await api.createOpenapiToken(newOaName.trim())
      newOaName = ''
      await loadCreds()
    } catch (e) {
      store.showToast(`生成失败：${(e as Error).message}`, 'err')
    } finally {
      creatingOa = false
    }
  }

  async function revokeOa(id: string): Promise<void> {
    try {
      await api.revokeOpenapiToken(id)
      await loadCreds()
    } catch (e) {
      store.showToast(`吊销失败：${(e as Error).message}`, 'err')
    }
  }

  async function revokeSession(id: string): Promise<void> {
    try {
      await api.revokeSession(id)
      await loadCreds()
    } catch (e) {
      store.showToast(`吊销失败：${(e as Error).message}`, 'err')
    }
  }

  let copiedOa = $state('')

  async function copyText(val: string, mark: string): Promise<void> {
    try {
      await navigator.clipboard.writeText(val)
      copiedOa = mark
      setTimeout(() => (copiedOa = ''), 1500)
      store.showToast('已复制')
    } catch {
      store.showToast('复制失败：剪贴板不可用', 'err')
    }
  }

  const CLIENT_LABELS: Record<string, string> = { desktop: '桌面端', web: '浏览器', cli: '终端' }
  function clientLabel(name: string): string {
    return CLIENT_LABELS[name] || name || '未知端'
  }

  const fmtTime = (iso: string) => {
    const d = new Date(iso)
    return Number.isNaN(d.getTime()) ? iso : d.toLocaleString('zh-CN', { hour12: false })
  }

  /* save 自动保存（档位/名单变更即时提交）。 */
  async function save() {
    if (!rules.length) return
    saving = true
    try {
      /* 只提交值：{"工具名[:动作]": {level, list}}。后端算出与默认的差异落盘 */
      const values: Record<string, { level: Level; list?: string[] }> = {}
      for (const { key, level, list } of rules) values[key] = list.length ? { level, list } : { level }
      const res = await api.saveSecurity(values, cuaApps)
      /* skipped 非空 = 提交里有已不存在的项（旧页面/旧缓存）。保存本身已成功，
         但要告知用户那几项被跳过了，否则他以为改了、实际没存 */
      if (res.skipped?.length) {
        store.showToast(
          `已保存；以下项已失效并被跳过（页面可能已过期）：${res.skipped.join('、')}`,
          'err',
        )
        await reload() // 刷新清单，把失效项从界面移除
      } else {
        store.showToast('已保存，即时生效')
      }
    } catch (e) {
      store.showToast(`保存失败：${(e as Error).message}`, 'err')
    } finally {
      saving = false
    }
  }

  function setRule(r: RuleRow, lv: Level) {
    r.level = lv
    void save()
  }

  /* 合并式工具（term_action / browser_action）的逐 action 行折叠在工具行里 */
  const TOOL_LEVELS: Level[] = ['ask', 'auto']
  let expanded = $state<Record<string, boolean>>({})
  function toggleSection(base: string) {
    expanded[base] = !expanded[base]
  }
  /* 工具级一键：把该工具所有 action 设成同一档（只改允许该档的项） */
  function setAll(rows: RuleRow[], lv: Level) {
    for (const r of rows) if (levelsOf(r.listKind).includes(lv)) r.level = lv
    void save()
  }
  /* 全部 action 同档时返回该档，否则空（工具行两个按钮都不点亮） */
  function sharedLevel(rows: RuleRow[]): Level | '' {
    return rows.every((r) => r.level === rows[0].level) ? rows[0].level : ''
  }
  interface Section {
    base: string
    simple?: RuleRow
    rows?: RuleRow[]
  }
  /* 把一组规则切成"段落"：普通工具一段一行；合并式工具一段含它全部 action 行 */
  function sectionsOf(rs: RuleRow[]): Section[] {
    const out: Section[] = []
    const byBase: Record<string, Section> = {}
    for (const r of rs) {
      if (!r.key.includes(':')) {
        out.push({ base: r.key, simple: r })
        continue
      }
      const base = baseOf(r.key)
      if (!byBase[base]) {
        byBase[base] = { base, rows: [] }
        out.push(byBase[base])
      }
      byBase[base].rows!.push(r)
    }
    return out
  }

  function addEntry(r: RuleRow) {
    const v = (newList[r.key] || '').trim()
    if (v && !r.list.includes(v)) r.list = [...r.list, v]
    newList[r.key] = ''
    void save()
  }

  function removeEntry(r: RuleRow, entry: string) {
    r.list = r.list.filter((x) => x !== entry)
    void save()
  }

  function addCuaApp() {
    const v = newCuaApp.trim().toLowerCase()
    if (v && !cuaApps.includes(v)) cuaApps = [...cuaApps, v]
    newCuaApp = ''
    void save()
  }

  function removeCuaApp(entry: string) {
    cuaApps = cuaApps.filter((x) => x !== entry)
    void save()
  }
</script>

<!-- 名单编辑框（终端命令 / 文件路径 / mcp 共用） -->
{#snippet listEditor(r: RuleRow)}
  {@const kind = r.listKind ?? 'command'}
  <div
    class="list-edit"
    title={`${r.level === 'black' ? '黑名单' : '白名单'}（${listMeta[kind].label}）——${r.level === 'black' ? '命中才审批' : '命中即放行'}`}
  >
    <div class="chips">
      {#each r.list as entry (entry)}
        <span class="chip">
          {entry}
          <button class="chip-x" onclick={() => removeEntry(r, entry)} title="移除">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round">
              <path d="M6 6l12 12M18 6L6 18" />
            </svg>
          </button>
        </span>
      {/each}
      <span class="chip-add">
        <input
          type="text"
          placeholder={listMeta[kind].ph}
          bind:value={newList[r.key]}
          onkeydown={(e) => {
            if (e.key === 'Enter') {
              e.preventDefault()
              addEntry(r)
            }
          }}
        />
        <button class="add-btn" onclick={() => addEntry(r)} disabled={!(newList[r.key] || '').trim()}>添加</button>
      </span>
    </div>
  </div>
{/snippet}

<!-- 一条策略行（sub = 折叠在工具行下的逐 action 行） -->
{#snippet ruleRow(r: RuleRow, label: string, sub: boolean)}
  <div class="rule-wrap" class:sub>
    <div class="rule">
      <div class="info">
        <span class="name">{label}</span>
        {#if r.desc}
          <span class="desc">{r.desc}</span>
        {/if}
      </div>
      <div class="seg" role="radiogroup" aria-label={r.key}>
        {#each levelsOf(r.listKind) as lv (lv)}
          <button class="seg-btn" class:active={r.level === lv} onclick={() => setRule(r, lv)} title={FULL[lv]}>{LABELS[lv]}</button>
        {/each}
      </div>
    </div>
    {#if r.listKind && hasList(r.level)}
      {@render listEditor(r)}
    {/if}
  </div>
{/snippet}

<div class="page">
  <h1>安全</h1>

  <section>
    <div class="section-head">
      <div>
        <h2
          title="多数工具两档：每次审批 / 全部免审。终端命令与 MCP 可配黑白名单（白名单按前缀命中放行，黑名单按包含命中拦下审批）；写文件可配路径前缀白名单。合并式工具（term_action、browser_action）先展开逐 action 单独配档，也可以直接用工具行右边的「全部审批 / 全部免审」一键定。变更自动保存。"
          >工具审批策略</h2
        >
        <p class="section-desc">决定 agent 哪些操作要先征得同意；改动即时保存。</p>
      </div>
      {#if saving}
        <span class="saving">保存中…</span>
      {/if}
    </div>
    {#if !loaded}
      <p class="hint">加载中…</p>
    {:else if !rules.length}
      <p class="hint">策略为空（后端将按内置默认执行：未配置工具一律审批）。</p>
    {:else}
      {#each GROUPS as g (g.key)}
        {@const groupRules = rules.filter((r) => groupOf(r.key) === g.key)}
        {#if groupRules.length}
          <div class="group">
            <div class="group-head">
              <h3 title={g.desc}>{g.label}</h3>
              <span class="group-desc">{g.desc}</span>
            </div>
            <div class="list">
              {#each sectionsOf(groupRules) as sec (sec.simple ? `one:${sec.base}` : `actions:${sec.base}`)}
                {#if sec.simple}
                  {@render ruleRow(sec.simple, sec.simple.key, false)}
                {:else}
                  {@const rows = sec.rows!}
                  {@const shared = sharedLevel(rows)}
                  <div class="rule-wrap tool">
                    <div class="rule">
                      <div class="info tool">
                        <button class="expander" onclick={() => toggleSection(sec.base)} title="展开 / 收起逐 action">
                          {expanded[sec.base] ? '▾' : '▸'}
                        </button>
                        <div class="labels">
                          <span class="name">{sec.base}</span>
                          <span class="desc">{rows.length} 个动作{shared === 'ask' ? ' · 全部审批' : shared === 'auto' ? ' · 全部免审' : ' · 逐项'}</span>
                        </div>
                      </div>
                      <div class="seg" role="radiogroup" aria-label={`${sec.base} 全部动作`}>
                        {#each TOOL_LEVELS as lv (lv)}
                          <button class="seg-btn" class:active={shared === lv} onclick={() => setAll(rows, lv)} title={`全部${LABELS[lv]}`}>
                            {LABELS[lv]}
                          </button>
                        {/each}
                      </div>
                    </div>
                    {#if expanded[sec.base]}
                      {#each rows as r (r.key)}
                        {@render ruleRow(r, r.key.slice(r.key.indexOf(':') + 1), true)}
                      {/each}
                    {/if}
                  </div>
                {/if}
              {/each}
            </div>
          </div>
        {/if}
      {/each}
      <div class="group">
        <div class="group-head">
          <h3 title="会话打开「电脑操作」开关后，这些应用无需确认卡即可直接操作">电脑操作允许的应用</h3>
          <span class="group-desc">会话总开关打开后可直接操作的应用（exe 名）；其余应用由模型申请、确认卡同意后仅加入本会话白名单</span>
        </div>
        <div class="list">
          <div class="list-edit cua-list">
            <div class="chips">
              {#each cuaApps as entry (entry)}
                <span class="chip">
                  {entry}
                  <button class="chip-x" onclick={() => removeCuaApp(entry)} title="移除">
                    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round">
                      <path d="M6 6l12 12M18 6L6 18" />
                    </svg>
                  </button>
                </span>
              {/each}
              <span class="chip-add">
                <input
                  type="text"
                  placeholder="notepad.exe"
                  bind:value={newCuaApp}
                  onkeydown={(e) => {
                    if (e.key === 'Enter') {
                      e.preventDefault()
                      addCuaApp()
                    }
                  }}
                />
                <button class="add-btn" onclick={addCuaApp} disabled={!(newCuaApp || '').trim()}>添加</button>
              </span>
            </div>
          </div>
        </div>
      </div>
    {/if}
  </section>

  <section>
    <div class="section-head">
      <div>
        <h2 title="给脚本、快应用、外部程序调 /api/open/* 用的令牌（请求头 EzHarnessOpenToken）。OpenAPI 与登录会话完全独立，只认这里的令牌；没有默认令牌，需要时由 agent 用 create_openapi_token 工具生成，或在这里生成。"
          >OpenAPI 令牌<span class="count">{oaTokens.length}</span></h2
        >
        <p class="section-desc">OpenAPI 是独立模块，只认这里的令牌、不弹登录；没有默认令牌，agent 需要调用时会自己生成，你也可以在这里生成。</p>
      </div>
      <button class="mini" onclick={() => void loadCreds()}>刷新</button>
    </div>
    <div class="panel">
      <div class="create-row">
        <input type="text" bind:value={newOaName} placeholder="令牌名称，如 番茄钟后端" />
        <button class="primary" disabled={creatingOa} onclick={() => void createOa()}>{creatingOa ? '生成中…' : '生成'}</button>
      </div>
      {#if oaTokens.length}
        <ul class="rows">
          {#each oaTokens as t (t.id)}
            <li class="row">
              <div class="row-main">
                <span class="token-name">{t.name || '未命名'}</span>
                <span class="token">{t.token.slice(0, 10)}…</span>
              </div>
              <div class="row-meta">
                <span>创建于 {fmtTime(t.created_at)}</span>
              </div>
              <div class="row-actions">
                <button class="mini" onclick={() => void copyText(t.token, t.id)}>{copiedOa === t.id ? '已复制' : '复制'}</button>
                <button class="mini danger" onclick={() => void revokeOa(t.id)}>吊销</button>
              </div>
            </li>
          {/each}
        </ul>
      {:else}
        <p class="empty">还没有令牌。agent 需要调用 OpenAPI 时会用 create_openapi_token 生成；你也可以在这里生成。</p>
      {/if}
    </div>
  </section>

  <section>
    <div class="section-head">
      <div>
        <h2 title="每个端（desktop/cli/浏览器）登录后各持一枚会话令牌，持久有效；吊销后该端下次访问需重新登录。"
          >登录会话<span class="count">{sessions.length}</span></h2
        >
        <p class="section-desc">每个端登录一次就多一枚；看客户端、来源 IP 和登录时间，吊销后该端需要重新登录。</p>
      </div>
      <button class="mini" onclick={() => void loadCreds()}>刷新</button>
    </div>
    <div class="panel">
      {#if sessions.length}
        <ul class="rows">
          {#each visibleSessions as s (s.id)}
            <li class="row">
              <div class="row-main">
                <span class="badge">{clientLabel(s.name)}</span>
                <span class="sid">#{s.id}</span>
              </div>
              <div class="row-meta">
                <span>{s.ip || '来源未知'}</span>
                <span class="sep">·</span>
                <span>{fmtTime(s.created_at)}</span>
              </div>
              <div class="row-actions">
                <button class="mini danger" onclick={() => void revokeSession(s.id)}>吊销</button>
              </div>
            </li>
          {/each}
        </ul>
        {#if sessions.length > LIST_PREVIEW}
          <button class="more" onclick={() => (sessionsExpanded = !sessionsExpanded)}>
            {sessionsExpanded ? '收起' : `展开全部 ${sessions.length} 条`}
          </button>
        {/if}
      {:else}
        <p class="empty">暂无登录会话。</p>
      {/if}
    </div>
  </section>

  <section>
    <div class="section-head">
      <div>
        <h2 title="/api/open/* 的每笔调用（含被拒的 401）都落审计：谁（令牌）、何时、调了什么、结果如何。"
          >OpenAPI 调用审计<span class="count">{audit.length}</span></h2
        >
        <p class="section-desc">/api/open/* 的每笔调用都记一笔，含被拒的 401。</p>
      </div>
      <button class="mini" onclick={() => void loadCreds()}>刷新</button>
    </div>
    <div class="panel">
      {#if audit.length}
        <ul class="rows">
          {#each visibleAudit as e, i (e.time + e.path + i)}
            <li class="row">
              <div class="row-main">
                <span class="method">{e.method}</span>
                <span class="path">{e.path}</span>
              </div>
              <div class="row-meta">
                <span class="badge">{e.token_name || '未知'}</span>
                <span>{fmtTime(e.time)}</span>
              </div>
              <div class="row-actions">
                <span class="status" class:bad={e.status >= 400}>{e.status}</span>
              </div>
            </li>
          {/each}
        </ul>
        {#if audit.length > LIST_PREVIEW}
          <button class="more" onclick={() => (auditExpanded = !auditExpanded)}>
            {auditExpanded ? '收起' : `展开全部 ${audit.length} 条`}
          </button>
        {/if}
      {:else}
        <p class="empty">暂无调用记录。</p>
      {/if}
    </div>
  </section>
</div>

<style>
  .page {
    flex: 1;
    min-height: 0;
    /* 全宽滚动容器（滚动条贴窗口右缘）；内容由直接子项各自限宽居中 */
    overflow-y: auto;
    padding: 40px 48px 60px;
    display: flex;
    flex-direction: column;
    gap: 30px;
  }
  h1 {
    font-size: var(--font-size-page);
    font-weight: 700;
  }
  .lead {
    font-size: var(--font-size-section);
    color: var(--muted);
    margin-top: -24px;
  }
  section {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  h2 {
    font-size: var(--font-size-body);
    font-weight: 600;
    color: var(--fg);
  }
  .count {
    margin-left: 7px;
    font-size: var(--font-size-small);
    font-weight: 500;
    color: var(--faint);
  }
  .section-desc {
    margin-top: 2px;
    font-size: var(--font-size-ui);
    color: var(--muted);
  }
  .hint {
    font-size: var(--font-size-small);
    color: var(--faint);
    margin-top: -4px;
  }
  .section-head {
    display: flex;
    align-items: flex-end;
    justify-content: space-between;
    gap: 12px;
  }
  .section-head > div {
    min-width: 0;
  }
  .saving {
    flex: none;
    font-size: var(--font-size-ui);
    color: var(--faint);
  }
  .group {
    display: flex;
    flex-direction: column;
    gap: 8px;
    margin-top: 12px;
  }
  .group-head {
    display: flex;
    align-items: baseline;
    gap: 8px;
    padding: 0 2px;
  }
  .group-head h3 {
    font-size: var(--font-size-ui);
    font-weight: 700;
    color: var(--fg);
  }
  .group-head h3::before {
    content: '';
    display: inline-block;
    width: 5px;
    height: 5px;
    margin-right: 6px;
    border-radius: 50%;
    background: var(--faint);
    vertical-align: 1px;
  }
  .group-desc {
    font-size: var(--font-size-small);
    color: var(--faint);
  }
  .list {
    display: flex;
    flex-direction: column;
    border: 1px solid var(--line);
    border-radius: 12px;
    overflow: hidden;
    background: var(--bg);
  }
  .rule-wrap + .rule-wrap {
    border-top: 1px solid var(--line);
  }
  /* 合并式工具行：整行浅底作组头，展开后逐 action 行回到普通白底 */
  .rule-wrap.tool {
    background: var(--bg-soft);
  }
  .info.tool {
    flex-direction: row;
    align-items: flex-start;
    gap: 7px;
  }
  .labels {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }
  .expander {
    width: 16px;
    padding: 0;
    border: none;
    background: transparent;
    color: var(--faint);
    font-size: var(--font-size-small);
    line-height: 1.5;
    flex: none;
  }
  .expander:hover {
    color: var(--fg);
  }
  .rule {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 16px;
    padding: 9px 14px;
    transition: background var(--dur-fast) var(--ease-out);
  }
  .rule:hover {
    background: color-mix(in srgb, var(--bg-soft) 55%, transparent);
  }
  .rule-wrap.tool .rule:hover {
    background: color-mix(in srgb, var(--bg-soft) 55%, var(--line));
  }
  .rule-wrap.tool .seg {
    background: color-mix(in srgb, var(--bg-soft) 55%, var(--line));
  }
  .rule-wrap.sub .rule {
    padding-left: 32px;
  }
  .info {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }
  .name {
    font-family: var(--font-mono);
    font-size: var(--font-size-section);
    color: var(--fg);
    line-height: 1.5;
  }
  .desc {
    font-size: var(--font-size-small);
    color: var(--faint);
    line-height: 1.5;
  }
  /* 分段控件：浅槽 + 淡蓝活动块，避免一排大黑块抢视线 */
  .seg {
    flex: none;
    display: flex;
    align-items: center;
    gap: 2px;
    padding: 2px;
    border: 1px solid var(--line);
    border-radius: 8px;
    background: var(--bg-soft);
  }
  .seg-btn {
    border: none;
    background: transparent;
    border-radius: 6px;
    padding: 4px 9px;
    font-size: var(--font-size-small);
    font-weight: 500;
    color: var(--muted);
    white-space: nowrap;
    transition:
      background var(--dur-fast) var(--ease-out),
      color var(--dur-fast) var(--ease-out);
  }
  .seg-btn:hover {
    color: var(--fg);
  }
  .seg-btn.active {
    background: var(--accent-soft);
    color: var(--accent);
  }
  .list-edit {
    padding: 0 14px 12px 34px;
    display: flex;
    flex-direction: column;
    gap: 8px;
    animation: expand var(--dur-fast) var(--ease-out) both;
  }
  .list-edit.cua-list {
    padding: 12px 14px;
  }
  @keyframes expand {
    from {
      opacity: 0;
      transform: translateY(-4px);
    }
    to {
      opacity: 1;
      transform: translateY(0);
    }
  }
  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    align-items: center;
  }
  .chip {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    border: 1px solid var(--line);
    border-radius: 7px;
    padding: 4px 6px 4px 10px;
    font-family: var(--font-mono);
    font-size: var(--font-size-ui);
    color: var(--fg);
    background: var(--bg);
    max-width: 100%;
    overflow-wrap: anywhere;
  }
  .chip-x {
    display: grid;
    place-items: center;
    width: 16px;
    height: 16px;
    border: none;
    background: transparent;
    color: var(--faint);
    border-radius: 50%;
    flex: none;
  }
  .chip-x:hover {
    background: var(--line);
    color: var(--fg);
  }
  .chip-x svg {
    width: 8px;
    height: 8px;
  }
  .chip-add {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    border: 1px dashed var(--line);
    border-radius: 7px;
    padding: 2px 4px 2px 8px;
  }
  .chip-add input {
    border: none;
    outline: none;
    background: transparent;
    font-family: var(--font-mono);
    font-size: var(--font-size-ui);
    color: var(--fg);
    width: 130px;
    min-width: 0;
  }
  .chip-add input::placeholder {
    color: var(--faint);
  }
  .add-btn {
    border: none;
    background: transparent;
    color: var(--accent);
    font-size: var(--font-size-small);
    padding: 4px 8px;
  }
  .add-btn:disabled {
    opacity: 0.4;
    cursor: default;
  }

  /* 凭证管理（令牌/会话/审计）：一条条可读的行，不用小号表格 */
  .panel {
    border: 1px solid var(--line);
    border-radius: 12px;
    overflow: hidden;
  }
  .create-row {
    display: flex;
    gap: 8px;
    padding: 10px 12px;
  }
  .create-row + .rows,
  .create-row + .empty {
    border-top: 1px solid var(--line);
  }
  .create-row input {
    flex: 1;
    min-width: 0;
    border: 1px solid var(--line);
    border-radius: 8px;
    padding: 7px 10px;
    background: var(--bg);
    color: var(--fg);
    font-size: var(--font-size-ui);
    outline: none;
    transition: border-color var(--dur-fast) var(--ease-out);
  }
  .create-row input:focus {
    border-color: var(--line-strong);
  }
  .create-row input::placeholder {
    color: var(--faint);
  }
  .primary {
    flex: none;
    border: 1px solid var(--line-strong);
    background: var(--bg-invert);
    color: var(--fg-invert);
    border-radius: 8px;
    padding: 0 14px;
    font-size: var(--font-size-ui);
    font-weight: 500;
  }
  .primary:disabled {
    opacity: 0.5;
    cursor: default;
  }
  .rows {
    list-style: none;
    display: flex;
    flex-direction: column;
  }
  .row {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
    align-items: center;
    gap: 3px 12px;
    padding: 10px 12px;
  }
  .row + .row {
    border-top: 1px solid var(--line);
  }
  /* 会话折叠：默认只留最近 5 条，底部整行按钮展开/收起 */
  .more {
    width: 100%;
    border: none;
    border-top: 1px solid var(--line);
    background: transparent;
    padding: 9px 12px;
    font-size: var(--font-size-small);
    color: var(--muted);
    transition:
      background var(--dur-fast) var(--ease-out),
      color var(--dur-fast) var(--ease-out);
  }
  .more:hover {
    background: var(--bg-soft);
    color: var(--fg);
  }
  .row-main {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }
  .row-meta {
    grid-column: 1;
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
    min-width: 0;
    font-size: var(--font-size-small);
    color: var(--faint);
  }
  .row-actions {
    grid-column: 2;
    grid-row: 1 / span 2;
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .token-name {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-family: var(--font-ui);
    font-size: var(--font-size-ui);
    font-weight: 500;
    color: var(--fg);
  }
  .badge {
    flex: none;
    display: inline-flex;
    align-items: center;
    border: 1px solid var(--line);
    border-radius: 999px;
    padding: 1px 8px;
    background: var(--bg-soft);
    font-size: var(--font-size-small);
    color: var(--muted);
  }
  .sid,
  .token,
  .method,
  .path {
    font-family: var(--font-mono);
  }
  .sid {
    font-size: var(--font-size-small);
    color: var(--faint);
  }
  .token {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: var(--font-size-small);
    color: var(--muted);
  }
  .method {
    flex: none;
    font-size: var(--font-size-small);
    color: var(--faint);
  }
  .path {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: var(--font-size-small);
    color: var(--fg);
  }
  .status {
    font-family: var(--font-mono);
    font-size: var(--font-size-small);
    color: var(--muted);
  }
  .status.bad {
    color: var(--danger);
  }
  .sep {
    color: var(--line);
  }
  .empty {
    padding: 14px 12px;
    font-size: var(--font-size-small);
    color: var(--faint);
  }
  .mini {
    flex: none;
    border: 1px solid var(--line);
    background: transparent;
    color: var(--fg);
    border-radius: 6px;
    font-size: var(--font-size-small);
    padding: 3px 9px;
    cursor: pointer;
    transition:
      border-color var(--dur-fast) var(--ease-out),
      color var(--dur-fast) var(--ease-out);
  }
  .mini:hover {
    border-color: var(--accent);
    color: var(--accent);
  }
  .mini.danger:hover {
    border-color: var(--danger);
    color: var(--danger);
  }
</style>
