<script lang="ts">
  /* 过程组：连续工具调用（极简模式下连没有正文的思考块一起）折成一条，
     展开后工具走 ToolBlock、思考走 MessageItem（details 直接摊开） */
  import type { AssistantB, ToolBlockB } from '../lib/rows'
  import ToolBlock from './ToolBlock.svelte'
  import MessageItem from './MessageItem.svelte'

  let { blocks, open, onToggle }: { blocks: (ToolBlockB | AssistantB)[]; open: boolean; onToggle: () => void } =
    $props()

  /* 思考计数、工具名统计（terminal ×6、read_file ×2…）与进行中的那一步 */
  const info = $derived.by(() => {
    const m = new Map<string, number>()
    let reasons = 0
    let tools = 0
    let active = ''
    let thinking = false
    for (const b of blocks) {
      if (b.kind === 'assistant') {
        reasons++
        if (b.streaming) thinking = true
        continue
      }
      tools++
      const n = b.name || 'tool'
      m.set(n, (m.get(n) || 0) + 1)
      if (b.state === 'running' || b.state === 'building') active = n
    }
    return {
      reasons,
      list: [...m].map(([n, c]) => (c > 1 ? `${n} ×${c}` : n)).join('、'),
      spinner: !!active || thinking,
      tail: active ? `⚙ ${active} 执行中…` : thinking ? '思考中…' : '',
      label: [reasons ? (reasons > 1 ? `思考 ×${reasons}` : '思考') : '', tools ? `${tools} 个工具调用` : '']
        .filter(Boolean)
        .join(' · '),
    }
  })
</script>

{#if open}
  {#each blocks as b (b.uid)}
    {#if b.kind === 'tool'}
      <ToolBlock data={b} />
    {:else}
      <MessageItem text={b.text} reasoning={b.reasoning} streaming={b.streaming} role="assistant" bare reasoningOpen />
    {/if}
  {/each}
  <button class="fold" onclick={onToggle}>⌃ 收起这 {blocks.length} {info.reasons ? '步' : '个工具'}</button>
{:else}
  <button class="gbar" onclick={onToggle}>
    {#if info.spinner}
      <span class="spinner"></span>
    {:else}
      <span class="dot"></span>
    {/if}
    <span class="cnt">{info.label}</span>
    {#if info.list}<span class="names">{info.list}</span>{/if}
    {#if info.tail}<span class="active">{info.tail}</span>{/if}
  </button>
{/if}

<style>
  .gbar {
    display: flex;
    align-items: center;
    gap: 8px;
    width: 100%;
    margin-left: var(--proc-indent, 40px);
    border: 1px dashed var(--line-strong);
    border-radius: 10px;
    background: transparent;
    padding: 5px 10px;
    font-size: var(--font-size-ui);
    text-align: left;
    color: var(--fg);
    transition: background var(--dur-fast) var(--ease-out);
  }
  .gbar:hover {
    background: var(--bg-soft);
  }
  .dot {
    flex: none;
    width: 6px;
    height: 6px;
    border-radius: 50%;
    background: var(--line-strong);
  }
  .spinner {
    flex: none;
    width: 10px;
    height: 10px;
    border: 1.5px solid var(--line);
    border-top-color: var(--line-strong);
    border-radius: 50%;
    animation: spin 0.8s linear infinite;
  }
  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }
  .cnt {
    flex: none;
    font-weight: 600;
  }
  .names {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    color: var(--muted);
    font-family: var(--font-mono);
    font-size: var(--font-size-ui);
  }
  .active {
    flex: none;
    margin-left: auto;
    font-size: var(--font-size-small);
    color: var(--muted);
  }
  .fold {
    margin-left: var(--proc-indent, 40px);
    align-self: flex-start;
    font-size: var(--font-size-ui);
    color: var(--faint);
    padding: 2px 4px;
    text-align: left;
  }
  .fold:hover {
    color: var(--fg);
  }
</style>
