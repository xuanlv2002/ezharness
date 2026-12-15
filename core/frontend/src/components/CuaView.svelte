<script lang="ts">
  import { onMount } from 'svelte'
  import { api, type ApproveLevel } from '../lib/api'
  import { store } from '../lib/store.svelte'
  import CapabilityBanner from './CapabilityBanner.svelte'

  /* 电脑操作（compute use）：computer 工具的允许访问配置（单条规则，名单=应用 exe 名）+ 能力开关提示。
     两档：白名单（名单内免确认、名单外每次确认）与免审（全部免确认）。
     电脑操作独立于安全页的普通工具审批表与会话审批三档。 */
  type Level = ApproveLevel

  interface RuleRow {
    key: string
    desc: string
    level: Level
    list: string[]
  }

  const LEVEL_OPTS: { value: Level; label: string; desc: string }[] = [
    { value: 'white', label: '白名单', desc: '名单内的应用免确认卡；名单外的应用每次调用都会弹出确认卡。' },
    { value: 'auto', label: '免审', desc: '所有应用都不弹确认卡，直接执行（请确认你信任 agent 的桌面操作）。' },
  ]

  let rules = $state<RuleRow[]>([])
  let cua = $derived(rules.find((r) => r.key === 'computer'))
  let loaded = $state(false)
  let saving = $state(false)
  let newEntry = $state('')

  onMount(() => void reload())

  async function reload() {
    try {
      const { items, values } = await api.getSecurity()
      rules = [...items]
        .sort((a, b) => a.order - b.order)
        .map((it) => {
          const v = values[it.key]
          return { key: it.key, desc: it.desc, level: v?.level ?? it.defaultLevel, list: v?.list ?? it.defaultList ?? [] }
        })
    } catch {
      store.showToast('策略加载失败（后端不可达）', 'err')
    }
    loaded = true
  }

  /* save 自动保存：提交全部规则值（后端按与默认的差异落盘；只交 cua 会把其他项回落默认） */
  async function save() {
    if (!rules.length) return
    saving = true
    try {
      const values: Record<string, { level: Level; list?: string[] }> = {}
      for (const { key, level, list } of rules) values[key] = list.length ? { level, list } : { level }
      await api.saveSecurity(values)
      store.showToast('已保存，即时生效')
    } catch (e) {
      store.showToast(`保存失败：${(e as Error).message}`, 'err')
    } finally {
      saving = false
    }
  }

  function setLevel(lv: Level) {
    if (!cua) return
    cua.level = lv
    void save()
  }

  function addEntry() {
    if (!cua) return
    const v = newEntry.trim().toLowerCase()
    if (v && !cua.list.some((x) => x.toLowerCase() === v)) cua.list = [...cua.list, v]
    newEntry = ''
    void save()
  }

  function removeEntry(entry: string) {
    if (!cua) return
    cua.list = cua.list.filter((x) => x !== entry)
    void save()
  }

  /* 应用图标瓦片里的字母：取 exe 名首字母（大写） */
  function initialOf(name: string) {
    return (name.trim()[0] || '?').toUpperCase()
  }
</script>

<div class="page">
  <h1>电脑操作</h1>
  <CapabilityBanner cap="cua" />

  <section>
    <div class="section-head">
      <div>
        <h2>允许访问</h2>
        <p class="section-desc">agent 用 computer 工具操控桌面应用（截图 / 点击 / 输入）。按应用 exe 名决定是否弹确认卡，不区分具体动作；这套配置独立于安全页的普通工具审批与会话审批三档。</p>
      </div>
      {#if saving}<span class="saving">保存中…</span>{/if}
    </div>

    {#if !loaded}
      <p class="hint">加载中…</p>
    {:else if !cua}
      <p class="hint">未找到 computer 策略项（后端版本可能不一致）。</p>
    {:else}
      <div class="panel">
        <div class="panel-top">
          <div class="seg" role="radiogroup" aria-label="computer">
            {#each LEVEL_OPTS as opt (opt.value)}
              <button class="seg-btn" class:active={cua.level === opt.value} onclick={() => setLevel(opt.value)} title={opt.desc}>
                {opt.label}
              </button>
            {/each}
          </div>
          <p class="level-desc">{LEVEL_OPTS.find((o) => o.value === cua.level)?.desc}</p>
        </div>

        {#if cua.level === 'white'}
          <div class="apps">
            {#each cua.list as entry (entry)}
              <div class="app-row">
                <span class="app-ico" aria-hidden="true">{initialOf(entry)}</span>
                <div class="app-main">
                  <span class="app-name">{entry}</span>
                  <span class="app-sub">白名单应用 · 调用时免确认卡</span>
                </div>
                <button class="remove" onclick={() => removeEntry(entry)} title="从白名单移除">
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
                    <path d="M6 6l12 12M18 6L6 18" />
                  </svg>
                  移除
                </button>
              </div>
            {/each}
            {#if cua.list.length === 0}
              <div class="empty">白名单为空——所有应用调用都会弹确认卡。在下面添加应用 exe 名。</div>
            {/if}
            <div class="add-row">
              <span class="app-ico add" aria-hidden="true">
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
                  <path d="M12 5v14M5 12h14" />
                </svg>
              </span>
              <input
                type="text"
                placeholder="输入应用 exe 名，如 notepad.exe"
                bind:value={newEntry}
                onkeydown={(e) => {
                  if (e.key === 'Enter') {
                    e.preventDefault()
                    addEntry()
                  }
                }}
              />
              <button class="add-btn" onclick={addEntry} disabled={!newEntry.trim()}>添加到白名单</button>
            </div>
          </div>
        {:else}
          <div class="auto-note">
            <span class="app-ico" aria-hidden="true">✓</span>
            <div class="app-main">
              <span class="app-name">全部应用免确认</span>
              <span class="app-sub">不再核对名单，computer 调用直接执行；切回白名单即恢复逐次确认。</span>
            </div>
          </div>
        {/if}
      </div>

      <p class="hint">需要确认的调用会弹确认卡；本会话同意过的应用记入会话授权，同应用下次免卡（新会话重新计算）。应用 exe 名不区分大小写。</p>
    {/if}
  </section>
</div>

<style>
  .page {
    flex: 1;
    min-height: 0;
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
  .section-desc {
    margin-top: 2px;
    font-size: var(--font-size-ui);
    color: var(--muted);
    line-height: 1.6;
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
  .hint {
    font-size: var(--font-size-small);
    color: var(--faint);
  }
  .panel {
    border: 1px solid var(--line);
    border-radius: 12px;
    background: var(--bg);
    overflow: hidden;
  }
  .panel-top {
    display: flex;
    align-items: center;
    gap: 14px;
    flex-wrap: wrap;
    padding: 12px 14px;
    border-bottom: 1px solid var(--line);
    background: var(--bg-soft);
  }
  .level-desc {
    flex: 1;
    min-width: 200px;
    font-size: var(--font-size-small);
    color: var(--muted);
    line-height: 1.5;
  }
  /* 分段控件：浅槽 + 淡蓝活动块（与安全页同一套） */
  .seg {
    flex: none;
    display: flex;
    align-items: center;
    gap: 2px;
    padding: 2px;
    border: 1px solid var(--line);
    border-radius: 8px;
    background: var(--bg);
  }
  .seg-btn {
    border: none;
    background: transparent;
    border-radius: 6px;
    padding: 4px 14px;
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
  .apps {
    display: flex;
    flex-direction: column;
  }
  .app-row,
  .add-row,
  .auto-note {
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 10px 14px;
  }
  .app-row + .app-row,
  .add-row {
    border-top: 1px solid var(--line);
  }
  .app-row {
    transition: background var(--dur-fast) var(--ease-out);
  }
  .app-row:hover {
    background: color-mix(in srgb, var(--bg-soft) 55%, transparent);
  }
  .app-ico {
    flex: none;
    width: 36px;
    height: 36px;
    display: grid;
    place-items: center;
    border-radius: 10px;
    border: 1px solid var(--line);
    background: var(--bg-soft);
    color: var(--fg);
    font-size: var(--font-size-section);
    font-weight: 600;
    line-height: 1;
  }
  .app-ico.add {
    border-style: dashed;
    background: transparent;
    color: var(--faint);
  }
  .app-ico.add svg {
    width: 16px;
    height: 16px;
  }
  .app-main {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 3px;
  }
  .app-name {
    font-family: var(--font-mono);
    font-size: var(--font-size-section);
    color: var(--fg);
    line-height: 1.4;
    overflow-wrap: anywhere;
  }
  .app-sub {
    font-size: var(--font-size-small);
    color: var(--faint);
    line-height: 1.4;
  }
  .remove {
    flex: none;
    display: inline-flex;
    align-items: center;
    gap: 4px;
    border: 1px solid var(--line);
    background: transparent;
    color: var(--muted);
    border-radius: 7px;
    padding: 4px 10px;
    font: inherit;
    font-size: var(--font-size-small);
    cursor: pointer;
    transition:
      border-color var(--dur-fast) var(--ease-out),
      color var(--dur-fast) var(--ease-out);
  }
  .remove:hover {
    border-color: var(--danger, #c0392b);
    color: var(--danger, #c0392b);
  }
  .remove svg {
    width: 11px;
    height: 11px;
  }
  .add-row input {
    flex: 1;
    min-width: 0;
    border: none;
    outline: none;
    background: transparent;
    font-family: var(--font-mono);
    font-size: var(--font-size-section);
    color: var(--fg);
    padding: 6px 0;
  }
  .add-row input::placeholder {
    color: var(--faint);
    font-family: var(--font-ui);
  }
  .add-btn {
    flex: none;
    border: 1px solid var(--line);
    background: var(--bg);
    color: var(--fg);
    border-radius: 7px;
    padding: 5px 12px;
    font: inherit;
    font-size: var(--font-size-small);
    cursor: pointer;
    transition:
      border-color var(--dur-fast) var(--ease-out),
      color var(--dur-fast) var(--ease-out);
  }
  .add-btn:hover:not(:disabled) {
    border-color: var(--accent);
    color: var(--accent);
  }
  .add-btn:disabled {
    opacity: 0.4;
    cursor: default;
  }
  .empty {
    padding: 16px 14px;
    font-size: var(--font-size-small);
    color: var(--faint);
  }
  .auto-note {
    padding: 14px;
  }
</style>
