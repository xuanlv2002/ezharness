/*
 * contextmenu.test.mjs —— 右键菜单模板（纯函数，Node 直接跑，不需要壳）。
 * 背景：桌面壳此前只挂了「检查元素/开发者工具」，对话页选中文字右键没有
 * 复制、输入框没有粘贴。
 */
import assert from 'node:assert/strict'
import { createRequire } from 'node:module'

const require = createRequire(import.meta.url)
/* inspect.js 顶部 require('electron')：纯 Node 下拿到的是可执行文件路径字符串，
   解构出 undefined，不影响 menuTemplate（纯函数不碰 electron） */
const { menuTemplate } = require('../../desktop/src/main/inspect.js')

const labels = (tpl) => tpl.filter((it) => it.label || it.role).map((it) => it.label || it.role)

/* 对话页选中一段文字右键：要有复制，没有粘贴（不是输入框） */
let t = menuTemplate({ selectionText: '一段选中的话', isEditable: false })
assert.ok(labels(t).includes('copy'), '选中文字应有复制')
assert.ok(!labels(t).includes('paste'), '正文区不应出现粘贴')
console.log('  ✓ 选中文字 → 复制')

/* 输入框里右键：剪切/复制/粘贴/全选 */
t = menuTemplate({ selectionText: 'abc', isEditable: true })
for (const want of ['cut', 'copy', 'paste', 'selectAll']) {
  assert.ok(labels(t).includes(want), `输入框应有 ${want}: ${labels(t)}`)
}
console.log('  ✓ 输入框 → 剪切/复制/粘贴/全选')

/* 输入框里没选中：不能有剪切/复制，粘贴照给 */
t = menuTemplate({ selectionText: '', isEditable: true })
assert.ok(!labels(t).includes('cut') && !labels(t).includes('copy'))
assert.ok(labels(t).includes('paste'))
console.log('  ✓ 输入框无选区 → 只有粘贴与全选')

/* 链接右键：复制链接地址 */
t = menuTemplate({ selectionText: '', isEditable: false, linkURL: 'https://example.com/a' })
assert.ok(labels(t).includes('复制链接地址'))
console.log('  ✓ 链接 → 复制链接地址')

/* 应用窗口保留调试项；网页标签页不暴露 */
t = menuTemplate({ selectionText: '', isEditable: false })
assert.ok(labels(t).includes('检查元素') && labels(t).some((l) => String(l).includes('开发者工具')))
t = menuTemplate({ selectionText: 'x', isEditable: false }, { webView: true })
assert.deepEqual(labels(t), ['copy'], `网页标签页只应有复制: ${labels(t)}`)
console.log('  ✓ 应用窗口有调试项，网页标签页没有')

/* 菜单项不能以分隔线打头或结尾（Electron 会显示成悬空细线） */
for (const params of [
  { selectionText: '', isEditable: false },
  { selectionText: '', isEditable: true },
  { selectionText: 'a', isEditable: false },
  { selectionText: '', isEditable: false, linkURL: 'https://x' },
]) {
  for (const webView of [false, true]) {
    t = menuTemplate(params, { webView })
    if (!t.length) continue
    assert.notEqual(t[0].type, 'separator', `不能以分隔线打头: ${JSON.stringify(params)} webView=${webView}`)
    assert.notEqual(t[t.length - 1].type, 'separator', `不能以分隔线结尾: ${JSON.stringify(params)} webView=${webView}`)
    assert.ok(!t.some((it) => it.type === 'separator' && it === t[0]), '首项不是分隔线')
  }
}
console.log('  ✓ 分隔线位置合法')

console.log('contextmenu: PASS')
