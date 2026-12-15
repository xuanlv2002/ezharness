<script lang="ts">
  /* 资源变更卡：remind 变更段按需插入的 <resource_change> 消息 /
     resource.change 事件渲染，实时与历史重建同款。
     正文按资源类别分标签（skill_change / tool_change / mcp_change …），每段
     一个小标签头 + 若干行：变更条目（"- " 开头）与 available_* 可用清单。 */
  import type { ResChangeSection } from '../lib/store.svelte'

  let { sections }: { sections: ResChangeSection[] } = $props()

  /* 去掉条目前缀，按语义着色 */
  const clean = (s: string) => (s.startsWith('- ') ? s.slice(2) : s)
  const cls = (s: string) => {
    const t = clean(s)
    if (t.startsWith('available_') || t.startsWith('disabled_') || t.startsWith('enabled_')) return 'avail'
    if (t.startsWith('新增') || t.startsWith('启用') || t.startsWith('开启')) return 'add'
    if (t.startsWith('移除') || t.startsWith('停用') || t.startsWith('关闭')) return 'del'
    return ''
  }
</script>

<div class="reschange">
  {#each sections as sec, si (si)}
    <div class="sec">
      {#if sec.tag}<span class="tag">{sec.tag}</span>{/if}
      {#each sec.lines as line, li (li)}
        <span class="row {cls(line)}">{clean(line)}</span>
      {/each}
    </div>
  {/each}
</div>

<style>
  .reschange {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 2px 10px;
    font-size: var(--font-size-ui);
    color: var(--muted);
    border-left: 2px solid var(--line-strong);
    animation: float-in var(--dur-fast) var(--ease-out) both;
  }
  .sec {
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .tag {
    align-self: flex-start;
    font-family: var(--font-mono);
    font-size: 11px;
    line-height: 1.4;
    padding: 0 5px;
    border-radius: 4px;
    background: var(--bg-soft, rgb(127 127 127 / 14%));
    color: var(--muted);
    margin-bottom: 1px;
  }
  .row {
    font-family: var(--font-mono);
  }
  .add {
    color: #3fb950;
  }
  .del {
    color: #f85149;
  }
  .avail {
    opacity: 0.85;
  }
</style>
