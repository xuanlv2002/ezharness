/*
浏览器标签视图（WebContentsView）的 preload：缩放 + 持有浮条 + 输入锁。

三件事都在页面这一侧做，原因都是"只有这里能同时看清页面和用户输入"：

1. Ctrl/Cmd+滚轮缩放：Electron 没有内置 ctrl+wheel→zoom（那是浏览器 UI 层的职责）。
2. 持有浮条：页面是原生 WebContentsView，DOM 浮层只能长在页面自己身上；页面导航后
   本脚本重跑，浮条自然重建。
3. 输入锁：AI 持有期间拦掉用户的鼠标/键盘。不用 CDP Input.setIgnoreInputEvents——那是
   renderer 入口的全量拦截，连浮条上的「接管」钮也点不了。拦在 DOM 捕获阶段就能给
   浮条开口子（composedPath 落在浮条内的事件放行）。
*/
const { ipcRenderer } = require('electron')

window.addEventListener(
  'wheel',
  (e) => {
    if (!e.ctrlKey && !e.metaKey) return
    e.preventDefault() // 别让页面自己缩放/滚动
    ipcRenderer.send('ez-browser:wheel-zoom', e.deltaY < 0 ? 'in' : 'out')
  },
  { passive: false, capture: true },
)

/* ── 持有浮条 ── */

let holdKind = '' // '' | 'ai' | 'user'
let bar = null

function ensureBar() {
  if (bar || !document.documentElement) return
  bar = document.createElement('div')
  bar.style.cssText = [
    'position:fixed', 'top:10px', 'left:50%', 'transform:translateX(-50%)',
    'z-index:2147483647', 'display:none', 'align-items:center', 'gap:8px',
    'padding:4px 4px 4px 12px', 'border-radius:999px',
    'background:rgba(30,32,37,0.92)', 'color:#fff',
    'font:12px/1.6 -apple-system,BlinkMacSystemFont,"PingFang SC","Microsoft YaHei",sans-serif',
    'box-shadow:0 4px 16px rgba(0,0,0,0.28)', 'user-select:none', 'pointer-events:auto',
  ].join(';')
  const label = document.createElement('span')
  label.textContent = ''
  const btn = document.createElement('button')
  btn.style.cssText = [
    'border:0', 'border-radius:999px', 'padding:1px 10px', 'cursor:pointer',
    'font:inherit', 'font-weight:600', 'background:#fff', 'color:#1e2025',
  ].join(';')
  btn.onclick = () => ipcRenderer.send('ez-browser:hold-action', holdKind)
  bar.appendChild(label)
  bar.appendChild(btn)
  bar.__label = label
  bar.__btn = btn
  document.documentElement.appendChild(bar)
  paintBar()
}

function paintBar() {
  if (!bar) return
  if (!holdKind) {
    bar.style.display = 'none'
    return
  }
  bar.style.display = 'flex'
  bar.__label.textContent = holdKind === 'ai' ? 'AI 接管中 · 输入已锁定' : '人工接管中'
  bar.__btn.textContent = holdKind === 'ai' ? '接管' : '释放'
}

function setHold(kind) {
  holdKind = kind === 'ai' || kind === 'user' ? kind : ''
  ensureBar()
  paintBar()
}

ipcRenderer.on('ez-browser:hold', (_e, kind) => setHold(kind))

/* ── 输入锁：AI 持有期间拦掉用户对页面的一切操作 ── */

const BLOCKED = [
  'pointerdown', 'pointerup', 'mousedown', 'mouseup', 'click', 'dblclick', 'contextmenu',
  'wheel', 'touchstart', 'touchend', 'touchmove',
  'keydown', 'keypress', 'keyup', 'beforeinput', 'input', 'paste', 'cut', 'drop', 'dragstart',
]

function blockUserInput(e) {
  if (holdKind !== 'ai') return
  /* 只拦真实输入：AI 自己的 eval（如 __ezOne(sel).click()）是脚本派发，
     isTrusted 为 false，必须放行——不然锁一上去 AI 自己也没法操作 */
  if (!e.isTrusted) return
  /* 浮条自己的按钮要能点：这是用户唯一能做的动作 */
  const path = e.composedPath ? e.composedPath() : []
  if (bar && (path.includes(bar) || path.includes(bar.__btn))) return
  e.preventDefault()
  e.stopImmediatePropagation()
}

for (const type of BLOCKED) {
  window.addEventListener(type, blockUserInput, { capture: true, passive: false })
}

/* 用户在该页面里的真实输入（pointerdown/keydown）：告诉主进程「焦点是用户自己
   给的」，主进程的聊天页焦点保护据此不把焦点抢回聊天页。AI 脚本派发的
event.isTrusted=false，不报。 */
for (const type of ['pointerdown', 'keydown']) {
  window.addEventListener(
    type,
    (e) => {
      if (e.isTrusted) ipcRenderer.send('ez-browser:page-user-input')
    },
    { capture: true, passive: true },
  )
}

/* 页面加载完成后问一次当前状态（主进程消息可能早于 DOM 就绪） */
ipcRenderer.send('ez-browser:hold-sync')
