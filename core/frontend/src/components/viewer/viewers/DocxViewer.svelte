<script lang="ts">
  /*
  Word 查看器：docx-preview 按 Word 版式渲染 docx（分页、样式、图片、表格、
  页眉页脚）；旧版 .doc 二进制格式不支持，给出转存提示。
  */

  import { onMount } from 'svelte'
  import type { ResTab } from '../registry'

  let { tab }: { tab: ResTab; active?: boolean } = $props()

  let host: HTMLDivElement | undefined = $state()
  let loading = $state(true)
  let err = $state('')

  onMount(async () => {
    try {
      const buf = await (await fetch('/api/workspace/file?path=' + encodeURIComponent(tab.path ?? ''))).arrayBuffer()
      const mod: any = await import('docx-preview')
      const render = mod.renderAsync ?? mod.default?.renderAsync
      if (!render) throw new Error('docx-preview 加载异常')
      if (!host) throw new Error('渲染容器未就绪')
      await render(buf, host, undefined, {
        className: 'docx',
        inWrapper: true,
        breakPages: true,
        renderHeaders: true,
        renderFooters: true,
        renderFootnotes: true,
        useBase64URL: true,
      })
    } catch (e) {
      err = /\.doc$/i.test(tab.path ?? '')
        ? '旧版 .doc 二进制格式暂不支持预览——请在资源管理器定位后用 Word 打开，或另存为 .docx'
        : `文档解析失败：${(e as Error).message}`
    } finally {
      loading = false
    }
  })
</script>

<div class="viewer">
  <div class="stage" class:hidden={loading || !!err} bind:this={host}></div>
  {#if loading}
    <div class="veil">解析中…</div>
  {:else if err}
    <div class="veil err">{err}</div>
  {/if}
</div>

<style>
  .viewer {
    position: relative;
    display: flex;
    flex-direction: column;
    height: 100%;
    min-height: 0;
    border: 1px solid var(--line);
    border-radius: 12px;
    background: var(--bg-soft);
    overflow: hidden;
  }
  .stage {
    flex: 1;
    min-height: 0;
    overflow: auto;
  }
  .stage.hidden {
    display: none;
  }
  /* docx-preview 的页面容器：页面保持白纸，去掉它自带的灰底与内边距 */
  .stage :global(.docx-wrapper) {
    background: transparent;
    padding: 16px 0;
  }
  .stage :global(.docx-wrapper > section.docx) {
    background: var(--card);
    box-shadow: var(--shadow-2);
    margin-bottom: 16px;
  }
  .veil {
    flex: 1;
    display: grid;
    place-items: center;
    color: var(--faint);
    font-size: var(--font-size-section);
    padding: 0 20px;
    text-align: center;
  }
  .veil.err {
    color: var(--danger);
  }
</style>
