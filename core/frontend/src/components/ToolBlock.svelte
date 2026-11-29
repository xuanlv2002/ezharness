<script lang="ts">
  import type { ToolBlockData } from '../lib/store.svelte'
  import { memoryChange } from '../lib/toolface'
  import ToolFace from './ToolFace.svelte'
  import MemoryFace from './MemoryFace.svelte'

  let { data }: { data: ToolBlockData } = $props()
  /* 详情一律默认折叠（头部右侧的一行摘要已够辨识）；只有用户手动点开
     才展开。别做"执行中默认展开、完成自动折叠"——状态切换时高度
     反复变化，配吸底就是整条时间线的滚动条抖动 */
  let open = $state(false)

  const shown = $derived(open)

  /* building 态参数尾部预览（tail 跟随，像日志一样看内容增长） */
  const tail = $derived(data.state === 'building' ? data.args.slice(-600) : '')
  const nchars = $derived(data.args.length)

  /* 执行中实时输出：固定高度内滚，随增量贴底（不改折叠状态，避免抖动） */
  let liveEl = $state<HTMLPreElement>()
  $effect(() => {
    const text = data.live
    if (!liveEl || !text) return
    liveEl.scrollTop = liveEl.scrollHeight
  })

  /* 记忆变更走专用卡片（diff 常显，不需要展开）；读写类 project-read 仍用通用块 */
  const change = $derived(memoryChange(data.name || '', data.args, data.result))

  /* done 态折叠时结果首行摘要：不用展开即可大致知道干了什么 */
  const preview = $derived.by(() => {
    if (change?.message) return change.message
    if (data.state !== 'done') return ''
    const src = (data.err || data.result || '').trim()
    if (!src) return ''
    const line = src.split(/\r?\n/).find((l) => l.trim()) || ''
    const one = line.trim().replace(/\s+/g, ' ')
    return one.length > 90 ? one.slice(0, 90) + '…' : one
  })
</script>

<div class="tool enter-rise" class:done={data.state === 'done'}>
  <button class="head" onclick={() => !change && (open = !shown)}>
    {#if !change}<span class="arrow" class:open={shown}>{shown ? '▾' : '▸'}</span>{/if}
    {#if data.state === 'running'}
      <span class="spinner"></span>
    {:else if data.state === 'building'}
      <span class="breath"></span>
    {:else}
      <span class="dot"></span>
    {/if}
    <span class="name">{data.name || 'tool'}</span>
    {#if data.decision}
      <span class="dec-tag" class:rej={data.decision.startsWith('已拒绝')}
        >{data.decision.startsWith('已批准') ? '✓ 审批' : data.decision}</span
      >
    {/if}
    {#if data.state === 'building'}
      <span class="building-tag">构造中 {nchars} 字</span>
    {/if}
    {#if preview && !shown}
      <span class="preview" title={preview}>{preview}</span>
    {/if}
    {#if data.state === 'done' && data.err}
      <span class="err-tag">error</span>
    {/if}
  </button>
  {#if data.state === 'running' && data.live}
    <div class="live">
      <span class="live-label">实时输出</span>
      <pre class="live-body" bind:this={liveEl}>{data.live}</pre>
    </div>
  {/if}
  {#if data.state === 'building'}
    <div class="dwrap" class:closed={!shown || !tail}>
      <div class="detail">
        <pre class="stream">{tail}</pre>
      </div>
    </div>
  {:else if change}
    <MemoryFace change={change} state={data.state} err={data.err} />
  {:else}
    <div class="dwrap" class:closed={!shown}>
      <div class="detail">
        {#if data.args}
          <div class="section">
            <span class="label">args</span>
            <ToolFace name={data.name || 'tool'} raw={data.args} />
          </div>
        {/if}
        {#if data.result || data.err}
          <div class="section">
            <span class="label">result</span>
            <pre class:err={!!data.err}>{data.err || data.result}</pre>
          </div>
        {/if}
      </div>
    </div>
  {/if}
</div>

<style>
  .tool {
    margin-left: var(--proc-indent, 40px);
    border: 1px solid var(--line);
    border-radius: var(--radius-md);
    overflow: hidden;
    transition:
      transform var(--dur-fast) var(--ease-out),
      box-shadow var(--dur-fast) var(--ease-out),
      border-color var(--dur-fast) var(--ease-out);
  }
  .tool:hover {
    transform: translateY(-1px);
    box-shadow: var(--shadow-1);
    border-color: var(--line-strong);
  }
  .tool.done {
    opacity: 0.85;
  }
  .head {
    display: flex;
    align-items: center;
    gap: 8px;
    width: 100%;
    border: none;
    background: transparent;
    padding: 5px 10px;
    font-family: var(--font-mono);
    font-size: var(--font-size-ui);
    text-align: left;
    transition: background var(--dur-fast) var(--ease-out);
  }
  .head:hover {
    background: var(--bg-soft);
  }
  .arrow {
    flex: none;
    color: var(--faint);
    font-size: var(--font-size-small);
    transition: transform var(--dur-fast) var(--ease-out);
  }
  .name {
    color: var(--fg);
  }
  /* 这几个状态点必须 flex: none——空 span 的 flex 自动最小尺寸是 0，
     行内内容一挤（结果摘要那行）就被压成一条线，圆点看着像没画全 */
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
  .breath {
    flex: none;
    width: 8px;
    height: 8px;
    border-radius: 50%;
    background: var(--line-strong);
    animation: breath 1.4s ease-in-out infinite;
  }
  @keyframes breath {
    0%,
    100% {
      opacity: 0.25;
      transform: scale(0.85);
    }
    50% {
      opacity: 1;
      transform: scale(1.05);
    }
  }
  .dec-tag {
    font-size: var(--font-size-small);
    color: var(--muted);
    border: 1px solid var(--line);
    border-radius: 999px;
    padding: 1px 7px;
    max-width: 220px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .dec-tag.rej {
    color: #f85149;
    border-color: rgb(248 81 73 / 30%);
  }
  .building-tag {
    margin-left: auto;
    font-size: var(--font-size-small);
    color: var(--faint);
    font-variant-numeric: tabular-nums;
  }
  /* 折叠态结果首行摘要：右侧弹性截断，与 error 徽标同侧 */
  .preview {
    margin-left: auto;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: var(--font-size-small);
    color: var(--faint);
  }
  .preview + .err-tag {
    margin-left: 8px;
  }
  /* 实时输出：固定高度，增量只在内滚，不推动时间线 */
  .live {
    border-top: 1px solid var(--line);
    background: var(--bg-soft);
  }
  .live-label {
    display: block;
    padding: 3px 10px 0;
    font-size: var(--font-size-small);
    color: var(--faint);
  }
  .live-body {
    height: 140px;
    margin: 0;
    padding: 2px 10px 8px;
    overflow-y: auto;
    font-family: var(--font-mono);
    font-size: var(--font-size-small);
    line-height: 1.5;
    white-space: pre-wrap;
    word-break: break-all;
    color: var(--muted);
  }
  pre.stream {
    font-family: var(--font-mono);
    font-size: var(--font-size-ui);
    line-height: 1.5;
    white-space: pre-wrap;
    word-break: break-all;
    max-height: 180px;
    overflow: hidden;
    color: var(--muted);
    mask-image: linear-gradient(to bottom, transparent, #000 28px);
  }
  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }
  .err-tag {
    margin-left: auto;
    font-size: var(--font-size-small);
    color: var(--bg);
    background: var(--bg-invert);
    padding: 1px 6px;
    border-radius: 4px;
  }
  /* 展开/折叠：max-height 过渡 + overflow hidden 硬裁剪（折叠态 0 高度，
     绝无内容泄漏——grid-rows 0fr 技巧在本 Chromium 上裁不住，出过
     "折叠了参数还露出来"的事故）。高度骤变曾是吸底抖动主源，过渡
     让吸底跟随平滑 */
  .dwrap {
    overflow: hidden;
    max-height: 520px;
    transition: max-height 0.2s var(--ease-out);
  }
  .dwrap.closed {
    max-height: 0;
  }
  .detail {
    border-top: 1px solid var(--line);
    padding: 10px 12px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .dwrap.closed .detail {
    border-top-color: transparent;
  }
  .section .label {
    display: block;
    font-size: var(--font-size-small);
    letter-spacing: 0.08em;
    text-transform: uppercase;
    color: var(--faint);
    margin-bottom: 4px;
  }
  /* building 尾预览与 running 全文的可见高度上限统一：阶段切换
     （tail→pretty）不再跳高，配 max-height 过渡进一步抹平 */
  pre {
    font-family: var(--font-mono);
    font-size: var(--font-size-ui);
    line-height: 1.55;
    white-space: pre-wrap;
    word-break: break-all;
    max-height: 180px;
    overflow-y: auto;
    transition: max-height 0.18s var(--ease-out);
  }
  pre.err {
    color: var(--fg);
    text-decoration: underline wavy;
    text-decoration-color: var(--faint);
  }
</style>
