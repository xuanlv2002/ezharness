<script lang="ts">
  import { onMount } from 'svelte'
  import { api, type CapabilityItem } from '../lib/api'
  import { store } from '../lib/store.svelte'

  /* 能力关闭横幅：模块页顶部提示"与 agent 的结合已关闭"，页面本身照常可用 */
  let { cap }: { cap: string } = $props()
  let item = $state<CapabilityItem | null>(null)
  let busy = $state(false)

  async function load() {
    try {
      const { items } = await api.getCapabilities()
      item = items.find((x) => x.id === cap) ?? null
    } catch {
      /* 后端不可达不显示横幅 */
    }
  }

  onMount(() => {
    void load()
    const onChange = () => void load()
    window.addEventListener('ez:capabilities-changed', onChange)
    return () => window.removeEventListener('ez:capabilities-changed', onChange)
  })

  async function enable() {
    busy = true
    try {
      await api.toggleCapability(cap, true)
      window.dispatchEvent(new Event('ez:capabilities-changed'))
      store.showToast('已开启，与 agent 的结合恢复')
    } catch (e) {
      store.showToast(`开启失败：${(e as Error).message}`, 'err')
    } finally {
      busy = false
    }
  }
</script>

{#if item && !item.enabled}
  {@const parts = [
    item.tools?.length ? `工具 ${item.tools.join(' / ')} 已移除` : '',
    item.skills?.length ? `内建技能 ${item.skills.join(' / ')} 已停用` : '',
    item.prompts?.length ? `指南 ${item.prompts.join(' / ')} 已停用` : '',
  ].filter(Boolean)}
  <div class="capoff">
    <span class="ico" aria-hidden="true">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
        <path d="M9 3v5M15 3v5" />
        <path d="M6 8h12v4a6 6 0 0 1-12 0z" />
        <path d="M12 18v3" />
        <path d="M4 4l16 16" />
      </svg>
    </span>
    <div class="body">
      <div class="title">{item.name}已关闭与 agent 的结合</div>
      <div class="desc">{parts.join(' · ')}。本页仍可正常使用。</div>
    </div>
    <button class="on" onclick={() => void enable()} disabled={busy}>{busy ? '开启中…' : '重新开启'}</button>
  </div>
{/if}

<style>
  .capoff {
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 12px 14px;
    margin-bottom: 18px;
    border: 1px solid var(--line);
    border-radius: 12px;
    background: var(--bg-soft);
  }
  .ico {
    flex: none;
    width: 30px;
    height: 30px;
    display: grid;
    place-items: center;
    border-radius: 8px;
    border: 1px solid var(--line);
    background: var(--bg);
    color: var(--muted);
  }
  .ico svg {
    width: 16px;
    height: 16px;
  }
  .body {
    flex: 1;
    min-width: 0;
    line-height: 1.5;
  }
  .title {
    font-size: var(--font-size-ui);
    font-weight: 600;
    color: var(--fg);
  }
  .desc {
    margin-top: 2px;
    font-size: var(--font-size-small);
    color: var(--muted);
  }
  .on {
    flex: none;
    border: 1px solid var(--line);
    background: var(--bg);
    color: var(--fg);
    border-radius: 8px;
    padding: 5px 12px;
    font: inherit;
    font-size: var(--font-size-small);
    cursor: pointer;
    transition:
      border-color var(--dur-fast) var(--ease-out),
      color var(--dur-fast) var(--ease-out);
  }
  .on:hover:not(:disabled) {
    border-color: var(--accent);
    color: var(--accent);
  }
  .on:disabled {
    opacity: 0.5;
    cursor: default;
  }
</style>
