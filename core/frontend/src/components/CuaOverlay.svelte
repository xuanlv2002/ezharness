<script lang="ts">
  /* 电脑接管提示覆盖层（独立透明窗 ?desktop=1&cua=1）：四边呼吸光晕 + 顶部胶囊。
     不接收鼠标（窗口 setIgnoreMouseEvents），仅展示；Esc 退出接管的钩子在 core 侧。 */
  import { onMount } from 'svelte'

  type CuaState = { active?: boolean; app?: string; rootId?: string; since?: number }

  let info = $state<CuaState>({ active: false })
  let tick = $state(0)

  onMount(() => {
    const ez = (window as any).ez
    ez?.cua?.onState?.((v: CuaState) => {
      info = v || { active: false }
    })
    const t = setInterval(() => (tick = Date.now()), 1000)
    return () => clearInterval(t)
  })

  const secs = $derived(info.since && info.active ? Math.max(0, Math.floor((tick - info.since) / 1000)) : 0)
</script>

<svelte:head>
  <title>AI 正在控制电脑</title>
</svelte:head>

{#if info.active}
  <div class="ov" aria-live="polite">
    <div class="glow"></div>
    <div class="pill">
      <span class="dot"></span>
      <span class="txt">AI 正在控制电脑{info.app ? ` · ${info.app}` : ''}</span>
      <span class="time">{secs}s</span>
      <span class="esc"><kbd>Esc</kbd> 退出接管</span>
    </div>
  </div>
{/if}

<style>
  :global(html),
  :global(body),
  :global(#app) {
    background: transparent !important;
    overflow: hidden !important;
    height: 100%;
    width: 100%;
  }
  .ov {
    position: fixed;
    inset: 0;
    pointer-events: none;
    user-select: none;
    font-family: var(--font-ui);
  }
  /* 四边呼吸光晕：多层 inset 阴影 + 缓慢脉冲 */
  .glow {
    position: absolute;
    inset: 0;
    box-shadow:
      inset 0 0 0 2px rgb(255 122 26 / 85%),
      inset 0 0 36px 6px rgb(255 122 26 / 55%),
      inset 0 0 110px 18px rgb(255 122 26 / 28%);
    animation: breathe 2.2s ease-in-out infinite;
  }
  @keyframes breathe {
    0%,
    100% {
      opacity: 0.55;
    }
    50% {
      opacity: 1;
    }
  }
  .pill {
    position: absolute;
    top: 14px;
    left: 50%;
    transform: translateX(-50%);
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 16px 8px 14px;
    border-radius: 999px;
    background: rgb(24 26 32 / 92%);
    color: #fff;
    font-size: 13px;
    line-height: 1;
    box-shadow:
      0 10px 30px rgb(0 0 0 / 35%),
      0 0 0 1px rgb(255 255 255 / 10%) inset;
    white-space: nowrap;
  }
  .dot {
    width: 9px;
    height: 9px;
    border-radius: 50%;
    background: #ff7a1a;
    box-shadow: 0 0 0 0 rgb(255 122 26 / 70%);
    animation: ping 1.4s ease-out infinite;
  }
  @keyframes ping {
    0% {
      box-shadow: 0 0 0 0 rgb(255 122 26 / 70%);
    }
    100% {
      box-shadow: 0 0 0 10px rgb(255 122 26 / 0%);
    }
  }
  .txt {
    font-weight: 600;
  }
  .time {
    opacity: 0.65;
    font-variant-numeric: tabular-nums;
  }
  .esc {
    opacity: 0.85;
    margin-left: 4px;
  }
  kbd {
    display: inline-block;
    padding: 2px 6px;
    margin-right: 4px;
    border-radius: 5px;
    background: rgb(255 255 255 / 16%);
    border: 1px solid rgb(255 255 255 / 22%);
    font-family: var(--font-ui);
    font-size: 11px;
  }
</style>
