<script lang="ts">
  import { marked } from 'marked'
  import DOMPurify from 'dompurify'
  import { api, type ImagePayload } from '../lib/api'
  import { cachedMarkdown } from '../lib/markdown'
  import { fileBaseName, isImagePath, isTextFilePath, splitLineAnchor } from '../lib/textfile'
  import { fileMeta, fmtBytes, fmtDuration } from '../lib/filemeta'
  import { openAppWindow } from '../lib/apps'
  import type { CallbackMessageMeta } from '../lib/callbackMessage'
  import { store } from '../lib/store.svelte'

  let {
    text,
    images,
    files,
    fileRefs,
    reasoning = '',
    streaming = false,
    role,
    bare = false,
    eager = false,
    callback,
    onFork,
  }: {
    text: string
    images?: ImagePayload[]
    files?: { name: string; path?: string }[]
    fileRefs?: { path: string; count: number }[]
    reasoning?: string
    streaming?: boolean
    role: 'user' | 'assistant'
    bare?: boolean /* 无头像形态：回复组内由组头提供唯一头像 */
    eager?: boolean /* 主时间线窗口有限，正文全部渲染：避免首次上滚时占位换真身的高度闪动 */
    callback?: CallbackMessageMeta /* 定时回调投递的用户消息：特殊卡头 */
    onFork?: () => void
  } = $props()

  marked.setOptions({ breaks: true, gfm: true })

  /* markdown 渲染走共享缓存：历史消息反复挂载（切页、回聊天页）时重复
     parse+sanitize 是主要卡顿源。 */
  const renderMd = (src: string) => DOMPurify.sanitize(marked.parse(src) as string)

  /* 回调卡头的时间：元数据是后端本机时区 YYYY-MM-DD HH:MM:SS，列表里缩到分。 */
  function callbackTime(at: string): string {
    const m = at.match(/^(\d{4})-(\d{2})-(\d{2})[ T](\d{2}):(\d{2})/)
    return m ? `${m[2]}-${m[3]} ${m[4]}:${m[5]}` : at
  }

  /* <$supper_url> 占位语法：http(s)/term://app://browser://file:// 按类型渲染成 chip（file:// 附件卡 + 文件夹卡 meta 异步识别）；流式未闭合按原文转义 */
  const escHtml = (s: string) =>
    s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;')

  const AUDIO_RE = /\.(mp3|wav|ogg|flac|m4a|aac|opus)$/i
  const VIDEO_RE = /\.(mp4|webm|mov|mkv|avi|m4v)$/i

  /* 文档卡的类型标签（按扩展名，未知回落「文件」） */
  const DOC_LABELS: Record<string, string> = {
    pdf: 'PDF 文档',
    ppt: '演示文稿', pptx: '演示文稿',
    doc: 'Word 文档', docx: 'Word 文档',
    xls: '表格', xlsx: '表格', xlsm: '表格', csv: '表格', ods: '表格',
    md: 'Markdown', markdown: 'Markdown',
    txt: '文本', log: '文本', json: 'JSON',
  }

  function extOf(p: string): string {
    const base = fileBaseName(p).toLowerCase()
    const i = base.lastIndexOf('.')
    return i > 0 ? base.slice(i + 1) : ''
  }

  const ICON_MUSIC =
    '<path d="M9 18V6l10-2v12"/><circle cx="6.5" cy="18" r="2.5"/><circle cx="16.5" cy="16" r="2.5"/>'
  const ICON_VIDEO = '<rect x="3" y="5" width="18" height="14" rx="2"/><path d="M10 9.5l5 2.5-5 2.5z"/>'
  const ICON_FOLDER = '<path d="M3 8a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v7a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/>'

  /* file:// 内文是 URL，空格等按惯例被百分号编码（mac 数据目录在
     ~/Library/Application Support，agent 一律写 %20）；映射到文件系统
     路径前先解码。裸 % 解码失败（文件名里就有 %）保留原文 */
  function decodePath(s: string): string {
    try {
      return decodeURIComponent(s)
    } catch {
      return s
    }
  }

  /* file:// 附件卡（按类型特殊渲染）：图片大缩略图、音/视频内嵌播放器、
     办公文档类型块（页数/大小由后端 meta 异步补齐）。整卡点击开资源页；
     播放器自己的点击不触发（onBodyClick 跳过 audio/video）。 */
  function fileChip(raw: string): string {
    raw = decodePath(raw)
    const { path: p, line, endLine } = splitLineAnchor(raw)
    /* 目录路径常带尾斜杠，fileBaseName 取不到名字——先去掉再取 */
    const clean = p.replace(/[\\/]+$/, '')
    const name = escHtml(fileBaseName(clean) || clean || p)
    const url = `/api/workspace/file?path=${encodeURIComponent(p)}`
    const attrs = (extra = '') =>
      `class="supper-url act fcard${extra}" data-supper-kind="file" data-supper-id="${escHtml(raw)}" role="button" tabindex="0" title="${escHtml(raw)}"`
    if (isImagePath(p)) {
      return `<span ${attrs(' image')} data-ftype="image"><img class="fimg" src="${url}" alt="" loading="lazy"><span class="frow"><span class="fname">${name}</span><span class="fmeta">图片</span></span></span>`
    }
    const icon = (body: string) =>
      `<svg class="fico" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">${body}</svg>`
    const frow = (body: string, label: string) =>
      `<span class="frow">${icon(body)}<span class="fname">${name}</span><span class="fmeta">${label}</span></span>`
    if (p !== clean) {
      return `<span ${attrs(' doc dir')} data-ftype="dir"><span class="ftile">${icon(ICON_FOLDER)}</span><span class="fcol"><span class="fname">${name}</span><span class="fmeta">文件夹</span></span></span>`
    }
    if (AUDIO_RE.test(p)) {
      return `<span ${attrs(' media')} data-ftype="audio">${frow(ICON_MUSIC, '音频')}<audio controls preload="metadata" src="${url}"></audio></span>`
    }
    if (VIDEO_RE.test(p)) {
      return `<span ${attrs(' media')} data-ftype="video">${frow(ICON_VIDEO, '视频')}<video controls preload="metadata" src="${url}"></video></span>`
    }
    const ext = extOf(p)
    const anchor = line ? (endLine && endLine !== line ? `第 ${line}-${endLine} 行` : `第 ${line} 行`) : ''
    const label = anchor || DOC_LABELS[ext] || (isTextFilePath(p) ? '文本' : '文件')
    const tile = escHtml((ext || 'FILE').toUpperCase().slice(0, 4))
    return `<span ${attrs(' doc')} data-need-meta="1"><span class="ftile">${tile}</span><span class="fcol"><span class="fname">${name}</span><span class="fmeta">${label}</span></span></span>`
  }
  marked.use({
    extensions: [
      {
        name: 'supperUrl',
        level: 'inline',
        start(src: string) {
          return src.indexOf('<$supper_url>')
        },
        tokenizer(src: string) {
          const m = src.match(/^<\$supper_url>([\s\S]*?)<\/\$supper_url>/)
          if (!m) return undefined
          return { type: 'supperUrl', raw: m[0], text: m[1].trim() }
        },
        renderer(token: any) {
          const t = String(token.text ?? '')
          const b = escHtml(t)
          if (/^https?:\/\//i.test(t)) {
            /* 指向 svg/gif 的链接直接给内嵌预览（矢量/动画保持原样） */
            if (/\.(svg|gif)(?:[?#].*)?$/i.test(t)) {
              return `<span class="supper-url imgurl"><img src="${b}" alt="" loading="lazy"><a href="${b}" data-supper-url="${b}">${b}</a></span>`
            }
            return `<a class="supper-url" data-supper-url="${b}" href="${b}">${b}</a>`
          }
          /* 终端/快应用/浏览器的 chip 前缀统一用线框 SVG（不用 ▤▶▣ 文本符号） */
          const chipIcon = (body: string) =>
            `<svg class="fico" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">${body}</svg>`
          let m = t.match(/^term:\/\/([^\s]+)$/i)
          if (m) {
            const id = escHtml(m[1])
            const ico = chipIcon('<path d="M5 8l4 4-4 4"/><path d="M12 16.5h7"/>')
            return `<span class="supper-url act" data-supper-kind="term" data-supper-id="${id}" role="button" tabindex="0">${ico}终端 ${id}</span>`
          }
          m = t.match(/^app:\/\/([^\s]+)$/i)
          if (m) {
            const id = escHtml(m[1])
            const ico = chipIcon('<rect x="3" y="5" width="18" height="14" rx="2"/><path d="M3 9h18"/>')
            return `<span class="supper-url act" data-supper-kind="app" data-supper-id="${id}" role="button" tabindex="0">${ico}快应用 ${id}</span>`
          }
          m = t.match(/^browser:\/\/([^\s]+)$/i)
          if (m) {
            const id = escHtml(m[1])
            const ico = chipIcon(
              '<circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3a15 15 0 0 1 0 18M12 3a15 15 0 0 0 0 18"/>',
            )
            return `<span class="supper-url act" data-supper-kind="browser" data-supper-id="${id}" role="button" tabindex="0">${ico}浏览器 ${id}</span>`
          }
          m = t.match(/^file:\/\/(.+)$/i)
          if (m) return fileChip(m[1].trim())
          return `<a class="supper-url" data-supper-url="${b}">${b}</a>`
        },
      },
    ],
  })

  /* term:// / app:// / file:// chip 点击委托（{@html} 渲染无法直接绑事件） */
  function onBodyClick(e: MouseEvent) {
    /* 音/视频卡里的播放器自己处理点击（播放、拖动进度），不打开资源页 */
    if ((e.target as HTMLElement).closest('audio,video')) return
    const el = (e.target as HTMLElement).closest<HTMLElement>('span[data-supper-kind]')
    if (!el) return
    const kind = el.dataset.supperKind
    const id = el.dataset.supperId || ''
    if (kind === 'term') {
      store.openTermAt(id)
    } else if (kind === 'browser') {
      store.openBrowserAt(id)
    } else if (kind === 'app') {
      /* 对话里的 app:// chip 走独立窗口（与快应用页启动一致）；只有左侧
         钉住菜单才在主窗口内嵌展示 */
      openAppWindow(id).catch((err: unknown) => (store.showToast(`打开快应用失败：${(err as Error).message}`, 'err')))
    } else if (kind === 'file') {
      /* 文件夹优先在右侧资源抽屉定位；文件按类型路由（registry）：文本
         进编辑器、图片进画板、html/pdf 有专属查看器、其余占位提示 */
      if (el.dataset.ftype === 'dir') store.openDirAt(id)
      else store.openFileAt(id)
    }
  }

  /* 流式期思考只渲染尾部：超长思考逐 chunk 全文重排会卡死页面
     （每 chunk O(n)，累计 O(n²)）；结束后恢复全文 */
  const reasoningView = $derived(streaming ? reasoning.slice(-1200) : reasoning)

  /* 流式期正文同理分头/尾两段：每个 delta 全文 parse+sanitize+innerHTML
     重建是 O(n²)，长输出时主线程被打满——页面卡死无法滚动，积压的
     增量随后一次涌出。切段点取尾部窗口外的最后一个空行（块边界，且
     不落在未闭合代码围栏内），cut 不变头段不重算也不重建 DOM，尾段
     每 delta 重排（长度有界）。流结束定格切点，只重排尾段。 */
  const STREAM_TAIL = 2400
  /* cut 前进的迟滞余量：text 只在尾部追加（前缀不变），尾窗未超
     STREAM_TAIL+CUT_HYST 前沿用旧 cut——避免每 delta 都重找边界导致
     头段全文重 parse */
  const CUT_HYST = 4096
  let lastCut = -1

  function streamCut(src: string): number {
    if (lastCut > 0 && src.length - lastCut <= STREAM_TAIL + CUT_HYST) return lastCut
    const max = src.length - STREAM_TAIL
    if (max <= 0) return 0
    /* 只在空行切：单换行/硬切会把同一个段落拆成两段，渲染多出一个空行 */
    let cut = src.lastIndexOf('\n\n', max)
    if (cut <= 0) return 0
    let fences = 0
    let openFence = -1
    for (let i = 0; i < cut; ) {
      if (src.startsWith('```', i)) {
        fences++
        if (fences % 2 === 1) openFence = i
      }
      const nl = src.indexOf('\n', i)
      if (nl === -1 || nl >= cut) break
      i = nl + 1
    }
    /* 切点落在未闭合围栏里：退到围栏起点；围栏从文件头开始则不分段 */
    if (fences % 2 === 1) cut = openFence > 0 ? openFence : 0
    if (cut <= 0) return 0
    lastCut = cut
    return cut
  }

  let headCache = { cut: -1, html: '' }
  const streamView = $derived.by(() => {
    if (!text) return null
    /* 流式期切段前进；结束后定格在缓存切点——头段解析结果与 DOM 原样
       复用，只重排尾段（收尾不全文重排，长输出结束不卡顿） */
    const cut = streaming ? streamCut(text) : headCache.cut
    if (cut < 0) return null // 无缓存（回放/历史重建的消息）：走 mdHtml 全文
    if (headCache.cut !== cut) {
      const head = cut > 0 ? DOMPurify.sanitize(marked.parse(text.slice(0, cut)) as string) : ''
      headCache = { cut, html: head }
    }
    return { head: headCache.html, tail: DOMPurify.sanitize(marked.parse(text.slice(cut)) as string) }
  })

  /* 无流式头缓存的重建消息的全文渲染（XSS 消毒）；mermaid 在流结束后由 effect 替换渲染 */
  const mdHtml = $derived(text && !streaming ? cachedMarkdown(text, renderMd) : '')

  /* 超长全文一次性 parse+innerHTML 会长时间占死主线程（历史重建时全部
     消息同帧全量渲染,表现为卡死后突然全部涌出）——超过阈值只渲染
     头尾两段+折叠提示,点击才展开全文(用户自选承担这次开销) */
  const FULL_LIMIT = 48 * 1024
  const HEAD_KEEP = 24 * 1024
  const TAIL_KEEP = 12 * 1024
  let expanded = $state(false)
  const clipped = $derived(!streaming && !streamView && !expanded && text.length > FULL_LIMIT)
  const clipHtml = $derived.by(() => {
    if (!clipped) return null
    let cut = text.lastIndexOf('\n\n', HEAD_KEEP)
    if (cut <= 0) cut = HEAD_KEEP
    let tailStart = text.indexOf('\n\n', text.length - TAIL_KEEP)
    if (tailStart < cut) tailStart = text.length
    return {
      hidden: tailStart - cut,
      head: cachedMarkdown(text.slice(0, cut), renderMd),
      tail: cachedMarkdown(text.slice(tailStart), renderMd),
    }
  })
  const reasoningClipped = $derived(streaming && reasoning.length > 1200)

  /* 附件卡图片加载失败（文件被删/不可读）：藏掉破图并在角标给出状态 */
  function onThumbError(e: Event) {
    const el = e.target
    if (!(el instanceof HTMLImageElement)) return
    const card = el.closest<HTMLElement>('span.fcard[data-ftype="image"]')
    if (card) {
      el.style.display = 'none'
      const meta = card.querySelector<HTMLElement>('.fmeta')
      if (meta) meta.textContent = '图片无法预览'
      return
    }
    if (el.closest('span.supper-url')) el.style.display = 'none'
  }

  /* 用户气泡：超过高度折叠，按内容实际高度判断（与字号/换行无关） */
  const USER_BUBBLE_MAX_HEIGHT = 280
  let userBubbleEl = $state<HTMLDivElement>()
  let userExpanded = $state(false)
  let userClipped = $state(false)
  $effect(() => {
    text
    const bubbleEl = userBubbleEl
    if (!bubbleEl || userExpanded) return
    userClipped = bubbleEl.scrollHeight > USER_BUBBLE_MAX_HEIGHT + 1
  })

  let bodyEl: HTMLDivElement | undefined = $state()
  let mmdSeq = 0

  /* ── 附件卡的异步补料：文档卡补页数/大小，图片补尺寸，音视频补时长 ── */
  /* decorateChips 把暂缺的元数据补进卡片角标（节点已换代/卸载后丢弃结果） */
  function decorateChips() {
    const root = bodyEl
    if (!root) return
    root.querySelectorAll<HTMLElement>('span.fcard[data-need-meta]').forEach((card) => {
      if (card.dataset.metaDone) return
      card.dataset.metaDone = '1'
      const p = splitLineAnchor(card.dataset.supperId || '').path
      const meta = card.querySelector<HTMLElement>('.fmeta')
      if (!p || !meta) return
      const label = meta.textContent || '文件'
      void fileMeta(p).then((m) => {
        if (!card.isConnected) return
        /* 路径上看不出目录（没有扩展名约定），meta 回了才换成文件夹卡 */
        if (m.dir) {
          card.classList.add('dir')
          card.dataset.ftype = 'dir'
          const tile = card.querySelector<HTMLElement>('.ftile')
          if (tile) {
            tile.innerHTML = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">${ICON_FOLDER}</svg>`
          }
          meta.textContent = '文件夹'
          return
        }
        const bits = [label]
        if (m.pages) bits.push(`${m.pages} 页`)
        const size = fmtBytes(m.size)
        if (size) bits.push(size)
        meta.textContent = bits.join(' · ')
      })
    })
  }

  /* 流式期每个 delta 都会重排 HTML：补料延迟合并，只处理还没补过的卡 */
  let chipTimer: ReturnType<typeof setTimeout> | undefined
  $effect(() => {
    void mdHtml
    void streamView
    void clipHtml
    void renderBody
    clearTimeout(chipTimer)
    chipTimer = setTimeout(decorateChips, 120)
  })
  $effect(() => () => clearTimeout(chipTimer))

  /* 图片卡：加载完补自然尺寸 */
  function onThumbLoad(e: Event) {
    const el = e.target
    if (!(el instanceof HTMLImageElement)) return
    const card = el.closest<HTMLElement>('span.fcard[data-ftype="image"]')
    const meta = card?.querySelector<HTMLElement>('.fmeta')
    if (!meta || !el.naturalWidth) return
    meta.textContent = `图片 · ${el.naturalWidth}×${el.naturalHeight}`
  }

  /* 音/视频卡：元数据加载完补时长（loadedmetadata 不冒泡，模板用捕获相） */
  function onMediaMeta(e: Event) {
    const el = e.target
    if (!(el instanceof HTMLMediaElement)) return
    const card = el.closest<HTMLElement>('span.fcard.media')
    const meta = card?.querySelector<HTMLElement>('.fmeta')
    if (!meta || !Number.isFinite(el.duration) || el.duration <= 0) return
    meta.textContent = `${el.tagName === 'AUDIO' ? '音频' : '视频'} · ${fmtDuration(el.duration)}`
  }

  /* 分身抽屉是完整执行记录，离屏正文先占位、滚到附近再建 DOM；主时间线
     窗口有限（10/5 轮），走 eager 全量渲染，避免首次上滚时占位换真身闪动。 */
  let nearView = $state(streaming)
  const renderBody = $derived(streaming || eager || nearView)
  /* 占位高度按字数粗估（只影响离屏区域的滚动条长度，进入视区即换真身） */
  const placeholderH = $derived(Math.min(560, Math.max(48, Math.round(text.length / 40) * 18)))
  $effect(() => {
    if (renderBody || !bodyEl) return
    const el = bodyEl
    const io = new IntersectionObserver(
      (entries) => {
        if (!entries.some((e) => e.isIntersecting)) return
        nearView = true
        io.disconnect()
      },
      { rootMargin: '800px 0px' },
    )
    io.observe(el)
    return () => io.disconnect()
  })

  /* mermaid 代码块 → svg：动态加载（包体大，不占首屏）；语法错误保留源码块。
     只在正文真正渲染后跑（懒渲染已把离屏消息挡掉）。 */
  $effect(() => {
    if (streaming || !renderBody || !bodyEl) return
    /* 与模板同源：超长消息走 clipHtml 时不要额外计算全文 mdHtml */
    const html = streamView ? streamView.head + streamView.tail : clipHtml ? clipHtml.head + clipHtml.tail : mdHtml
    if (!html.includes('language-mermaid')) return
    void renderMermaids(bodyEl)
  })

  async function renderMermaids(root: HTMLElement) {
    const blocks = [...root.querySelectorAll('pre > code.language-mermaid')] as HTMLElement[]
    if (!blocks.length) return
    const mermaid = (await import('mermaid')).default
    mermaid.initialize({ startOnLoad: false, theme: 'neutral', securityLevel: 'strict' })
    for (const code of blocks) {
      const pre = code.parentElement
      if (!pre || (pre as HTMLElement).dataset.mmd === '1') continue
      ;(pre as HTMLElement).dataset.mmd = '1'
      try {
        const { svg } = await mermaid.render('mmd-' + ++mmdSeq, code.textContent ?? '')
        const box = document.createElement('div')
        box.className = 'mermaid-box'
        box.innerHTML = svg
        pre.replaceWith(box)
      } catch {
        delete (pre as HTMLElement).dataset.mmd
      }
    }
  }

  let copied = $state(false)

  async function copyText() {
    try {
      await navigator.clipboard.writeText(text)
      copied = true
      setTimeout(() => (copied = false), 1500)
      store.showToast('已复制')
    } catch {
      store.showToast('复制失败：剪贴板不可用', 'err')
    }
  }

  /* 附件预览地址（工作目录文件服务；带版本参数——画板写回后强制刷新） */
  const fileUrl = (p?: string) =>
    p ? `/api/workspace/file?path=${encodeURIComponent(p)}${(store.imgVer[p] ?? 0) ? `&v=${store.imgVer[p]}` : ''}` : ''
</script>

{#if role === 'user'}
  <div class="user enter-rise">
    <div class="ucontent" class:cb={!!callback}>
      {#if callback}
        <div class="cbbar">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
            <circle cx="12" cy="12" r="9" />
            <path d="M12 7v5l3 2" />
          </svg>
          <span class="cblabel">定时回调</span>
          <span class="cbtitle" title={callback.title}>{callback.title}</span>
          {#if callback.at}<span class="cbtime">{callbackTime(callback.at)}</span>{/if}
          {#if callback.taskId}
            <button class="cbopen" onclick={() => store.openCallbackTask(callback.taskId)} title="打开回调任务详情">查看任务</button>
          {/if}
        </div>
      {/if}
      {#if files?.length}
        <div class="fchips">
          {#each files as f, i (i)}
            <button class="fchip"
              onclick={() => f.path && store.openFileAt(f.path)}
              title={f.path ? `${f.path}（点击在资源页打开——图片可编辑写回）` : f.name} disabled={!f.path}>
              {#if isImagePath(f.name)}
                {#if f.path}
                  <img src={fileUrl(f.path)} alt={f.name} loading="lazy" />
                {:else}
                  <span class="fico"><svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="5" width="18" height="14" rx="2" /><circle cx="8.5" cy="10" r="1.5" /><path d="M21 15l-5-5L5 19" /></svg></span>
                {/if}
              {:else}
                <span class="fico"><svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z" /><path d="M14 3v5h5" /></svg></span>
              {/if}
              <span class="fname">{f.name}</span>
            </button>
          {/each}
        </div>
      {/if}
      {#if fileRefs?.length}
        <div class="fchips">
          {#each fileRefs as r, i (i)}
            <button class="fchip ref" onclick={() => store.openFileAt(r.path)} title={`${r.path}（点击在资源页打开）`}>
              <span class="fico"><svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="M10 13a5 5 0 0 0 7.5.5l3-3a5 5 0 0 0-7-7l-1.5 1.5" /><path d="M14 11a5 5 0 0 0-7.5-.5l-3 3a5 5 0 0 0 7 7l1.5-1.5" /></svg></span>
              <span class="fname">{r.path.split(/[/\\]/).pop()}{r.count > 1 ? ` · ${r.count} 条标注` : r.count === 1 ? ' · 1 条标注' : ''}</span>
            </button>
          {/each}
        </div>
      {/if}
      {#if images?.length}
        <div class="imgs">
          {#each images as img, i (i)}
            <img src={`data:${img.mimeType};base64,${img.data}`} alt="附件图片 {i + 1}" loading="lazy"
              onclick={() => void store.openBase64Draft(`data:${img.mimeType};base64,${img.data}`, `图片 ${i + 1}.png`)}
              title="转为画板草稿编辑" />
          {/each}
        </div>
      {/if}
      {#if text}
        <div class="bubble" class:clipped={userClipped && !userExpanded} class:unfolded={userExpanded}>
          <div class="bubbletext" bind:this={userBubbleEl}>{text}</div>
        </div>
      {/if}
      {#if userClipped || onFork}
        <div class="uactions">
          {#if userClipped}
            <button class="more" onclick={() => (userExpanded = !userExpanded)}>
              {userExpanded ? '收起' : '展开全文'}
            </button>
          {/if}
          {#if onFork}
            <button class="forkbtn" onclick={onFork} title="从这条消息分叉：复制到此为止的对话，开一条新分支继续">
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                <circle cx="6" cy="5" r="2" /><circle cx="6" cy="19" r="2" /><circle cx="18" cy="7" r="2" />
                <path d="M6 7v10M18 9v2a4 4 0 0 1-4 4H8" />
              </svg>
              分叉
            </button>
          {/if}
        </div>
      {/if}
    </div>
  </div>
{:else}
  <div class="assistant" class:bare>
    {#if !bare}<span class="tag">ez</span>{/if}
    <div class="body">
      {#if reasoning}
        <details class="reasoning">
          <summary>思考 · {reasoning.length} 字</summary>
          {#if reasoningClipped}<div class="rclip">…（流式中，前文暂折叠，结束后展开全文）</div>{/if}
          <div class="reasoning-text">{reasoningView}</div>
        </details>
      {/if}
      {#if text}
        <div
          class="md"
          class:live={streaming}
          class:eager
          bind:this={bodyEl}
          onclick={onBodyClick}
          onerrorcapture={onThumbError}
          onloadcapture={onThumbLoad}
          onloadedmetadatacapture={onMediaMeta}
        >
          {#if !renderBody}
            <!-- 离屏占位：滚进 800px 预加载区后替换为真正的 markdown -->
            <div class="md-skel" style:height="{placeholderH}px" aria-hidden="true"></div>
          {:else if streamView}
            <!-- 头/尾分节点：cut 不变时头段 DOM 不重建，delta 只重排尾段 -->
            {#if streamView.head}{@html streamView.head}{/if}{@html streamView.tail}
          {:else if clipHtml}
            {@html clipHtml.head}
            <button class="clipbtn" onclick={() => (expanded = true)}>
              …中间 {Math.max(1, Math.round(clipHtml.hidden / 1000))}k 字已折叠，点击展开全文（共 {Math.round(text.length / 1000)}k 字）
            </button>
            {@html clipHtml.tail}
          {:else}
            {@html mdHtml}
          {/if}
        </div>
        <div class="foot">
          {#if streaming}<span class="caret"></span>{/if}
          {#if onFork}
            <button class="forkbtn" onclick={onFork} title="从这条消息分叉：复制到此为止的对话，开一条新分支继续">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <circle cx="6" cy="5" r="2" /><circle cx="6" cy="19" r="2" /><circle cx="18" cy="7" r="2" />
              <path d="M6 7v10M18 9v2a4 4 0 0 1-4 4H8" />
            </svg>
            分叉
          </button>
          {/if}
          <button class="copy" onclick={copyText} title="复制原文">
            {copied ? '已复制 ✓' : '复制'}
          </button>
        </div>
      {:else if streaming}
        <div class="text"><span class="caret"></span></div>
      {:else if onFork}
        <!-- 纯思考消息（无正文）：分叉钮悬浮右下不占布局高度，思考与
             后续工具卡紧凑衔接；锚点是同一条消息 -->
        <button class="forkbtn floating" onclick={onFork} title="从这条消息分叉：复制到此为止的对话，开一条新分支继续">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <circle cx="6" cy="5" r="2" /><circle cx="6" cy="19" r="2" /><circle cx="18" cy="7" r="2" />
              <path d="M6 7v10M18 9v2a4 4 0 0 1-4 4H8" />
            </svg>
            分叉
          </button>
      {/if}
    </div>
  </div>
{/if}

<style>
  .user,
  .assistant {
    display: flex;
    gap: 14px;
    align-items: flex-start;
  }
  /* 用户消息右对齐：自己的话靠右，与助手内容左右分列 */
  .user {
    position: relative;
    justify-content: flex-end;
  }
  /* 分叉按钮：与复制按钮同款弱化样式，hover 显形 */
  .forkbtn {
    flex: none;
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: var(--font-size-small);
    color: var(--faint);
    padding: 2px 8px;
    border-radius: 6px;
    opacity: 0;
    transition:
      opacity var(--dur-fast) var(--ease-out),
      color var(--dur-fast) var(--ease-out);
  }
  .forkbtn svg {
    width: 12px;
    height: 12px;
  }
  /* 气泡下方操作行：展开全文在前，分叉在其右；无展开全文时分叉靠左。
     该行在气泡之外，不参与气泡宽度计算 */
  .uactions {
    display: flex;
    align-items: center;
    gap: 10px;
    margin-top: -2px;
  }
  /* 纯思考块的分叉钮：悬浮思考卡右下，不占布局高度 */
  .forkbtn.floating {
    position: absolute;
    right: 0;
    bottom: 2px;
  }
  .user:hover .forkbtn,
  .assistant:hover .forkbtn,
  .forkbtn:focus-visible {
    opacity: 1;
  }
  /* hover 分叉按钮时高亮所属消息：user/assistant 按钮垂直相邻，
     不高亮难以分辨"分叉到哪条"（误点即多带一条回复） */
  .user:has(.forkbtn:hover) .bubble,
  .user:has(.forkbtn:focus-visible) .bubble {
    outline: 1px solid color-mix(in srgb, var(--accent) 55%, transparent);
    outline-offset: 2px;
  }
  .assistant:has(.forkbtn:hover) .body,
  .assistant:has(.forkbtn:focus-visible) .body {
    outline: 1px solid color-mix(in srgb, var(--accent) 55%, transparent);
    outline-offset: 4px;
    border-radius: 6px;
  }
  .forkbtn:hover {
    color: var(--accent);
    background: var(--bg-soft);
  }
  /* 非组内助手（分身面板）的「ez」徽章 */
  .tag {
    flex: none;
    display: grid;
    place-items: center;
    width: 36px;
    height: 36px;
    margin-top: 1px;
    font-size: var(--font-size-ui);
    font-weight: 700;
    border: 1px solid var(--line-strong);
    border-radius: 8px;
    background: var(--bg);
    color: var(--fg);
  }
  /* 用户气泡：与左侧菜单选中项同一套材质（细边 + 内高光 + 轻投影）。
     折叠裁剪与渐隐只作用在内层文本上，边框/阴影始终完整 */
  .bubble {
    background: var(--sel-bg);
    color: var(--fg);
    border: 1px solid var(--sel-border);
    border-radius: var(--radius-lg);
    box-shadow: var(--sel-shadow);
    overflow: hidden;
    transition: border-color var(--dur-fast) var(--ease-out);
  }
  .bubble:hover {
    border-color: color-mix(in srgb, var(--fg) 9%, transparent);
  }
  .bubbletext {
    padding: 10px 14px;
    white-space: pre-wrap;
    /* anywhere 才会参与 min-content：长命令/路径不把主列的最小宽度撑大 */
    overflow-wrap: anywhere;
    max-height: 280px;
    overflow: hidden;
  }
  .bubble.unfolded .bubbletext {
    max-height: none;
  }
  /* 折叠态底部渐隐，提示还有内容 */
  .bubble.clipped .bubbletext {
    mask-image: linear-gradient(to bottom, #000 calc(100% - 48px), transparent);
  }
  .more {
    font-size: var(--font-size-small);
    color: var(--accent);
    padding: 2px 4px;
  }
  .more:hover {
    text-decoration: underline;
  }
  /* 多模态图片：缩略网格（点击原生放大交给浏览器，保持零依赖）。
     宽度上限挂这里（参照 .user 的确定宽度）——bubble 的百分比若参照
     fit-content 的本容器会循环依赖，解析成极窄宽度致文字竖排 */
  .ucontent {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 6px;
    min-width: 0;
    /* 左侧恒定预留分叉按钮位：气泡不顶满整列，宽度也不随按钮渲染变化 */
    max-width: calc(100% - 62px);
  }
  /* 定时回调消息：卡头 + 左侧强调线的正文气泡，与普通用户输入区分 */
  .cbbar {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    max-width: 100%;
    padding: 3px 9px;
    border: 1px solid color-mix(in srgb, var(--accent) 28%, transparent);
    border-radius: 8px;
    background: var(--accent-soft);
    color: var(--accent);
    font-size: var(--font-size-small);
    line-height: 1.5;
  }
  .cbbar svg {
    flex: none;
    width: 12px;
    height: 12px;
  }
  .cblabel {
    flex: none;
    font-weight: 600;
  }
  .cbtitle {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    color: var(--fg);
  }
  .cbtime {
    flex: none;
    font-family: var(--font-mono);
    color: color-mix(in srgb, var(--accent) 62%, var(--faint));
  }
  .cbopen {
    flex: none;
    padding: 0;
    border: none;
    background: transparent;
    color: var(--accent);
    font: inherit;
    font-size: var(--font-size-small);
    text-decoration: underline dotted;
    text-underline-offset: 2px;
    cursor: pointer;
  }
  .cbopen:hover {
    text-decoration-style: solid;
  }
  .ucontent.cb .bubble {
    border-left: 3px solid color-mix(in srgb, var(--accent) 55%, transparent);
    border-radius: 4px 12px 12px 4px;
  }
  .imgs {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .imgs img {
    max-width: 240px;
    max-height: 240px;
    border-radius: 10px;
    border: 1px solid var(--line);
    cursor: zoom-in;
  }
  /* 附件 chips：图片带缩略图（工作目录文件服务），其他文件名 chip；
     path 回填前（发送瞬间）只显名不可点 */
  .fchips {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .fchip {
    display: flex;
    align-items: center;
    gap: 6px;
    border: 1px solid var(--line);
    background: var(--bg-soft);
    border-radius: 9px;
    padding: 4px 10px 4px 5px;
    max-width: 220px;
    cursor: pointer;
    transition: border-color var(--dur-fast) var(--ease-out);
  }
  .fchip:hover:not(:disabled) {
    border-color: var(--line-strong);
  }
  .fchip:disabled {
    cursor: default;
    opacity: 0.7;
  }
  .fchip img {
    width: 26px;
    height: 26px;
    object-fit: cover;
    border-radius: 5px;
    flex: none;
  }
  .fico {
    display: grid;
    place-items: center;
    width: 26px;
    height: 26px;
    border-radius: 5px;
    background: var(--bg);
    color: var(--muted);
    flex: none;
  }
  .fname {
    font-size: var(--font-size-ui);
    color: var(--fg);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .body {
    position: relative; /* 纯思考块的分叉钮悬浮定位的包含块 */
    min-width: 0;
    flex: 1;
    padding-top: 3px;
  }
  .assistant.bare .body {
    padding-top: 0;
  }
  .text {
    white-space: pre-wrap;
    word-break: break-word;
  }
  .caret {
    display: inline-block;
    width: 8px;
    height: 17px;
    margin-left: 2px;
    vertical-align: -2px;
    background: var(--fg);
    animation: caret 1s steps(1) infinite;
  }
  .reasoning {
    margin-bottom: 6px;
    border-left: 2px solid var(--line);
    padding-left: 10px;
    color: var(--muted);
    font-size: var(--font-size-section);
  }
  .reasoning summary {
    cursor: pointer;
    user-select: none;
    font-size: var(--font-size-small);
    font-variant-numeric: tabular-nums;
    letter-spacing: 0.02em;
  }
  .rclip {
    margin-top: 5px;
    font-size: var(--font-size-small);
    color: var(--faint);
  }
  .reasoning-text {
    white-space: pre-wrap;
    margin-top: 6px;
    line-height: 1.6;
    max-height: 40vh;
    overflow-y: auto;
    overscroll-behavior: contain;
  }
  /* 复制按钮行：右下角，弱化存在感 */
  .foot {
    display: flex;
    align-items: center;
    justify-content: flex-end;
    gap: 8px;
    margin-top: 2px;
    height: 22px;
  }
  .copy {
    font-size: var(--font-size-small);
    color: var(--faint);
    padding: 2px 8px;
    border-radius: 6px;
    opacity: 0;
    transition:
      opacity var(--dur-fast) var(--ease-out),
      color var(--dur-fast) var(--ease-out);
  }
  .assistant:hover .copy,
  .copy:focus-visible {
    opacity: 1;
  }
  .copy:hover {
    color: var(--fg);
    background: var(--bg-soft);
  }
  /* ── markdown 正文：scoped 样式不作用于 {@html} 注入节点，全部走 :global ── */
  .md {
    line-height: 1.7;
    /* 长路径/长串（行内 code、URL）就地断行，不撑宽消息列（pre 代码块
    white-space: pre 不受影响，横向滚动由其自身 overflow-x 承担） */
    overflow-wrap: anywhere;
  }
  /* 离屏正文占位：只撑高度，滚进预加载区就换成真正的 markdown */
  .md-skel {
    width: 100%;
    border-radius: 6px;
    background: transparent;
  }
  /* 分身抽屉的屏外消息跳过布局与绘制；主时间线 eager 不参与，
     否则首次进入视区才实算高度，上滚会跳。流式消息高度连续变化，同样排除。 */
  .md:not(.live):not(.eager) {
    content-visibility: auto;
    contain-intrinsic-size: auto 120px;
  }
  .md .clipbtn {
    display: block;
    width: 100%;
    margin: 6px 0;
    border: 1px dashed var(--line-strong);
    border-radius: 8px;
    background: transparent;
    padding: 6px 10px;
    font-size: var(--font-size-ui);
    color: var(--muted);
    cursor: pointer;
  }
  .md .clipbtn:hover {
    background: var(--bg-soft);
    color: var(--fg);
  }
  .md :global(p) {
    margin: 6px 0;
  }
  .md :global(p:first-child) {
    margin-top: 0;
  }
  .md :global(p:last-child) {
    margin-bottom: 0;
  }
  .md :global(h1),
  .md :global(h2),
  .md :global(h3),
  .md :global(h4) {
    margin: 14px 0 6px;
    font-weight: 600;
    line-height: 1.4;
  }
  .md :global(h1) {
    font-size: 1.25em;
  }
  .md :global(h2) {
    font-size: 1.15em;
  }
  .md :global(h3),
  .md :global(h4) {
    font-size: 1.05em;
  }
  .md :global(ul),
  .md :global(ol) {
    margin: 6px 0;
    padding-left: 1.5em;
  }
  .md :global(li) {
    margin: 2px 0;
  }
  .md :global(code) {
    font-family: var(--font-mono);
    font-size: 0.88em;
    background: var(--bg-soft);
    border-radius: 5px;
    padding: 1px 5px;
  }
  .md :global(pre) {
    margin: 8px 0;
    padding: 10px 12px;
    background: var(--bg-soft);
    border-radius: 10px;
    overflow-x: auto;
  }
  .md :global(pre code) {
    background: none;
    border: none;
    padding: 0;
    font-size: var(--font-size-section);
    line-height: 1.6;
  }
  .md :global(blockquote) {
    margin: 8px 0;
    padding: 2px 12px;
    border-left: 3px solid var(--line-strong);
    color: var(--muted);
  }
  /* 极简表格：无竖线无外框，表头仅一条深色底线，行间细线分隔 */
  .md :global(table) {
    margin: 10px 0;
    border-collapse: collapse;
    font-size: 0.94em;
  }
  .md :global(th),
  .md :global(td) {
    padding: 6px 18px 6px 0;
    text-align: left;
    vertical-align: top;
  }
  .md :global(th) {
    border-bottom: 2px solid var(--line-strong);
    font-weight: 600;
    background: none;
  }
  .md :global(td) {
    border-bottom: 1px solid var(--line);
  }
  .md :global(tr:last-child td) {
    border-bottom: none;
  }
  .md :global(a) {
    color: var(--accent);
    text-decoration: none;
  }
  .md :global(a:hover) {
    text-decoration: underline;
  }
  /* <$supper_url> 占位 chip：可点击强调块（http 外链 / 终端 / 快应用） */
  /* 指向 svg/gif 的链接：链接下方给一张内嵌预览图 */
  .md :global(span.supper-url.imgurl) {
    display: inline-flex;
    flex-direction: column;
    gap: 4px;
    max-width: 100%;
    padding: 6px;
    border: 1px solid var(--line);
    border-radius: 10px;
    background: var(--bg);
    vertical-align: top;
  }
  .md :global(span.supper-url.imgurl img) {
    max-width: 100%;
    max-height: 300px;
    object-fit: contain;
    border-radius: 6px;
    background: var(--bg-soft);
  }
  .md :global(span.supper-url.imgurl a) {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: var(--font-size-small);
    color: var(--muted);
  }
  .md :global(a.supper-url),
  .md :global(span.supper-url) {
    display: inline-block;
    font-family: var(--font-mono);
    font-size: var(--font-size-ui);
    line-height: 1.4;
    padding: 2px 10px;
    margin: 2px 0;
    border: 1px solid var(--line-strong);
    border-radius: 999px;
    background: var(--bg-soft);
    color: var(--accent);
    max-width: 100%;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    vertical-align: middle;
  }
  .md :global(span.supper-url) {
    cursor: pointer;
  }
  /* 非附件卡 chip 的前缀图标（终端/快应用/浏览器） */
  .md :global(span.supper-url .fico) {
    width: 14px;
    height: 14px;
    margin: -2px 4px -2px 0;
    vertical-align: middle;
    color: var(--muted);
  }
  /* file:// 附件卡：按类型特殊渲染——图片大图预览、音视频内嵌播放器、
     办公文档类型块（页数/大小由后端 meta 异步补齐）。卡片走项目同款
     1px 边 + 圆角 + 主题变量，不再是迷你药丸 */
  .md :global(span.supper-url.fcard) {
    display: inline-flex;
    flex-direction: column;
    align-items: stretch;
    gap: 7px;
    padding: 8px;
    margin: 8px 10px 8px 0;
    border: 1px solid var(--line);
    border-radius: 12px;
    background: var(--bg);
    color: var(--fg);
    font-family: inherit;
    font-size: inherit;
    line-height: 1.4;
    white-space: normal;
    vertical-align: middle;
    max-width: 100%;
    overflow: hidden;
    text-overflow: clip;
    transition:
      border-color var(--dur-fast) var(--ease-out),
      background var(--dur-fast) var(--ease-out);
  }
  .md :global(span.supper-url.fcard:hover) {
    border-color: var(--line-strong);
    background: var(--bg-soft);
  }
  .md :global(.fcard .frow) {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
  }
  .md :global(.fcard .fico) {
    flex: none;
    width: 15px;
    height: 15px;
    margin: 0;
    vertical-align: baseline;
    color: var(--muted);
  }
  .md :global(.fcard .fname) {
    font-family: var(--font-mono);
    font-size: var(--font-size-ui);
    color: var(--fg);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    min-width: 0;
  }
  .md :global(.fcard .fmeta) {
    flex: none;
    margin-left: auto;
    padding-left: 8px;
    font-size: var(--font-size-small);
    color: var(--faint);
    white-space: nowrap;
  }
  /* 图片卡：固定预览框，contain 不裁切 */
  .md :global(span.supper-url.fcard.image) {
    width: min(240px, 100%);
  }
  .md :global(.fcard .fimg) {
    display: block;
    width: 100%;
    height: 140px;
    object-fit: contain;
    border-radius: 8px;
    background: var(--bg-soft);
  }
  /* 音/视频卡：原生播放器（暗色主题下控件也走暗色） */
  .md :global(span.supper-url.fcard.media) {
    width: min(300px, 100%);
  }
  .md :global(.fcard audio) {
    display: block;
    width: 100%;
    height: 34px;
  }
  .md :global(.fcard video) {
    display: block;
    width: 100%;
    max-height: 180px;
    border-radius: 8px;
    background: #000;
  }
  :global(html[data-theme='dark']) .md :global(.fcard audio) {
    color-scheme: dark;
  }
  /* 文档卡：类型块 + 文件名 / 页数 / 大小（横向紧凑卡）。选择器带上
     span.supper-url 才能压过基础卡片的 column 布局 */
  .md :global(span.supper-url.fcard.doc) {
    flex-direction: row;
    align-items: center;
    gap: 10px;
    min-width: 190px;
    max-width: 340px;
  }
  .md :global(.fcard .ftile) {
    flex: none;
    display: grid;
    place-items: center;
    width: 38px;
    height: 38px;
    border: 1px solid var(--line);
    border-radius: 9px;
    background: var(--bg-soft);
    color: var(--muted);
    font-family: var(--font-mono);
    font-size: var(--font-size-small);
    font-weight: 700;
    letter-spacing: 0.02em;
  }
  /* 目录卡：meta 确认后换文件夹图标 */
  .md :global(.fcard.dir .ftile) {
    color: var(--accent);
  }
  .md :global(.fcard.dir .ftile svg) {
    width: 18px;
    height: 18px;
  }
  .md :global(.fcard .fcol) {
    display: flex;
    flex-direction: column;
    gap: 2px;
    flex: 1;
    min-width: 0;
  }
  .md :global(.fcard.doc .fmeta) {
    margin-left: 0;
    padding-left: 0;
  }
  .md :global(a.supper-url:hover) {
    border-color: var(--accent);
    text-decoration: none;
  }
  .md :global(hr) {
    margin: 12px 0;
    border: none;
    border-top: 1px solid var(--line);
  }
  .md :global(.mermaid-box) {
    margin: 10px 0;
    padding: 12px;
    background: var(--bg-soft);
    border-radius: 10px;
    overflow-x: auto;
    text-align: center;
  }
</style>
