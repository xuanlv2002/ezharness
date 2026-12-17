<script lang="ts">
  import { store } from '../lib/store.svelte'
  import type { DecisionData } from '../lib/store.svelte'
  import ToolFace from './ToolFace.svelte'
  import PlanReviewCard from './PlanReviewCard.svelte'

  let { data }: { data: DecisionData } = $props()

  let input = $state('')
  /* 决策完成后自动折叠成一行；点头部可展开回看详情（open 用户操作优先） */
  let open = $state<boolean | null>(null)
  const collapsed = $derived(data.resolved && open !== true)

  function approve(yes: boolean) {
    void store.decideApprove(data, yes, yes ? '' : input)
    input = ''
  }
  function answer() {
    void store.decideAnswer(data, input)
    input = ''
  }
  function cua(action: 'approve' | 'session' | 'whitelist' | 'deny') {
    void store.decideCua(data, action, action === 'deny' ? input : '')
    input = ''
  }
  function takeover(action: 'allow' | 'deny') {
    void store.decideTakeover(data, action, action === 'deny' ? input : '')
    input = ''
  }
  /* 点选即提交：选项文本直接作为回答回传 */
  function decideOption(label: string) {
    void store.decideAnswer(data, label)
  }
</script>

<div class="card enter-float" class:resolved={data.resolved}>
  <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
  <div
    class="head"
    class:foldable={data.resolved}
    onclick={() => {
      if (data.resolved) open = collapsed
    }}
  >
    {#if data.dtype === 'plan'}
      <span class="icon plan">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M4 6h9M4 12h9M4 18h9" />
          <path d="M17 6l1.6 1.6L21.5 4.6" />
        </svg>
      </span>
      <span class="title">任务计划待确认</span>
    {:else if data.dtype === 'approve'}
      <span class="icon approve">?</span>
      <span class="title">审批请求</span>
    {:else if data.dtype === 'mcp-auth'}
      <span class="icon auth">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round">
          <circle cx="8" cy="15" r="4" />
          <path d="M11 12l7-7M16 5l2 2M14 7l2 2" />
        </svg>
      </span>
      <span class="title">MCP 需要授权</span>
    {:else if data.dtype === 'cua'}
      <span class="icon auth">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">
          <rect x="3" y="4" width="18" height="13" rx="2" />
          <path d="M8 20h8M12 17v3" />
        </svg>
      </span>
      <span class="title">{data.cuaMode === 'takeover' ? '电脑接管待确认' : '电脑操作待确认'}</span>
    {:else if data.dtype === 'takeover'}
      <span class="icon auth">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M15 3h6v6M9 21H3v-6M21 3l-7 7M3 21l7-7" />
        </svg>
      </span>
      <span class="title">接管请求</span>
    {:else}
      <span class="icon ask">?</span>
      <span class="title">ez 想问你</span>
    {/if}
    {#if data.forkId}
      <span class="from">⟨{data.forkId}⟩</span>
    {/if}
    {#if data.resolved}
      <span class="resolution">{data.resolution}</span>
      <span class="fold-arrow" class:open={!collapsed}>{collapsed ? '▸' : '▾'}</span>
    {/if}
  </div>

  {#if !collapsed}
  {#if data.dtype === 'plan'}
    <PlanReviewCard {data} />
  {:else}
  <div class="content">
    {#if data.dtype === 'cua'}
      {#if data.cuaMode === 'takeover'}
        <p class="question">AI 想<strong>接管你的电脑</strong>（控制鼠标键盘操作桌面应用）。</p>
        {#if data.purpose}
          <p class="cua-purpose">{data.purpose}</p>
        {/if}
        <p class="cua-note">同意后本轮进入接管状态：屏幕显示「AI 正在控制电脑」提示，按 Esc 退出接管（等同 action=cancel，本轮继续）；只读动作直接执行，有副作用的动作按应用判定（白名单内免确认，名单外再确认）。操作完成后 AI 会自己结束接管，本轮结束也自动退出。</p>
      {:else}
        <p class="question">
          申请在 <b>{data.cuaApp || data.args}</b>
        </p>
        {#if data.purpose}
          <p class="cua-purpose">{data.purpose}</p>
        {/if}
        {#if data.steps && data.steps.length}
          <ol class="cua-steps">
            {#each data.steps as s (s)}
              <li>{s}</li>
            {/each}
          </ol>
        {/if}
        <p class="cua-note">该应用不在白名单。选「仅本会话」：本会话内该应用下次免卡（新分支不继承）。选「加入白名单」：写入「电脑操作」页允许访问白名单，所有会话都生效。</p>
      {/if}
    {:else if data.dtype === 'takeover'}
      <p class="question">
        你已接管{data.takeoverKind === 'browser' ? '浏览器页面' : '共享终端'} <b>{data.takeoverTarget || data.args}</b>。AI 想继续操作它，是否同意让它接管？
      </p>
      <div class="call">
        <span class="tool-name">{data.name}</span>
        <ToolFace name={data.name} raw={data.args} />
      </div>
      <p class="cua-note">同意后会释放你的接管锁，AI 的本次操作继续执行；拒绝则本次调用被拦下，并告知模型暂停操作。</p>
    {:else if data.dtype === 'mcp-auth'}
      <p class="question">
        服务 <b>{data.name}</b> 需要 OAuth 授权才能调用。点「去授权」在浏览器中完成，完成后本次调用会自动继续。
      </p>
      {#if data.err}
        <p class="err">{data.err}</p>
      {/if}
    {:else if data.dtype === 'ask' && data.question}
      <p class="question">{data.question}</p>
      {#if !data.resolved && data.options.length}
        <div class="options">
          {#each data.options as o (o)}
            <button class="opt" onclick={() => decideOption(o)}>{o}</button>
          {/each}
        </div>
      {/if}
    {:else}
      <div class="call">
        <span class="tool-name">{data.name}</span>
        <ToolFace name={data.name} raw={data.args} />
      </div>
    {/if}
  </div>

  {#if !data.resolved}
    {#if data.dtype === 'approve'}
      <!-- 键位提示常驻：回车在填了理由时 = 带理由拒绝，不静默改键 -->
      <p class="hint">填写理由后按 Enter 拒绝；点「批准」放行</p>
      <div class="actions">
        <input
          type="text"
          placeholder="拒绝理由（可选）"
          bind:value={input}
          onkeydown={(e) => {
            e.stopPropagation()
            if (e.key === 'Enter' && !e.isComposing && input.trim()) {
              e.preventDefault()
              approve(false)
            }
          }}
        />
        <button class="btn ghost" onclick={() => approve(false)}>拒绝</button>
        <button class="btn solid" onclick={() => approve(true)}>批准</button>
      </div>
    {:else if data.dtype === 'cua'}
      <p class="hint">{data.cuaMode === 'takeover' ? '填写理由后按 Enter 拒绝；同意点「接管」' : '填写理由后按 Enter 拒绝；同意请选下方两种方式之一'}</p>
      <div class="actions">
        <input
          type="text"
          placeholder="拒绝理由（可选）"
          bind:value={input}
          onkeydown={(e) => {
            e.stopPropagation()
            if (e.key === 'Enter' && !e.isComposing && input.trim()) {
              e.preventDefault()
              cua('deny')
            }
          }}
        />
        {#if data.cuaMode === 'takeover'}
          <button class="btn ghost" onclick={() => cua('deny')}>拒绝</button>
          <button class="btn solid" onclick={() => cua('approve')} title="同意 AI 接管电脑（本轮生效）">接管</button>
        {:else}
          <button class="btn ghost" onclick={() => cua('deny')}>拒绝</button>
          <button class="btn ghost" onclick={() => cua('session')} title="同意本次操作；该应用在本会话内后续免确认卡（新分支不继承）">仅本会话</button>
          <button class="btn solid" onclick={() => cua('whitelist')} title="同意本次操作；并把该应用加入「电脑操作」页允许访问的白名单（全局生效）">加入白名单并同意</button>
        {/if}
      </div>
    {:else if data.dtype === 'takeover'}
      <p class="hint">填写理由后按 Enter 拒绝；同意点「同意接管」</p>
      <div class="actions">
        <input
          type="text"
          placeholder="拒绝理由（可选）"
          bind:value={input}
          onkeydown={(e) => {
            e.stopPropagation()
            if (e.key === 'Enter' && !e.isComposing && input.trim()) {
              e.preventDefault()
              takeover('deny')
            }
          }}
        />
        <button class="btn ghost" onclick={() => takeover('deny')}>拒绝</button>
        <button class="btn solid" onclick={() => takeover('allow')} title="同意 AI 接管（释放你的接管锁，本次调用继续）">同意接管</button>
      </div>
    {:else if data.dtype === 'mcp-auth'}
      <div class="actions right">
        <button class="btn ghost" onclick={() => store.decideMcpAuth(data, false, '已取消')}>取消</button>
        <button class="btn solid" disabled={data.busy} onclick={() => store.decideMcpAuth(data, true, '')}>
          {data.busy ? '等待授权…' : '去授权'}
        </button>
      </div>
    {:else}
      <div class="actions">
        <input
          type="text"
          placeholder="输入回答，Enter 发送"
          bind:value={input}
          onkeydown={(e) => {
            e.stopPropagation()
            if (e.key === 'Enter' && !e.isComposing && input.trim()) answer()
          }}
        />
        <button class="btn solid" onclick={answer}>回答</button>
      </div>
    {/if}
  {/if}
  {/if}
  {/if}
</div>

<style>
  .card {
    margin-left: var(--proc-indent, 40px);
    border: 1px solid var(--line-strong);
    border-radius: 12px;
    overflow: hidden;
    background: var(--bg);
  }
  .card.resolved {
    border-color: var(--line);
    opacity: 0.75;
  }
  .head {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 6px 12px;
    border-bottom: 1px solid var(--line);
    background: var(--bg-soft);
  }
  .head.foldable {
    cursor: pointer;
  }
  .head.foldable:hover {
    background: color-mix(in srgb, var(--bg-soft) 60%, var(--bg));
  }
  .fold-arrow {
    margin-left: auto;
    color: var(--faint);
    font-size: var(--font-size-small);
  }
  .icon {
    display: grid;
    place-items: center;
    width: 18px;
    height: 18px;
    font-family: var(--font-mono);
    font-size: var(--font-size-small);
    font-weight: 700;
    border: 1px solid var(--line-strong);
    border-radius: 5px;
  }
  .icon svg {
    width: 11px;
    height: 11px;
  }
  .icon.auth {
    color: var(--accent);
    border-color: color-mix(in srgb, var(--accent) 40%, var(--line-strong));
  }
  .icon.plan {
    color: var(--accent);
    border-color: color-mix(in srgb, var(--accent) 40%, var(--line-strong));
  }
  .title {
    font-size: var(--font-size-section);
    font-weight: 600;
  }
  .from {
    font-family: var(--font-mono);
    font-size: var(--font-size-small);
    color: var(--accent);
  }
  .resolution {
    margin-left: auto;
    font-size: var(--font-size-ui);
    color: var(--muted);
    font-family: var(--font-mono);
    max-width: 320px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .content {
    padding: 12px 14px;
  }
  .question {
    font-size: var(--font-size-body);
    white-space: pre-wrap;
  }
  .question b {
    font-weight: 700;
    font-family: var(--font-mono);
  }
  .cua-purpose {
    margin-top: 8px;
    font-size: var(--font-size-section);
    color: var(--fg);
    white-space: pre-wrap;
  }
  .cua-steps {
    margin: 8px 0 0;
    padding-left: 20px;
    font-size: var(--font-size-ui);
    color: var(--muted);
    display: flex;
    flex-direction: column;
    gap: 3px;
  }
  .cua-note {
    margin-top: 10px;
    font-size: var(--font-size-small);
    color: var(--faint);
  }
  .err {
    margin-top: 8px;
    font-size: var(--font-size-ui);
    color: #dc2626;
    word-break: break-word;
  }
  /* 选项按钮：点选即提交，与输入框自由输入二选一 */
  .options {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    margin-top: 10px;
  }
  .opt {
    border: 1px solid var(--line-strong);
    border-radius: 999px;
    background: transparent;
    padding: 6px 16px;
    font-size: var(--font-size-section);
    font-weight: 500;
    cursor: pointer;
    transition:
      background var(--dur-fast) var(--ease-out),
      color var(--dur-fast) var(--ease-out);
  }
  .opt:hover {
    background: var(--bg-invert);
    color: var(--fg-invert);
  }
  .call {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .tool-name {
    font-family: var(--font-mono);
    font-size: var(--font-size-section);
    font-weight: 700;
  }
  /* 键位提示：常驻一行小字，让「回车=拒绝」可见 */
  .hint {
    padding: 0 14px 8px;
    font-size: var(--font-size-small);
    color: var(--faint);
  }
  .actions {
    display: flex;
    gap: 8px;
    padding: 10px 14px;
    border-top: 1px solid var(--line);
  }
  /* 无输入框的动作行（mcp-auth）：按钮靠右 */
  .actions.right {
    justify-content: flex-end;
  }
  .actions.right .btn[disabled] {
    opacity: 0.6;
  }
  .actions input {
    flex: 1;
    min-width: 0;
    border: 1px solid var(--line);
    border-radius: 8px;
    padding: 7px 10px;
    font-family: inherit;
    font-size: var(--font-size-section);
    outline: none;
    transition: border-color var(--dur-fast) var(--ease-out);
  }
  .actions input:focus {
    border-color: var(--line-strong);
  }
  .btn {
    border: 1px solid var(--line-strong);
    background: transparent;
    border-radius: 8px;
    padding: 7px 14px;
    font-size: var(--font-size-section);
    font-weight: 500;
    transition:
      background var(--dur-fast) var(--ease-out),
      color var(--dur-fast) var(--ease-out);
  }
  .btn.solid {
    background: var(--bg-invert);
    color: var(--fg-invert);
  }
  .btn.ghost:hover {
    background: var(--bg-invert);
    color: var(--fg-invert);
  }
  .btn.solid:hover {
    opacity: 0.85;
  }
</style>
