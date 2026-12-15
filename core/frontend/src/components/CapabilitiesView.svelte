<script lang="ts">
  import { onMount } from 'svelte'
  import { api, type CapabilityItem } from '../lib/api'
  import { store } from '../lib/store.svelte'

  /* 能力页：每个模块各自的"与 agent 结合"总开关。关闭 = 移除工具、内建技能、
     对应能力指南与 hook；页面与人工操作照常可用。 */
  let items = $state<CapabilityItem[]>([])
  let loaded = $state(false)
  let busy = $state('')
  let err = $state('')

  async function load() {
    try {
      const r = await api.getCapabilities()
      items = r.items ?? []
      err = ''
    } catch (e) {
      err = `能力列表加载失败：${(e as Error).message}`
    } finally {
      loaded = true
    }
  }

  onMount(() => void load())

  async function toggle(it: CapabilityItem) {
    const next = !it.enabled
    busy = it.id
    try {
      await api.toggleCapability(it.id, next)
      it.enabled = next
      window.dispatchEvent(new Event('ez:capabilities-changed'))
      store.showToast(next ? `已开启「${it.name}」` : `已关闭「${it.name}」，新会话生效；已有会话下一轮会收到移除告知`)
    } catch (e) {
      store.showToast(`操作失败：${(e as Error).message}`, 'err')
    } finally {
      busy = ''
    }
  }
</script>

<div class="page">
  <header class="head">
    <div>
      <h1>能力</h1>
      <p class="lead">每个模块可独立开启或关闭与 agent 的结合。关闭后：对应的工具、内建技能、系统提示段与 hook 一并移除，新会话按关闭状态装配，已有会话在下一轮收到追加告知；页面本身与人工操作不受影响。</p>
    </div>
  </header>

  {#if err}<p class="err">{err}</p>{/if}
  {#if !loaded}
    <p class="lead">加载中…</p>
  {:else}
    <div class="list">
      {#each items as it (it.id)}
        <div class="card" class:off={!it.enabled}>
          <div class="main">
            <div class="titlerow">
              <h2>{it.name}</h2>
              <span class="state" class:on={it.enabled}>{it.locked ? '基础能力' : it.enabled ? '已开启' : '已关闭'}</span>
            </div>
            <p class="desc">{it.desc}</p>
            <div class="chips">
              {#if it.tools?.length}
                <span class="chip tool" title="关闭后移除的工具">工具 {it.tools.join(' / ')}</span>
              {/if}
              {#if it.skills?.length}
                <span class="chip skill" title="关闭后退出的内建技能">技能 {it.skills.join(' / ')}</span>
              {/if}
              {#if it.prompts?.length}
                <span class="chip prompt" title="关闭后停用的能力指南（含用法与清单）">指南 {it.prompts.join(' / ')}</span>
              {/if}
            </div>
          </div>
          {#if it.locked}
            <span class="locked" title="基础能力，暂不允许关闭">🔒</span>
          {:else}
          <button
            class="switch"
            class:on={it.enabled}
            role="switch"
            aria-checked={it.enabled}
            aria-label={it.name}
            disabled={busy === it.id}
            onclick={() => void toggle(it)}
            title={it.enabled ? '关闭与 agent 的结合' : '开启与 agent 的结合'}
          >
            <i></i>
          </button>
          {/if}
        </div>
      {/each}
    </div>
    <p class="foot">切换后立即保存并重建空闲会话的装配；正在运行的会话下一轮生效。基础工具（文件、独立命令终端、MCP、plan 等）不在开关范围内。</p>
  {/if}
</div>

<style>
  .page {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    padding: 40px 48px 60px;
  }
  .head {
    margin-bottom: 24px;
  }
  h1 {
    font-size: var(--font-size-page);
    font-weight: 700;
  }
  .lead {
    margin-top: 8px;
    max-width: 780px;
    font-size: var(--font-size-section);
    color: var(--muted);
    line-height: 1.65;
  }
  .err {
    color: var(--danger, #c0392b);
    font-size: var(--font-size-ui);
  }
  .list {
    display: flex;
    flex-direction: column;
    gap: 12px;
    max-width: 980px;
  }
  .card {
    display: flex;
    align-items: center;
    gap: 18px;
    padding: 16px 18px;
    border: 1px solid var(--line);
    border-radius: 11px;
    background: var(--bg-soft);
  }
  .card.off {
    opacity: 0.78;
  }
  .main {
    flex: 1;
    min-width: 0;
  }
  .titlerow {
    display: flex;
    align-items: center;
    gap: 10px;
  }
  h2 {
    font-size: var(--font-size-section);
    font-weight: 650;
  }
  .state {
    font-size: 12px;
    padding: 1px 8px;
    border-radius: 999px;
    border: 1px solid var(--line);
    color: var(--faint);
  }
  .state.on {
    color: var(--ok, #2f855a);
    border-color: color-mix(in srgb, var(--ok, #2f855a) 40%, transparent);
  }
  .desc {
    margin-top: 6px;
    font-size: var(--font-size-ui);
    color: var(--muted);
    line-height: 1.55;
  }
  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    margin-top: 10px;
  }
  .chip {
    font-size: 12px;
    font-family: var(--font-mono, ui-monospace, monospace);
    padding: 2px 8px;
    border-radius: 6px;
    border: 1px solid var(--line);
    color: var(--muted);
  }
  .chip.tool {
    color: var(--accent);
  }
  .chip.prompt {
    color: var(--faint);
  }
  .switch {
    flex: none;
    position: relative;
    width: 42px;
    height: 24px;
    border-radius: 999px;
    border: 1px solid var(--line);
    background: var(--bg);
    cursor: pointer;
    transition: background var(--dur-fast, 0.15s);
  }
  .switch i {
    position: absolute;
    top: 2px;
    left: 2px;
    width: 18px;
    height: 18px;
    border-radius: 50%;
    background: var(--faint);
    transition: transform var(--dur-fast, 0.15s), background var(--dur-fast, 0.15s);
  }
  .switch.on {
    background: var(--accent);
    border-color: var(--accent);
  }
  .switch.on i {
    transform: translateX(18px);
    background: #fff;
  }
  .switch:disabled {
    opacity: 0.5;
    cursor: default;
  }
  .locked {
    flex: none;
    width: 42px;
    text-align: center;
    font-size: 16px;
    opacity: 0.6;
  }
  .foot {
    margin-top: 18px;
    font-size: 12px;
    color: var(--faint);
  }
</style>
