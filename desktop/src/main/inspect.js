/*
右键菜单：Electron 默认没有右键菜单。
- 应用自己的窗口（主窗/弹出窗）：标准编辑项（剪切/复制/粘贴/全选，按是否有
  选区、是否可编辑出现）+ 图片复制 + 链接项，末尾是检查元素/开发者工具（独立窗口，
  dock 会挤坏视图 bounds）。
- 共享浏览器的网页标签页：只给标准编辑项与链接项——那是用户在看的网页，
  不暴露内部调试入口。
*/
const { Menu, clipboard, nativeImage } = require('electron')

/*
menuTemplate 是纯函数（不碰 electron，可直接单测）：按 context-menu 事件
的 params 生成菜单项。
正文有选区 → 复制；图片 → 复制图片；输入框 → 剪切/复制/粘贴/全选；
链接 → 复制链接地址。
*/
function menuTemplate(params, { webView = false, devtoolsOpen = false } = {}) {
  const hasText = params.selectionText.trim().length > 0
  const editable = params.isEditable
  const items = []
  if (params.mediaType === 'image' && params.srcURL) items.push({ label: '复制图片', imageURL: params.srcURL })
  if (editable && hasText) items.push({ role: 'cut' })
  if (hasText) items.push({ role: 'copy' })
  if (editable) items.push({ role: 'paste' })
  if (params.linkURL) {
    if (items.length) items.push({ type: 'separator' })
    items.push({ label: '复制链接地址', link: params.linkURL })
  }
  /* 全选只在输入框里有意义：正文区全选会选中整页 */
  if (editable) items.push({ type: 'separator' }, { role: 'selectAll' })
  if (!webView) {
    if (items.length) items.push({ type: 'separator' })
    items.push(
      { label: '检查元素', inspect: true },
      { label: devtoolsOpen ? '关闭开发者工具' : '打开开发者工具', devtools: true },
    )
  }
  return items
}

/* attachInspectMenu 给 webContents 装右键菜单（可重复调用，无副作用）。
   webView=true 表示这是共享浏览器的网页标签页：不出调试项。 */
function attachInspectMenu(wc, isWebView = false) {
  wc.on('context-menu', (_e, params) => {
    const tpl = menuTemplate(params, { webView: isWebView, devtoolsOpen: wc.isDevToolsOpened() })
    /* 一项都没有（空白处右键且不可编辑）就不弹空菜单 */
    if (!tpl.length) return
    const menu = Menu.buildFromTemplate(
      tpl.map((it) => {
        if (it.link) return { label: it.label, click: () => clipboard.writeText(it.link) }
        if (it.imageURL) return { label: it.label, click: () => void copyImage(wc, it.imageURL) }
        if (it.inspect) return { label: it.label, click: () => wc.inspectElement(params.x, params.y) }
        if (it.devtools) {
          return {
            label: it.label,
            click: () => (wc.isDevToolsOpened() ? wc.closeDevTools() : wc.openDevTools({ mode: 'detach' })),
          }
        }
        return it
      }),
    )
    menu.popup({ window: wc.getOwnerBrowserWindow() ?? undefined })
  })
}

/* copyImage 把右键的图片写进剪贴板：data URL 直接解码，其余经标签页会话取
   （带同源 cookie，文件服务 /api/workspace/file 的图也能取到）。 */
async function copyImage(wc, url) {
  try {
    let img
    if (url.startsWith('data:')) {
      img = nativeImage.createFromDataURL(url)
    } else {
      const res = await wc.session.fetch(url)
      if (!res.ok) return
      img = nativeImage.createFromBuffer(Buffer.from(await res.arrayBuffer()))
    }
    if (!img.isEmpty()) clipboard.writeImage(img)
  } catch {
    /* 图片取不到就不写剪贴板 */
  }
}

module.exports = { attachInspectMenu, menuTemplate }
