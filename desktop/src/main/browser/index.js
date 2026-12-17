/* 共享浏览器（desktop 资产）：每标签一个 WebContentsView，UI 在 BrowserPane，视图宿主与显隐全由本模块管理 */
/* browser_* 工具经 /api/browser/bridge 桥直接操作标签 webContents；开发数据采集在 devtools.js */
const path = require('path')
const { BrowserWindow, WebContentsView, ipcMain, session } = require('electron')
/* 主进程用 ws 客户端：可设请求头，令牌不再拼进 bridge URL */
const WebSocket = require('ws')
const { attachInspectMenu } = require('../inspect')
const devtools = require('./devtools')
const acorn = require('../../vendor/acorn')

/* core 地址由壳注入。默认返回空串而不是写死 5260：写死的话，装配完成前
   任何一次连接尝试都会打到 5260——那里可能是另一个实例（开发版与安装版并存）。
   空串时 connectBridge 直接等下一轮，不做任何连接。 */
let getBase = () => ''
let getToken = () => ''
let getParentWindow = null
let bridge = null          // WebSocket → core
let bridgeReconnectTimer = null

/** @type {Map<string, object>} tabID → {view, name, origin, url, title, loading} */
const tabs = new Map()
let seq = 0
let activeTab = ''
let contentRect = { x: 0, y: 0, width: 0, height: 0 }
let paneVisible = false // 浏览器页是否在上屏（rect 非零）
let hostWindow = null // 视图宿主：最近上报非零 rect 的窗口（主窗口或弹出窗口）

/* ── 工具函数 ── */

function completeURL(raw) {
  if (!raw || raw.startsWith('about:')) return raw || 'about:blank'
  return raw.includes('://') ? raw : `https://${raw}`
}

/* 用户新建标签的默认起始页（AI 的 browser_tab open 不带 url 仍为空白） */
const HOME_PAGE = 'https://cn.bing.com/'

/* 浏览器标签的原生缩放（不预设缩放，就是真实渲染比例）；Ctrl+0 回到这里 */
const BROWSER_ZOOM = 1

/* Ctrl+滚轮/快捷键的缩放档（factor，非 zoomLevel） */
const ZOOM_MIN = 0.25
const ZOOM_MAX = 3
const ZOOM_STEP = 1.1

/* zoomTab 调整某个标签的缩放（Ctrl+滚轮 / Ctrl+±  / Ctrl+0 复位到默认）。 */
function zoomTab(wc, dir) {
  if (!wc || wc.isDestroyed()) return
  const cur = wc.getZoomFactor()
  const next = dir === 'reset' ? BROWSER_ZOOM : dir === 'in' ? Math.min(ZOOM_MAX, cur * ZOOM_STEP) : Math.max(ZOOM_MIN, cur / ZOOM_STEP)
  wc.setZoomFactor(next)
}

/* tabList 标签清单（带 active 标记）：当前激活标签只有主进程知道（它决定
   显示哪个视图），渲染层据此高亮标签条、定地址栏——不能让各窗口自己猜，
   新建/关闭后两边最容易不一致（页面切了、地址栏没换）。
   ai/busy 供标签条画标识与锁：ai=AI 建的标签，busy=AI 桥调用正在该标签上
   执行——提示用户此刻别抢着操作，避免人机同时动一张页面互相打架。 */
function tabList() {
  return [...tabs.entries()].map(([id, t]) => ({
    id, name: t.name, label: t.title ? `${t.title}${t.name && t.name !== id ? ` · ${t.name}` : ''}` : (t.name || id),
    desc: t.desc || '', origin: t.origin, url: t.url, title: t.title,
    loading: t.loading, active: id === activeTab, ai: t.origin === 'AI', busy: !!t.agentBusy,
      holder: t.holder ? { kind: t.holder.kind, label: t.holder.label || '', name: t.holder.name || '' } : null,
  }))
}

/* broadcastTabs 清单变化广播到**所有**呈现浏览器页的窗口（主窗口 + 各独立
   窗口，去重）。不能只发给当前宿主：宿主会随窗口显隐让位，让位后旁路窗口若
   收不到清单就会冻住（表现是标签条点关没反应、也看不到新标签）。
   多标签的加载/标题事件会在短时间内密集触发，这里合并到一个短窗口内只发
   一次，且内容没变就不发——渲染层每次收到都会全量重建标签条。
   immediate=true 跳过合并立即发（AI 忙碌锁这类状态过渡要当场见，合并窗口
   会把已完成调用的 true→false 抵消成"什么都没发生"）。 */
let tabsPayload = ''
let broadcastTimer = null
let tabsDirty = false
function broadcastTabs(immediate) {
  tabsDirty = true
  if (immediate) {
    if (broadcastTimer) {
      clearTimeout(broadcastTimer)
      broadcastTimer = null
    }
    flushTabs()
    return
  }
  if (broadcastTimer) return
  broadcastTimer = setTimeout(() => {
    broadcastTimer = null
    flushTabs()
  }, 60)
}
function flushTabs() {
  if (!tabsDirty) return
  tabsDirty = false
  const payload = JSON.stringify(tabList())
  if (payload === tabsPayload) return
  tabsPayload = payload
  const wins = new Set([getParentWindow(), ...paneWindows])
  for (const w of wins) {
    if (w && !w.isDestroyed()) w.webContents.send('ez-browser:tabs', payload)
  }
}

/* BUSY_LINGER 忙碌锁在最后一次桥调用结束后的保留时长：eval 这类瞬时调用
   若执行完立刻解锁，用户根本看不到锁；连续工具调用间隔内也保持锁亮，
   表达"AI 正在这片页面上干活"。 */
const BUSY_LINGER = 2500

/*
admit 是页面准入：同一页面同一时刻只有一个持有者，**谁调用谁持有**。

- 用户已接管：AI 的调用一律拒绝，直到用户释放
- 被别的会话占用：拒绝并告知是谁
- 放行：本会话成为持有者；无人持有时任何会话都能拿到

持有的边界是"一轮"：core 在该会话的一轮结束时通知释放（见 release executor）。
不靠定时器猜"AI 是不是停了"——轮结束是明确的事实。释放后页面无主，谁先调用
谁锁定，不记旧账。
*/
/* READ_ONLY_METHODS 是「只看不动」的调用：读正文/截图/看控制台/看网络/列标签。
   用户接管期间这些**照常放行**——它们既不写页面也不抢输入，拦了只会造成
   「用户接管后想让 AI 看看刚才发生了什么，它说不能操作」的尴尬。
   放行也不改持有者（否则接管状态被这次读悄悄翻回 AI）。 */
const READ_ONLY_METHODS = new Set(['read', 'screenshot', 'console', 'network', 'list', 'frames'])
/* 不受页面持有者准入限制的维护方法（释放类本就是要清掉用户接管） */
const NO_ADMIT_METHODS = new Set(['release', 'releaseUser'])

function admit(tab, owner, ownerName, method) {
  if (!tab) return null // 新建标签等不针对具体页面的调用
  if (tab.holder && tab.holder.kind === 'user') {
    if (method && READ_ONLY_METHODS.has(method)) return null // 只读：放行，且不动持有者
    return `用户已接管页面 ${tab.name || tab.id}——暂停对它的操作，告知用户并等待（用户点「释放」后可继续）`
  }
  if (tab.holder && tab.holder.kind === 'ai' && tab.holder.label && owner && tab.holder.label !== owner) {
    const who = tab.holder.name || tab.holder.label
    return `页面 ${tab.name || tab.id} 正由「${who}」操作，同一页面同一时刻只能有一个会话操作`
  }
  if (owner && !(tab.holder && tab.holder.kind === 'ai' && tab.holder.label === owner)) {
    tab.holder = { kind: 'ai', label: owner, name: ownerName || '' }
    broadcastTabs(true)
  } else if (owner && ownerName && tab.holder.name !== ownerName) {
    tab.holder.name = ownerName // 标题可能后补（首条消息取名），跟上展示名
  }
  return null
}

/* takeOverTab 用户接管：立刻收回控制权，输入解锁，AI 的在途与后续调用被拒。
   不新开会话、不中断页面里正在跑的脚本——只收回"谁能操作这张页面"。 */
function takeOverTab(id) {
  const tab = tabs.get(id)
  if (!tab) return
  tab.agentBusy = false
  tab.holder = { kind: 'user' }
  syncHold(tab)
  broadcastTabs(true)
}

/* 用户释放锁：页面回到无主状态，之后谁先调用谁锁定。 */
function releaseTab(id) {
  const tab = tabs.get(id)
  if (!tab || !tab.holder || tab.holder.kind !== 'user') return
  tab.holder = null
  syncHold(tab)
  broadcastTabs(true)
}

/* releaseUserTakeover 用户在「接管请求」审批框里同意后：仅清除用户接管，
   不改变其它状态；随后 AI 的这次调用经 admit 正常拿到锁。 */
function releaseUserTakeover(id) {
  const tab = tabs.get(id)
  if (!tab || !tab.holder || tab.holder.kind !== 'user') return
  tab.holder = null
  syncHold(tab)
  broadcastTabs(true)
}

/* releaseOwner 某会话的一轮结束：释放它占用的全部页面（包括 AI 自己新建的标签，
   即 origin=AI 的）。用户已接管的保持接管。 */
function releaseOwner(owner) {
  for (const tab of tabs.values()) {
    if (tab.holder && tab.holder.kind === 'ai' && (!owner || tab.holder.label === owner)) {
      tab.holder = null
      syncHold(tab)
    }
  }
  broadcastTabs(true)
}

/*
syncHold 把持有状态推给页面：页面自己画浮条、并据此拦用户输入。

锁必须在页面里做（见 preload/browser.js）：CDP 的 Input.setIgnoreInputEvents 是
renderer 入口的全量拦截，连浮条上的「接管」钮也点不了，用户就永远无法拿回控制权。
*/
function syncHold(tab) {
  if (!tab) return
  const kind = tab.holder ? tab.holder.kind : ''
  tab.inputLocked = kind === 'ai'
  const wc = tab.view.webContents
  if (wc.isDestroyed()) return
  wc.send('ez-browser:hold', kind)
}

/* markAgentBusy 给标签打/解 AI 忙碌标记。上锁立即广播，解锁延迟
   BUSY_LINGER 并把新调用视为连续活动（清掉待解锁定时器）。 */
function markAgentBusy(tab, on) {
  if (!tab) return
  if (tab.busyTimer) {
    clearTimeout(tab.busyTimer)
    tab.busyTimer = null
  }
  if (on) {
    if (!tab.agentBusy) {
      tab.agentBusy = true
      broadcastTabs(true)
    }
    return
  }
  tab.busyTimer = setTimeout(() => {
    tab.busyTimer = null
    if (!tab.agentBusy) return
    tab.agentBusy = false
    broadcastTabs(true)
  }, BUSY_LINGER)
}

/* tabState 工具回执的标签状态对象（list 与各操作同构；id 即标签 id，
   模型引用它）。空值给括号语言说明（title 未设、desc 未填），
   模型不会把空串误读成"字段丢了"。 */
function tabState(id) {
  const t = tabs.get(id)
  if (!t) return { id, note: '标签已不存在' }
  /* label 是用户在标签条上看到的那一行（标题 · 名字）——AI 提到标签时要用它，
     只说 name 的话人对不上：name 是 AI 自己起的短名，界面上显示的是网页标题 */
  const label = t.title ? `${t.title}${t.name && t.name !== t.id ? ` · ${t.name}` : ''}` : (t.name || id)
  return {
    id, name: t.name, ...(t.desc ? { desc: t.desc } : {}), origin: t.origin,
    url: t.url, title: t.title || '(无标题)', loading: !!t.loading, label,
  }
}

/* ── 视图管理 ── */

/* findOwner 由壳注入：浏览器页已弹出为独立窗口时返回那个窗口。
   视图只有一个，抽屉与独立窗口同时上屏就会互相抢（两边都在报 rect，谁最后
   报谁显示、另一个白屏并来回闪）——所以弹出期间视图固定归独立窗口。 */
let findOwner = () => null

/* ownerWindow 当前该由谁显示视图（无独立窗口 = nil，不限制）。 */
function ownerWindow() {
  const w = findOwner()
  return w && !w.isDestroyed() ? w : null
}

/* paneWindows 挂着浏览器页（UI）的窗口：主窗口 + 各独立窗口。清单变化要广播
   给全部这些窗口，跨窗口摘视图时也要在它们之间找。入口 = BrowserPane 挂载时
   的 list 调用 + 每次 rect 上报；窗口关闭即移除。 */
const paneWindows = new Set()
function notePane(win) {
  if (!win || win.isDestroyed() || paneWindows.has(win)) return
  paneWindows.add(win)
  trackWindowFocus(win)
  win.on('close', (e) => {
    if (e.defaultPrevented) return
    if (hostWindow === win) detachViewsFromWindow(win)
    paneWindows.delete(win)
  })
}

/* askRepane 请除 except 之外的浏览器页窗口重新上报一次 rect。视图归属只认
   rect 上报，而"当前宿主被隐藏/收起"这类让位不会让渲染层自发重报——不主动
   问一声，视图就丢在半空：内容区白屏，也不再有窗口收得到标签更新。 */
function askRepane(except) {
  const wins = new Set([getParentWindow(), ...paneWindows])
  for (const w of wins) {
    if (!w || w === except || w.isDestroyed()) continue
    w.webContents.send('ez-browser:refresh-rect')
  }
}

/* detachView 把视图从除 keep 之外的所有浏览器页窗口上摘下来。
   视图同一时刻只能挂一处：Electron 的 addChildView 只承诺"同一父容器内
   重复添加会置顶"，跨窗口挂载未定义——主窗口 ↔ 独立窗口切换（含拖拽脱离）
   时必须先摘旧的，否则页面可能双份合成、切标签明显变卡。 */
function detachView(view, keep) {
  for (const w of paneWindows) {
    if (w === keep || w.isDestroyed()) continue
    if (w.contentView.children.includes(view)) w.contentView.removeChildView(view)
  }
}

/* ── 聊天页焦点保护 ──
   AI 操作浏览器时（后台标签临时上屏截图 / 新建标签 / 页面导航加载渲染）
   原生 WebContentsView 会被挂上窗口，Chromium 会在挂载后或页面加载提交时把
   键盘焦点交给该视图——正在聊天输入框里打字的人的焦点就被抢走了。
   这里记录每个窗口聊天页最近聚焦的时刻：视图 webContents 收到 focus 时，若聊天页
   刚刚还在聚焦（3s 内）且页面本身没有用户操作（pointerdown/keydown 报文），
   就把焦点还给聊天页。用户自己点进页面（有用户输入）则不抢回来。 */
const chatFocusAt = new WeakMap()
const trackedWindows = new WeakSet()

function trackWindowFocus(win) {
  if (!win || win.isDestroyed() || trackedWindows.has(win)) return
  trackedWindows.add(win)
  const wc = win.webContents
  if (!wc || wc.isDestroyed()) return
  wc.on('focus', () => chatFocusAt.set(win, Date.now()))
}

function restoreChatFocus(tab) {
  if (!tab) return
  const wins = new Set([getParentWindow(), ...paneWindows])
  for (const w of wins) {
    if (!w || w.isDestroyed()) continue
    if (!w.contentView.children.includes(tab.view)) continue
    trackWindowFocus(w)
    const cwc = w.webContents
    if (!cwc || cwc.isDestroyed() || cwc.isFocused()) return
    const chatAt = chatFocusAt.get(w) || 0
    if (Date.now() - chatAt > 3000) return
    if (Date.now() - (tab.lastUserInput || 0) < 800) return
    if (typeof cwc.focus === 'function') cwc.focus()
    return
  }
}

/* attachKeepFocus 把视图挂到窗口上并保持窗口 webContents（聊天页）的键盘焦点：
   addChildView 会把焦点交给新挂上的原生 WebContentsView；挂之前焦点在聊天页就挂完还回去，
   之后页面加载/渲染阶段的焦点夺走由 restoreChatFocus 处理。 */
function attachKeepFocus(win, view) {
  trackWindowFocus(win)
  const wc = win.webContents
  const hadFocus = !!wc && !wc.isDestroyed() && wc.isFocused()
  if (hadFocus) chatFocusAt.set(win, Date.now())
  win.contentView.addChildView(view)
  if (hadFocus && wc.isFocused && !wc.isFocused()) wc.focus()
}

/* syncHost 收敛「宿主窗口 ↔ 激活视图」这条不变量：只有激活标签的视图挂在
   宿主上（bounds = contentRect），其余视图一律不在任何窗口上。切标签/关标签/
   换宿主都只走这一处，别在各处散着写。
   注意**不要**在这里调 webContents.invalidate() 之类强制重绘：窗口自己的
   整窗重绘会把子视图的合成面丢掉，页面要等自身下一帧才回来——表现就是
   每次切/关标签当前页都像"刷新"了一下甚至变白。视图结构变了 Chromium 自己
   会重排重绘，不需要我们推。 */
function syncHost() {
  const active = tabs.get(activeTab)
  for (const tab of tabs.values()) {
    if (tab !== active) detachView(tab.view, null)
  }
  if (!active) return
  if (!hostWindow || hostWindow.isDestroyed() || !paneVisible) {
    detachView(active.view, null)
    return
  }
  if (!hostWindow.contentView.children.includes(active.view)) {
    detachView(active.view, hostWindow)
    attachKeepFocus(hostWindow, active.view)
  }
  active.view.setBounds({ ...contentRect })
}

/* detachViewsFromWindow 把窗口上的激活视图摘出来（webContents 存活），
并复位贴靠状态。
视图是窗口的子视图，窗口销毁会连视图一起销毁（标签全丢）——窗口关闭
（含拖拽取消的预览窗口）前必须先摘。摘完请主窗口重新上报一次 rect：
视图回挂只认 rect 上报，而抽屉一直开着时渲染层不会自发重报。 */
function detachViewsFromWindow(win) {
  const active = tabs.get(activeTab)
  if (active && win && !win.isDestroyed()) win.contentView.removeChildView(active.view)
  if (hostWindow === win) {
    paneVisible = false
    hostWindow = null
  }
  /* 别的窗口可能还开着浏览器页：请它重新报一次 rect 接手视图 */
  askRepane(win)
}

/* selectTab 激活标签：其余视图卸载（webContents 存活，重新挂载即恢复）。 */
function selectTab(id) {
  if (!tabs.has(id)) return
  activeTab = id
  const t = tabs.get(id)
  /* 切到前台时以 webContents 的真实 URL 为准：个别导航路径不经过上面的事件 */
  if (t && !t.view.webContents.isDestroyed()) {
    const live = t.view.webContents.getURL()
    if (live && live !== t.url) t.url = live
  }
  syncHost()
  broadcastTabs()
}

/* createTab 新建标签（origin:"用户"|"AI"；name 简短标识，desc 用途描述）；
   startURL 空则 about:blank。 */
function createTab(name, desc, origin, startURL) {
  seq += 1
  const id = `b${seq}`
  const url = completeURL(startURL)
  const view = new WebContentsView({
    webPreferences: {
      session: session.fromPartition('persist:ezbrowser'),
      preload: path.join(__dirname, '../../preload/browser.js'), // 只管 Ctrl+滚轮缩放
    },
  })
  const tab = { id, view, name: name || id, desc: desc || '', origin, url, title: '', loading: !!startURL, inputLocked: false }
  tabs.set(id, tab)

  const wc = view.webContents
  /* AI 截图常发生在抽屉关着或非激活标签：不节流，避免未上屏时首帧迟迟
     不合成、把截图拖到桥超时 */
  wc.setBackgroundThrottling(false)
  wc.setWindowOpenHandler(({ url: target }) => {
    /* target=_blank 就地开新标签（同浏览习惯），不弹独立窗口 */
    createTab(hostOf(target) || '新标签', '', '用户', target)
    return { action: 'deny' }
  })
  attachInspectMenu(wc, true) // 用户在看的网页：不出调试入口
  /* Ctrl（Windows/Linux）/ Cmd（macOS）+＋/－/0 缩放（滚轮在 preload 转发）
     AI 持有期间键盘一律拦下：页面里 preload 也拦了，这一层挡在合成器入口，
     页面脚本的监听照样收不到 */
  wc.on('before-input-event', (event, input) => {
    if (tab.inputLocked) {
      event.preventDefault()
      return
    }
    if (input.type !== 'keyDown' || !(input.control || input.meta) || input.alt) return
    if (input.key === '=' || input.key === '+') {
      event.preventDefault()
      zoomTab(wc, 'in')
    } else if (input.key === '-') {
      event.preventDefault()
      zoomTab(wc, 'out')
    } else if (input.key === '0') {
      event.preventDefault()
      zoomTab(wc, 'reset')
    }
  })
  /* 建标签即挂 CDP 的 Page 域（只为接管原生对话框——必须在弹窗之前就挂上，否则
     页面会被对话框挂住） */
  devtools.attachTab(tab)
  /* 用户一开该标签的开发者工具，就摘掉我们的 CDP 采集，把调试器槽位让出去
     （attach 是独占的，抢着人工调试不可接受） */
  wc.on('devtools-opened', () => devtools.detachDevtools(tab))
  /* beforeunload 的"确认离开"不让它拦住导航（AI 要能自由跳转） */
  wc.on('will-prevent-unload', (e) => e.preventDefault())
  /* 主框架导航清空采集缓冲（上一页的日志/请求不该混进新页面） */
  wc.on('did-start-navigation', (_e, _url, _inPlace, isMainFrame) => {
    if (isMainFrame) devtools.clearDevtools(tab)
  })
  wc.on('did-start-loading', () => { tab.loading = true; broadcastTabs() })
  wc.on('did-stop-loading', () => { tab.loading = false; broadcastTabs() })
  /* 页面加载/渲染提交时 Chromium 会把焦点交给视图：聊天页刚还聚焦就还回去 */
  wc.on('focus', () => restoreChatFocus(tab))
  wc.on('did-finish-load', () => setTimeout(() => restoreChatFocus(tab), 50))
  wc.on('did-navigate', (_e, target) => { tab.url = target; broadcastTabs() })
  /* SPA 的站内跳转（pushState/replaceState）不触发 did-navigate：不补这一条，
     标签标题与地址栏会停在进入站点时的那一页 */
  wc.on('did-navigate-in-page', (_e, target, isMainFrame) => {
    if (isMainFrame) { tab.url = target; broadcastTabs() }
  })
  wc.on('page-title-updated', (_e, title) => {
    tab.title = title
    /* 没起过名字的标签（name 还是默认的 b1/b2…）用网页标题顶上：标签条上
       显示「标题 · b1」对用户毫无意义，不如直接显示标题 */
    if (tab.name === tab.id && title && title.trim()) tab.name = ''
  })
  wc.on('page-title-set', () => { broadcastTabs() })

  selectTab(id)
  if (startURL) wc.loadURL(url)
  else tab.loading = false
  broadcastTabs()
  return id
}

function hostOf(raw) {
  try { return new URL(raw).host } catch { return '' }
}

/* closeTab 关闭标签（视图销毁）；空态由抽屉页 UI 呈现。 */
function closeTab(id) {
  const tab = tabs.get(id)
  if (!tab) return
  if (tab.busyTimer) clearTimeout(tab.busyTimer)
  devtools.detachDevtools(tab)
  detachView(tab.view, null)
  tabs.delete(id)
  if (activeTab === id) {
    activeTab = ''
    const nextID = [...tabs.keys()].pop()
    if (nextID) activeTab = nextID
  }
  syncHost() // 先把接替的视图挂好，再销毁旧视图
  broadcastTabs()
  /* 视图已摘、接替的已挂上，销毁推到下一 tick：别和"挂新视图"挤在同一帧里 */
  setTimeout(() => {
    try {
      tab.view.webContents.close()
    } catch {
      /* 已销毁 */
    }
  }, 0)
}

/* loadSettled 导航并等加载收尾（did-finish/did-fail 或超时），返回尽力而为
的标题与加载结果。必须走 loadURL 返回的 promise（页面收尾时落定）：旧实现先
fire loadLoad 再查 isLoading()，而 loadURL 尚未把 loading 置位——竞态下
"!isLoading" 立即成立，返回「已加载」时页面根本没开始加载，紧接着的
截图就撞在首帧未合成上。

失败必须带回来说（旧实现 .catch(()=>{}) 把错误吞了）：打不开的站点返回的是
**上一次的 title/url + loading:false**，模型会当成页面已打开，接着 read 只
拿到「(空页面)」，得自己去翻 network 才知道是 ERR_TIMED_OUT。 */
async function loadSettled(wc, url, timeoutMs) {
  let fail = ''
  let timedOut = false
  /* did-fail-load 只认主帧：子帧（广告、埋点）失败不代表页面打不开；
     -3 是 ERR_ABORTED（导航被新请求/用户操作顶掉），不算失败 */
  const onFail = (_e, code, desc, _target, isMainFrame) => {
    if (isMainFrame !== false && code !== -3) {
      fail = `${desc || '加载失败'} (${code})`
    }
  }
  wc.on('did-fail-load', onFail)
  try {
    await Promise.race([
      wc.loadURL(url).catch((err) => {
        /* loadURL 被拒通常也是 did-fail-load 已报到的情况，补上保险 */
        if (!fail) fail = String((err && err.message) || err)
      }),
      delay(timeoutMs || 20000).then(() => (timedOut = true)),
    ])
  } finally {
    wc.removeListener('did-fail-load', onFail)
  }
  /* 超时必须真的停下这次导航：不响应的端口既不 fail 也不 reject，loadURL 会
     一直挂着——标签停在「加载中」，之后的 read/eval 全部撞护栏超时（实测整个
     标签废掉）。stop() 之后页面回到可操作状态（about:blank 或上次的内容）。 */
  if (timedOut && !fail) {
    try {
      wc.stop()
    } catch { /* 视图已销毁 */ }
    await delay(150)
  }
  let title = ''
  try {
    title = await wc.getTitle()
  } catch {
    /* 视图已销毁 */
  }
  return { title, fail, timedOut }
}

/* waitIdle 等加载收尾（每 150ms 轮询 isLoading，封顶 capMs 后放行）——
截图/读取在页面加载中硬上，轻则读到半页，重则首帧未合成把 CDP 拖到
桥超时。放行而非报错：降级语义，晚到好过不到。 */
async function waitIdle(wc, capMs) {
  const cap = capMs > 0 ? capMs : 0
  const start = Date.now()
  while (wc.isLoading() && (!cap || Date.now() - start < cap)) await delay(150)
}

/* ── 执行器（browser_* 工具的直接实现） ── */

/*
	深查询前置（注入到每个页面脚本）：穿透 shadow root 与**同源** iframe——
	`document.querySelector` 两者都进不去，而后台管理系统常常整片在 iframe 里。
	跨域 iframe 的 contentDocument 抛错被跳过（够不着，read mode=elements 另行报告
	帧清单让模型知道）。__ezAbsRect 把元素矩形折算到最顶层视口坐标（iframe 内元素
	的 getBoundingClientRect 是相对它自己那个 frame 的）。
*/
const DEEP_JS = `
function __ezRoots(root) {
  const out = [root]
  const walk = (node) => {
    let all
    try { all = node.querySelectorAll('*') } catch { return }
    for (const el of all) {
      if (el.shadowRoot) { out.push(el.shadowRoot); walk(el.shadowRoot) }
      if (el.tagName === 'IFRAME') {
        let doc = null
        try { doc = el.contentDocument } catch { doc = null }
        if (doc) { out.push(doc); walk(doc) }
      }
    }
  }
  walk(root)
  return out
}
function __ezAll(sel) {
  const res = []
  for (const r of __ezRoots(document)) { try { res.push(...r.querySelectorAll(sel)) } catch {} }
  return res
}
function __ezOne(sel) { return __ezAll(sel)[0] || null }
function __ezAbsRect(el) {
  let r = el.getBoundingClientRect()
  let win = el.ownerDocument && el.ownerDocument.defaultView
  while (win && win.frameElement) {
    const fr = win.frameElement.getBoundingClientRect()
    r = { left: r.left + fr.left, top: r.top + fr.top, width: r.width, height: r.height }
    win = win.frameElement.ownerDocument && win.frameElement.ownerDocument.defaultView
  }
  return r
}
/* eval 走的是间接 eval（全局作用域），看不到本段里用 function 声明的函数——
   所以显式挂到 globalThis 上，用户的 eval 脚本才能用 __ezOne/__ezAll。
   前缀 __ez 足够独特，与页面自身脚本重名的概率可忽略。 */
globalThis.__ezRoots = __ezRoots
globalThis.__ezAll = __ezAll
globalThis.__ezOne = __ezOne
globalThis.__ezAbsRect = __ezAbsRect
`

/* runDeep 在页面里执行一段代码（带深查询前置）。code 是 IIFE 体，可 return。

   executeJavaScript 只回一句 "Script failed to execute."——不说是哪行、什么错，
   排查只能二分。这里在页面侧把异常接住、把 stack 一起抛回来（真实异常仍然
   中断调用，只是消息可读了）。 */
async function runDeep(wc, code) {
  const body = `(() => { ${DEEP_JS} ${code} })()`
  /* 走 CDP 的 Runtime.evaluate 而不是 executeJavaScript：WebContentsView 上
     executeJavaScript 只回一句 "Script failed to execute."（不带位置、也无法
     在页面侧 try 住），而 CDP 能把异常细节原样带回来。异常包成 sentinel 对象
     返回，由这里翻成可读错误。 */
  const wrapped = `(() => { try { return { __ezOk: true, v: (${body}) } } catch (e) { return { __ezOk: false, e: String((e && (e.stack || e.message)) || e) } } })()`
  const r = await withShotEnv(wc, (cdp) =>
    cdp('Runtime.evaluate', { expression: wrapped, returnByValue: true, awaitPromise: true }),
  )
  const val = r && r.result ? r.result.value : undefined
  if (val && val.__ezOk === false) throw new Error(`[页面脚本] ${val.e}`)
  if (r && r.exceptionDetails) {
    const ed = r.exceptionDetails
    throw new Error(`[页面脚本] ${(ed.exception && (ed.exception.description || ed.exception.value)) || ed.text}`)
  }
  return val ? val.v : val
}

/*
explainEvalError 把浏览器里最常见的那几句「天书」翻成人话。

`getComputedStyle(null)` 报的是 "parameter 1 is not of type 'Element'"——模型
看不出是自己 __ezOne 没命中。这类错误翻一层，省掉一轮二分。
*/
function explainEvalError(msg) {
  const m = String(msg || '')
  if (/parameter 1 is not of type 'Element'|not of type 'Node'/i.test(m)) {
    return `${m}\n→ 多半是选择器没命中、拿到 null 就去取属性了。先判空再用：const el = __ezOne(sel); if (!el) return '未找到';`
  }
  if (/Cannot read propert(?:y|ies) of (null|undefined)/i.test(m)) {
    return `${m}\n→ 读属性前对象是空的：多半是 __ezOne 没命中或页面还没渲染完。先判空，或等一下再 read。`
  }
  if (/is not defined/i.test(m)) {
    return `${m}\n→ 名字不存在：__ezOne/__ezAll 只在 eval 里注入过；页面导航后要重新注入（每次 eval 会自动补，别跨页面复用变量）。`
  }
  if (/Illegal invocation/i.test(m)) {
    return `${m}\n→ 把 DOM 方法当成普通函数调了（如 const f = el.click; f()）。要绑定对象：el.click() 或 f.call(el)。`
  }
  return m
}

/* wrapEval 把用户脚本包成 async IIFE 源码:按 async 函数体解析(顶层 await 与
   return 都合法),末尾是表达式语句就提升为 return——浏览器 console 的取值语义;
   解析失败抛「语法错误: …」,报错行号折回用户脚本的行号。 */
function wrapEval(js) {
  const src = String(js ?? '')
  const prefix = '(async function () {\n'
  let body
  try {
    body = acorn.parse(prefix + src + '\n})', { ecmaVersion: 'latest' })
      .body[0].expression.body.body
  } catch (e) {
    const msg = String(e.message || e).replace(/\((\d+):(\d+)\)/,
      (_, l, c) => `(${Math.max(1, l - 1)}:${c})`)
    throw new Error(`语法错误: ${e.name || 'SyntaxError'}: ${msg}`)
  }
  const last = body[body.length - 1]
  if (last && last.type === 'ExpressionStatement') {
    const head = src.slice(0, last.start - prefix.length)
    const expr = src.slice(last.start - prefix.length, last.end - prefix.length)
    const tail = src.slice(last.end - prefix.length)
    return `(async () => {\n${head}return (\n${expr}\n)${tail}})()`
  }
  return `(async () => {\n${src}\n})()`
}

/* withSurface 截图前的上屏保障：视图未挂任何窗口时（浏览器抽屉没开过/
目标是非激活标签——syncHost 只把激活视图挂到上屏宿主），capturePage 报
UnknownVizError、CDP 等首帧直到护栏超时。临时把视图挂到主窗口外沿
（屏幕外 bounds：attach 有合成面但用户不可见），完事摘除并收敛宿主。 */
async function withSurface(tab, fn) {
  const hosts = [getParentWindow(), ...paneWindows].filter((w) => w && !w.isDestroyed())
  const attached = hosts.some((w) => w.contentView.children.includes(tab.view))
  const win = getParentWindow()
  if (attached || !win || win.isDestroyed()) return fn()
  attachKeepFocus(win, tab.view)
  const size = win.getContentSize()
  tab.view.setBounds({ x: -30000, y: 0, width: size[0] || 1280, height: size[1] || 800 })
  try {
    /* 等首帧**真的**合成：固定 300ms 对从没渲染过的冷标签不够（实测 fullPage
       首截撞"未合成首帧"、重试秒过）。轮询 capturePage，成功即走；到上限也放行
       ——降级语义，晚到好过不到。 */
    const cap = Date.now() + 2500
    for (;;) {
      try {
        const img = await tab.view.webContents.capturePage()
        if (img && !img.isEmpty()) break
      } catch { /* 还没合成，继续等 */ }
      if (Date.now() > cap) break
      await delay(120)
    }
    return await fn()
  } finally {
    try {
      if (!win.isDestroyed() && win.contentView.children.includes(tab.view)) {
        win.contentView.removeChildView(tab.view)
      }
    } catch { /* 窗口已销毁 */ }
    syncHost()
  }
}

/* screenshot 截图。默认**视口**——就是浏览器真实渲染的那一块，尺寸与用户所见一致、
   像素坐标与页面视口坐标系一致（最贴近真实交互）；fullPage=true 才截整页，用于看
   整体结构（按视口高分段、每段原生分辨率，避免一张超高图被视觉模型压糊）。
   不做设备仿真：截的就是浏览器真实大小。一律抓「可见视口的合成画面」，不走
   captureBeyondViewport 那条扩展视口路径——它在 Electron 上会把没合成到的区域回成
   黑色。CDP 在 target 换代（导航提交/渲染进程重建的瞬间）会报 target closed 类
   错误——重挂**当前** target 重试一次再定论；仍不行则退 capturePage 保底。 */
async function screenshot(wc, fullPage, selector, zoom) {
  const shoot = () => (selector ? cdpElementShot(wc, selector, zoom) : fullPage ? cdpShot(wc) : cdpViewportShot(wc))
  try {
    return await shoot()
  } catch (err) {
    if (/target|session|context/i.test(String(err?.message || err))) {
      await delay(600)
      try {
        return await shoot()
      } catch (e2) {
        err = e2
      }
    }
    if (selector) throw err // 元素级截图（找不到元素等）不做整屏兜底
    /* CDP 不可用（devtools 已占调试器）时退直接截图，别整个失败 */
    const v = await captureViewport(wc)
    if (v) return { images: [v], note: 'CDP 截图不可用（可能开发者工具已打开），已退为直接截图' }
    throw err
  }
}

/* captureViewport 兜底截图：视图实际画面（未上屏时返回 null）。加护栏——
   capturePage 在没合成面的视图上会一直挂着，不能让它拖到桥超时。 */
async function captureViewport(wc) {
  try {
    const image = await Promise.race([
      wc.capturePage(),
      delay(4000).then(() => { throw new Error('capturePage 超时') }),
    ])
    if (!image.isEmpty()) return image.toPNG().toString('base64')
  } catch { /* 视图未上屏无合成 surface */ }
  return null
}

const CDP_VERSION = '1.3'
const SHOT_TILES = 5 // 整页分段段数上限（控制一次进上下文的图片数）

/*
	withShotEnv 截图共用环境：藏滚动条（分段会溢出，滚动条落图难看），跑完还原；
	用完即摘调试器（只摘自己挂的——长期挂着会让标签变慢）。fn(cdp) 在内层执行。
*/
async function withShotEnv(wc, fn) {
  const ours = !wc.debugger.isAttached()
  if (ours) wc.debugger.attach(CDP_VERSION)
  const cdp = (method, params) => wc.debugger.sendCommand(method, params)
  let hid = false
  try {
    try {
      await cdp('Emulation.setScrollbarsHidden', { hidden: true })
      hid = true
    } catch { /* 老版本无此命令，忽略 */ }
    return await fn(cdp)
  } finally {
    if (hid) {
      try {
        await cdp('Emulation.setScrollbarsHidden', { hidden: false })
      } catch { /* 忽略 */ }
    }
    if (ours) {
      try {
        if (!wc.isDestroyed() && wc.debugger.isAttached()) wc.debugger.detach()
      } catch { /* 视图已销毁 */ }
    }
  }
}

/* shotCapture 截图单次（首帧迟迟不合成时 sendCommand 可能无限挂——护栏要在
   core 桥超时之前收口，并把"为什么失败、下一步怎么办"带给模型）。 */
function shotCapture(cdp, params) {
  return Promise.race([
    cdp('Page.captureScreenshot', params).then((r) => r.data),
    delay(8000).then(() => {
      throw new Error('截图超时:页面未合成首帧（打开浏览器抽屉或切到该标签后再试）')
    }),
  ])
}

/* scrollPos 当前滚动位置（拿不到就当在顶部）。 */
async function scrollPos(cdp) {
  try {
    const r = await cdp('Runtime.evaluate', {
      expression: '[Math.round(window.scrollX), Math.round(window.scrollY)]',
      returnByValue: true,
    })
    if (r.result && Array.isArray(r.result.value)) {
      return { x: r.result.value[0] || 0, y: r.result.value[1] || 0 }
    }
  } catch { /* 忽略 */ }
  return { x: 0, y: 0 }
}

/* cdpViewportShot 视口截图：直接抓当前可见视口那一屏。不设 clip、不走扩展视口
   ——视口截图本来就不需要"截到视口之外"，而那条路径会把没合成到的区域回成黑色。 */
async function cdpViewportShot(wc) {
  return withShotEnv(wc, async (cdp) => {
    return { images: [await shotCapture(cdp, { format: 'png' })] }
  })
}

/* cdpElementShot 截某个元素（矩形→页面坐标）：验证图表/组件这类局部时只截它。 */
/*
cdpElementShot 截某个元素（矩形→页面坐标），并放大到看得清。

为什么要放大：截图原样送多模态模型，图越大分给每个字的像素越少——一个按钮
原尺寸只有几十像素，模型根本看不清它的边框、圆角和小字，于是"截图→改样式
→再截图"来回好几轮也没改对。放大后像素集中在要看的那一块，细节才可辨。

倍数选择：显式给 zoom 就用它；否则按「输出短边至少 320px、长边不超过
1600px」自动算——太小看不清，太大反而会被模型整体压缩回去。
*/
async function cdpElementShot(wc, selector, zoom) {
  return withShotEnv(wc, async (cdp) => {
    const r = await runDeep(wc, `
      const el = __ezOne(${JSON.stringify(selector)})
      if (!el) return null
      el.scrollIntoView({ block: 'center', inline: 'center' })
      const b = __ezAbsRect(el)
      return { x: b.left + window.scrollX, y: b.top + window.scrollY, w: b.width, h: b.height }
    `)
    if (!r) throw new Error(`元素 ${selector} 未找到`)
    const width = Math.max(1, Math.ceil(r.w))
    const height = Math.max(1, Math.ceil(r.h))
    const scale = pickShotScale(width, height, zoom)
    const data = await shotCapture(cdp, {
      format: 'png',
      captureBeyondViewport: true,
      clip: { x: Math.round(r.x), y: Math.round(r.y), width, height, scale },
    })
    const outW = Math.round(width * scale)
    const outH = Math.round(height * scale)
    return {
      images: [data],
      note: `元素 ${selector}，原尺寸 ${width}×${height}，输出 ${outW}×${outH}（放大 ${scale}×）`,
    }
  })
}

/* pickShotScale 选输出倍数：显式 zoom（1–4）优先；否则算出让短边 ≥ 320 的最小
   倍数，并保证长边不超过 1600。 */
function pickShotScale(width, height, zoom) {
  if (zoom > 0) return Math.min(4, Math.max(1, zoom))
  const short = Math.min(width, height)
  const long = Math.max(width, height)
  let scale = short > 0 ? 320 / short : 1
  if (long * scale > 1600) scale = 1600 / long
  return Math.min(4, Math.max(1, Math.round(scale * 10) / 10))
}

/* cdpShot 整页分段截图：逐段滚动到视口、抓真实画面，完了还原滚动位置。
   不用扩展视口取"宽度拉满"——那条路径在 Electron 上会把没合成到的区域回成黑色。
   代价：横向溢出到视口外的部分不在图里（附注提示用 scroll left/right 看）。 */
async function cdpShot(wc) {
  return withShotEnv(wc, async (cdp) => {
    const m = await cdp('Page.getLayoutMetrics')
    const cs = m.cssContentSize || m.contentSize || {}
    const lv = m.cssLayoutViewport || m.layoutViewport || {}
    const vw = Math.max(1, Math.ceil(lv.clientWidth || 0))
    const segH = Math.max(200, Math.ceil(lv.clientHeight || 0) || 800)
    const total = Math.ceil(cs.height || 0)
    if (total <= 0) return { images: [await shotCapture(cdp, { format: 'png' })] } // 尺寸拿不到：退单张
    /* 按**可滚动距离**分段，不按页高：页高 763 / 视口 688 算出 2 段，但第二段
       只能滚 75px，两张图几乎一样（实测）。最后一段对齐页底，不重叠、不遗漏。 */
    const scrollable = Math.max(0, total - segH)
    /* 分段点：从 0 按视口高步进；步进够不到底时，**用贴底那一段替换最后一个
       步进点**（不是追加）。否则页高 1817 / 视口 709 会得到 0/709/1108 三段，
       第二、三段重叠 310px（实测 SEC-3 在两段里各出现一次）。
       正确结果：可滚 1108 → 步进 0、709（覆盖到 1418 已超底部）→ 709 换成 1108
       → 最终 0/1108 两段，恰好首尾相接。 */
    /* 段起点**均匀分布**在 [0, scrollable] 上：段与段之间按等距推进，重叠 =
       视口高 − 间距，间距越接近视口高重叠越小。这样不会出现「步进 + 贴底」
       并存导致末两段大面积重叠（实测 1817/709 曾重叠 310px）。
       页底由最后一段（起点 = scrollable）保证覆盖到。 */
    let raw = Math.ceil(scrollable / segH) + 1
    /* 页高只比视口高一点点（如 763 vs 688）：可滚只有 75px，截两段等于同一屏
       戊两遍。这种就只截一段（顶部），漏掉的 75px 在 note 里说。 */
    if (scrollable < segH * 0.5) raw = 1
    const n = Math.max(1, Math.min(raw, SHOT_TILES))
    const offsets = []
    for (let i = 0; i < n; i++) {
      offsets.push(n === 1 ? 0 : Math.round((scrollable * i) / (n - 1)))
    }
    const segs = n
    const pos = await scrollPos(cdp)
    /* 分段期间把固定/粘性元素（吸顶导航、登录浮层）隐藏掉：它们在每一屏都会
       重复出现，拼起来就是同一条导航重复 N 次（实测 B11 的噪音来源）。
       首段保留——那是页面真实的首屏。 */
    const HIDE_STICKY = `(()=>{window.__ezSticky=[];const st=getComputedStyle(document.documentElement);const scan=(root)=>{let all;try{all=root.querySelectorAll('*')}catch{return}for(const el of all){const cs=getComputedStyle(el);if(cs.position==='fixed'||cs.position==='sticky'){const r=el.getBoundingClientRect();if(r.width>2&&r.height>2){window.__ezSticky.push([el,el.style.visibility]);el.style.visibility='hidden'}}}};scan(document);return window.__ezSticky.length})()`
    const SHOW_STICKY = `(()=>{for(const [el,v] of (window.__ezSticky||[])){try{el.style.visibility=v}catch{}}window.__ezSticky=[];return 1})()`
    const images = []
    try {
      for (let i = 0; i < n; i++) {
        const y = offsets[i]
        await cdp('Runtime.evaluate', { expression: `window.scrollTo(${pos.x}, ${y})` })
        await delay(120) // 等这一屏落帧再抓
        images.push(await shotCapture(cdp, { format: 'png' }))
        /* 首段截完再隐藏：第一屏要保持用户真实所见 */
        if (i === 0 && n > 1) await cdp('Runtime.evaluate', { expression: HIDE_STICKY })
      }
    } finally {
      try {
        await cdp('Runtime.evaluate', { expression: SHOW_STICKY })
      } catch { /* 页面可能已跳走 */ }
      try {
        await cdp('Runtime.evaluate', { expression: `window.scrollTo(${pos.x}, ${pos.y})` })
      } catch { /* 页面可能已跳走 */ }
    }
    const notes = []
    if (segs > n) notes.push(`页面共 ${segs} 段，已截前 ${n} 段；其余滚动后逐屏看或 viewport 截图`)
    /* 只截一段但页面比视口高：说清漏了多少，别让人以为整页都在 */
    if (n === 1 && total > segH) notes.push(`页面高 ${total}、视口 ${segH}：只截了顶部这一屏，底部 ${total - segH}px 需要滚动后再截`)
    /* 横向溢出：宽度方向也切几刀，每列各自截一遍（否则右半边内容永远看不到） */
    const pageW = Math.ceil(cs.width || 0)
    if (pageW > vw + 1) {
      const cols = Math.min(SHOT_TILES, Math.ceil(pageW / vw))
      const wide = []
      try {
        for (let c = 0; c < cols; c++) {
          const x = c === cols - 1 && cols > 1 ? Math.max(0, pageW - vw) : c * vw
          await cdp('Runtime.evaluate', { expression: `window.scrollTo(${x}, 0)` })
          await delay(120)
          wide.push(await shotCapture(cdp, { format: 'png' }))
        }
      } finally {
        try {
          await cdp('Runtime.evaluate', { expression: `window.scrollTo(${pos.x}, ${pos.y})` })
        } catch { /* 页面可能已跳走 */ }
      }
      images.push(...wide)
      notes.push(`页面有横向溢出（宽 ${pageW}，视口 ${vw}）：上面是纵向分段，末尾 ${cols} 张是每列顶部的横向切片`)
    }
    return { images, note: notes.join('；') }
  })
}

/* tabOf 取目标标签（tabId 必填）；取不到报错附当前标签清单（模型自愈）。 */
function tabOf(tabId) {
  const tab = tabs.get(tabId)
  if (!tab) {
    const list = tabList().map((t) => `${t.id}(${t.name})`).join('、') || '无'
    throw new Error(`浏览器标签不存在（当前已有标签：${list}）`)
  }
  return tab
}

/* frameReport 列出子 frame。深查询穿不过**跨域** iframe，这里把帧清单报出来，让
   模型知道可以改用 navigate 直达该 frame 的 URL。拿不到（未 attach）返回空串。 */
async function frameReport(tab) {
  const d = tab.dt
  if (!d || !d.attached || !d.wc || d.wc.isDestroyed()) return ''
  try {
    const { frameTree } = await d.wc.debugger.sendCommand('Page.getFrameTree')
    const frames = []
    const walk = (n) => {
      for (const c of n.childFrames || []) {
        frames.push(c.frame)
        walk(c)
      }
    }
    walk(frameTree)
    if (!frames.length) return ''
    const lines = frames.map((f) => `  ${f.url || '(空)'}${f.name ? ` [name=${f.name}]` : ''}`)
    return `（页面含 ${frames.length} 个子 frame；同源的已并入上面清单，跨域的读不到——可 browser_action navigate 直达其 URL 或改读主文档）\n` + lines.join('\n')
  } catch {
    return ''
  }
}

/* executors 方法名 → {result, images?}；抛错 = 工具失败。
   result 统一为标签状态 JSON（read 的正文放 output，close 为 {id,closed}）。 */
const executors = {
  async start({ name, desc, url, timeoutMs }, actor = {}) {
    const id = createTab(name, desc, 'AI', '')
    const tab = tabs.get(id)
    /* AI 新建即归属该会话：创建即上锁/标「AI 接管中」，不必等第一个动作才锁 */
    if (actor.owner) {
      tab.holder = { kind: 'ai', label: actor.owner, name: actor.ownerName || '' }
      syncHold(tab)
      broadcastTabs(true)
    }
    const note = '已创建并归属本会话（AI 接管中，用户可点「接管」收回）；后续操作用返回的 id，内嵌于工作区抽屉'
    if (!url) return { result: JSON.stringify({ ...tabState(id), note }) }
    markAgentBusy(tab, true)
    try {
      const title = await loadSettled(tab.view.webContents, completeURL(url), timeoutMs || 20000)
      const state = tabState(id)
      if (title) state.title = title
      return { result: JSON.stringify({ ...state, note: `${note};页面已加载` }) }
    } finally {
      markAgentBusy(tab, false)
    }
  },

  async navigate({ tabId, url, timeoutMs }) {
    const tab = tabOf(tabId)
    const target = completeURL(url)
    const { title, fail, timedOut } = await loadSettled(tab.view.webContents, target, timeoutMs || 20000)
    const state = tabState(tab.id)
    if (title) state.title = title
    if (fail) {
      state.note = `加载失败：${fail}；请求的地址是 ${target}，当前页面可能仍是上一个（url/title 是旧页面的）`
      /* 失败页的 title 常常就是目标域名（Chrome 的错误页），留着容易被读成
         「打开成功了」——失败时清掉，只留 note 里的原因 */
      state.title = '(加载失败)'
    } else if (timedOut) {
      state.note = `加载超时（等了 ${timeoutMs || 20000}ms 没有响应，已中止这次导航）：` +
        `目标 ${target} 不响应——可能是端口没服务、防火墙丢包，或站点极慢。` +
        `当前页面不是目标页；确认地址后再试，或把 timeoutMs 调大`
      state.loading = false
      state.title = '(加载超时)'
    }
    return { result: JSON.stringify(state) }
  },

  /* upload 给 <input type=file> 塞文件：只能走 CDP DOM.setFileInputFiles（页面 JS 改不了
     files）。files 是本机绝对路径，逗号分隔；非 multiple 的 input 只设第一个。 */
  async upload({ tabId, selector, files }) {
    const tab = tabOf(tabId)
    if (!selector) throw new Error('upload 需要 selector')
    const list = String(files || '').split(',').map((s) => s.trim()).filter(Boolean)
    if (!list.length) throw new Error('upload 需要 files（本机绝对路径，逗号分隔）')
    const d = devtools.attachTab(tab)
    if (!d.attached) throw new Error(`上传需要 CDP（${d.error || '未挂上'}）`)
    const wc = tab.view.webContents
    const info = await runDeep(wc, `
      const el = __ezOne(${JSON.stringify(selector)})
      return el ? { multiple: !!el.multiple } : null
    `)
    if (!info) throw new Error(`元素 ${selector} 未找到`)
    /* 非 multiple 的 file input 只认第一个文件（浏览器会静默丢掉其余），
       这里就只传第一个并把这件事说出来，别让模型以为全传上去了 */
    const apply = info.multiple ? list : list.slice(0, 1)
    const trimNote = !info.multiple && list.length > 1 ? `（该 input 非 multiple，只设置第一个，其余 ${list.length - 1} 个被忽略）` : ''
    const obj = await d.wc.debugger.sendCommand('Runtime.evaluate', {
      expression: `${DEEP_JS}\n__ezOne(${JSON.stringify(selector)})`,
      includeCommandLineAPI: false,
    })
    if (!obj.result || !obj.result.objectId) throw new Error(`定位 ${selector} 失败`)
    await d.wc.debugger.sendCommand('DOM.setFileInputFiles', { files: apply, objectId: obj.result.objectId })
    await delay(200)
    return { result: JSON.stringify({ ...tabState(tab.id), note: `已向 ${selector} 设置 ${apply.length} 个文件${trimNote}` }) }
  },

  async read({ tabId, mode, selector, chars, timeoutMs }) {
    const tab = tabOf(tabId)
    const limit = chars > 0 ? chars : 4000
    const wc = tab.view.webContents
    await waitIdle(wc, timeoutMs || 8000)
    /* readBody 内部自己完成组装并返回 {result}；外层只负责把异常翻成可读信息 */
    const readBody = async () => {
    let body
    if (mode === 'elements') {
      body = await runDeep(wc, `
        const attr = (v) => String(v).replace(/"/g, '&quot;')
        const cssId = (id) => '#' + (window.CSS && CSS.escape ? CSS.escape(id) : id)
        const unique = (sel) => { try { return __ezAll(sel).length === 1 } catch { return false } }
        /* selector 生成优先级:#id > [name] > [aria-label] > [placeholder] > nth-of-type 路径 */
        const path = (el) => {
          const tag = el.tagName.toLowerCase()
          if (el.id && unique(cssId(el.id))) return cssId(el.id)
          if (el.name && unique(tag + '[name="' + attr(el.name) + '"]')) return tag + '[name="' + attr(el.name) + '"]'
          const aria = el.getAttribute && el.getAttribute('aria-label')
          if (aria && unique(tag + '[aria-label="' + attr(aria) + '"]')) return tag + '[aria-label="' + attr(aria) + '"]'
          const ph = el.getAttribute && el.getAttribute('placeholder')
          if (ph && unique(tag + '[placeholder="' + attr(ph) + '"]')) return tag + '[placeholder="' + attr(ph) + '"]'
          const parts = []
          let n = el
          for (let i = 0; i < 5 && n && n !== el.ownerDocument.body; i++) {
            const parent = n.parentElement
            if (!parent) break
            const same = Array.from(parent.children).filter((c) => c.tagName === n.tagName)
            parts.unshift(same.length > 1 ? n.tagName.toLowerCase() + ':nth-of-type(' + (same.indexOf(n) + 1) + ')' : n.tagName.toLowerCase())
            n = parent
          }
          return parts.join('>')
        }
        const els = __ezAll('a,button,input,select,textarea,[role="button"],[role="link"],[role="tab"],[role="menuitem"],[contenteditable="true"]')
        const out = []
        for (const el of els) {
          if (out.length >= 150) break
          const r = el.getBoundingClientRect()
          if (r.width < 2 || r.height < 2) continue
          const st = getComputedStyle(el)
          if (st.display === 'none' || st.visibility === 'hidden') continue
          let sel
          try { sel = path(el) } catch { continue }
          if (!sel) continue
          const inFrame = el.ownerDocument !== document
          const text = (el.innerText || el.value || el.placeholder || (el.getAttribute && el.getAttribute('aria-label')) || '')
            .trim().replace(/\\s+/g, ' ').slice(0, 60)
          let line = (inFrame ? '[frame] ' : '') + el.tagName.toLowerCase() + ' [' + sel + ']'
          if (el.tagName === 'INPUT' || el.tagName === 'TEXTAREA') line += ' type=' + (el.type || 'text')
          if (text) line += ' "' + text + '"'
          if (el.tagName === 'A' && el.href) line += ' -> ' + el.href.slice(0, 100)
          out.push(line)
        }
        return out.join('\\n')
      `)
    } else if (mode === 'html') {
      body = selector
        ? await runDeep(wc, `
            const el = __ezOne(${JSON.stringify(selector)})
            return el ? el.outerHTML : '(未找到元素 ' + ${JSON.stringify(selector)} + ')'
          `)
        : await wc.executeJavaScript(`document.documentElement.outerHTML`, true)
    } else if (mode === 'element') {
      if (!selector) throw new Error('mode=element 需要 selector')
      body = await runDeep(wc, `
        const el = __ezOne(${JSON.stringify(selector)})
        if (!el) return '(未找到元素 ' + ${JSON.stringify(selector)} + ')'
        const st = getComputedStyle(el)
        const r = __ezAbsRect(el)
        const chain = []
        for (let n = el; n && n.nodeType === 1 && chain.length < 6; n = n.parentElement) {
          const cls = (typeof n.className === 'string' && n.className.trim()) ? '.' + n.className.trim().split(/\\s+/).slice(0, 2).join('.') : ''
          chain.unshift(n.tagName.toLowerCase() + (n.id ? '#' + n.id : '') + cls)
        }
        const attrs = [...el.attributes].map((a) => a.name + '=' + JSON.stringify(a.value)).join(' ')
        const props = ['display', 'position', 'width', 'height', 'color', 'background-color', 'font-size', 'font-weight', 'opacity', 'visibility', 'overflow', 'z-index', 'pointer-events']
        const cs = props.map((p) => p + ':' + st.getPropertyValue(p)).join('; ')
        const text = (el.innerText || el.value || '').trim().replace(/\\s+/g, ' ').slice(0, 200)
        const frame = el.ownerDocument !== document ? '(位于 iframe 内) ' : ''
        return '路径 ' + frame + chain.join(' > ') + '\\n' +
          el.tagName.toLowerCase() + (attrs ? ' ' + attrs : '') + '\\n' +
          '盒 ' + Math.round(r.width) + 'x' + Math.round(r.height) + ' @' + Math.round(r.left) + ',' + Math.round(r.top) + '(顶层视口坐标)\\n' +
          cs + (text ? '\\ntext "' + text + '"' : '')
      `)
    } else if (mode === 'links') {
      /* 给了 selector 就只列它里面的链接：整页 a 标签动辄几百个（导航、推荐、
         页脚），要「搜索结果里的前三条」得先缩到结果块。只取可见的、去重。 */
      const scope = selector ? `__ezOne(${JSON.stringify(selector)}) || document` : 'document'
      body = await runDeep(wc, `
        const root = ${scope}
        const seen = new Set()
        const out = []
        for (const a of (root.querySelectorAll ? root.querySelectorAll('a[href]') : [])) {
          const r = a.getBoundingClientRect()
          if (r.width < 2 || r.height < 2) continue
          const st = getComputedStyle(a)
          if (st.display === 'none' || st.visibility === 'hidden') continue
          const text = (a.innerText || a.textContent || '').trim().replace(/\\s+/g, ' ').slice(0, 80)
          const line = (text || '(无文字)') + ' → ' + a.href
          if (seen.has(line)) continue
          seen.add(line)
          out.push(line)
          if (out.length >= 200) break
        }
        return out.join('\\n')
      `)
    } else if (mode === 'frames') {
      body = (await frameReport(tab)) || '(无子 frame)'
    } else if (selector) {
      /* 正文只读指定子树：门户站的整页正文是几千字导航，白占上下文。
         深查询穿透 shadow DOM 与同源 iframe */
      body = await runDeep(wc, `
        const el = __ezOne(${JSON.stringify(selector)})
        return el ? el.innerText : '(未找到元素 ' + ${JSON.stringify(selector)} + ')'
      `)
    } else {
      /* 正文也穿透 shadow DOM 与同源 iframe：门户/后台系统常把内容挂在
         shadow root 或 iframe 里，document.body.innerText 只给外层壳（常常是
         一片空白），模型据此会误判“页面没内容”。
         每个 root 单独 try：某一帧的异常（畸形 shadow、已卸载的 frame）不能
         把整次 read 拖成 "Script failed to execute"——实测某些门户页就是这里挂的。 */
      body = await runDeep(wc, `
        const parts = []
        let roots = [document]
        try { roots = __ezRoots(document) } catch { roots = [document] }
        for (const root of roots) {
          let text = ''
          try {
            if (root.nodeType === 11) {
              /* shadow root：innerText 不可用（不在渲染树里），textContent 会把
                 style/script 的源码也算进来——克隆一份剔掉再取文本 */
              const c = root.cloneNode(true)
              if (c.querySelectorAll) c.querySelectorAll('script,style,noscript,template').forEach((n) => n.remove())
              text = c.textContent || ''
            } else if (root.body) text = root.body.innerText || '' // document / 同源 iframe
            else if (root.documentElement) text = root.documentElement.innerText || ''
          } catch { text = '' }
          try {
            text = text.replace(/[ \t]+/g, ' ').replace(/\s{3,}/g, '\\n\\n').trim()
          } catch { text = '' }
          if (text) parts.push(text)
        }
        return parts.length ? parts.join('\\n\\n') : '(空页面)'
      `)
    }
    if (mode === 'elements') {
      const extra = await frameReport(tab)
      if (extra) body = String(body || '(无可交互元素)') + '\n' + extra
    }
    /* 截断从头保留（正文开头才是要点），并标出总字数 */
    const text = String(body ?? '')
    const total = [...text].length
    const truncated = total > limit
    return {
      result: JSON.stringify({
        ...tabState(tab.id),
        output: truncated
          ? `${[...text].slice(0, limit).join('')}\n…(过长已截断，共 ${total} 字)`
          : text || (mode === 'links' ? '(无链接)' : '(空页面)'),
        note: truncated ? `过长已截断（共 ${total} 字，返回前 ${limit} 字）` : undefined,
      }),
    }
    }
    try {
      return await readBody()
    } catch (e) {
      console.error('[browser read] mode=%s selector=%s url=%s', mode, selector, (() => { try { return wc.getURL() } catch { return '(wc gone)' } })())
      /* executeJavaScript 的报错只有一句 "Script failed to execute."，不说是哪一步、
         哪个 mode——模型只能二分。这里补上调用参数与降级建议。 */
      const where = `read mode=${mode || 'text'}${selector ? ` selector=${selector}` : ''}`
      const msg = String((e && e.message) || e)
      throw new Error(`${where} 执行失败: ${msg}。` +
        '可改用 selector 精确读、mode=elements 先看结构，或 eval 里自己 querySelector 抠')
    }
  },

  async eval({ tabId, js }) {
    const tab = tabOf(tabId)
    const wc = tab.view.webContents
    await waitIdle(wc, 3000)
    /* 先把深查询辅助挂到页面全局：用户评本里头就能用 __ezOne/__ezAll
       （间接 eval 是全局作用域，不先挂就只是 ReferenceError）。
       只做一次：页面导航后全局对象会丢，所以每次 eval 前补一次（挂载很轻）。 */
    await wc.executeJavaScript(`(() => { ${DEEP_JS} })()`, true).catch(() => {})
    /* 主进程先解析包装(语法错误在这里拦下),页面侧只负责执行与异常透传 */
    const wrapped = wrapEval(js)
    const script = `(async (src) => await (0, eval)('(async()=>{try{return await('+src+')}catch(e){throw new Error((e&&(e.stack||e.message))||String(e))}})()'))(${JSON.stringify(wrapped)})`
    let val
    try {
      val = await wc.executeJavaScript(script, true)
    } catch (err) {
      throw new Error(`eval 执行出错：${explainEvalError(String(err?.message || err))}`)
    }
    let text
    if (val === undefined) text = '(已执行，无返回值)'
    else if (typeof val === 'string') text = val
    else {
      try { text = JSON.stringify(val) } catch { text = String(val) }
    }
    if (text && text.length > 8000) text = text.slice(0, 8000) + '\n…(过长已截断)'
    /* 全局视觉变形会持续污染后续所有截图与坐标（曾有人用 zoom 缩页面把二维码挪进
       视口，结果 selector 截图截到空白）——改了就当场提示，并给出复位入口。 */
    const deformed = await runDeep(wc, `
      const out = []
      for (const pair of [['html', document.documentElement], ['body', document.body]]) {
        const el = pair[1]
        if (!el || !el.style) continue
        for (const p of ['zoom', 'transform', 'filter']) {
          const v = el.style.getPropertyValue(p)
          if (v) out.push(pair[0] + '.' + p + '=' + v)
        }
      }
      return out
    `).catch(() => [])
    if (deformed && deformed.length) {
      text += `\n⚠ 你改动了页面全局视觉属性（${deformed.join('、')}）——这会持续偏移所有元素坐标、selector 截图会截到空白。还原：再 eval 一句把对应属性置空（如 \`document.body.style.zoom=''\` / \`document.documentElement.style.transform=''\`）`
    }
    return { result: JSON.stringify({ ...tabState(tab.id), output: text }) }
  },

  async console({ tabId, mode, errorsOnly }) {
    const tab = tabOf(tabId)
    const d = devtools.attachTab(tab)
    if (d.error) return { result: JSON.stringify({ ...tabState(tab.id), output: `(控制台采集不可用：${d.error})` }) }
    if (mode === 'clear') {
      devtools.clearDevtools(tab)
      return { result: JSON.stringify({ ...tabState(tab.id), output: '(控制台已清空)' }) }
    }
    return { result: JSON.stringify({ ...tabState(tab.id), output: devtools.formatConsole(tab, !!errorsOnly) }) }
  },

  async network({ tabId, index, filter, errorsOnly }) {
    const tab = tabOf(tabId)
    const d = devtools.attachTab(tab)
    if (d.error) return { result: JSON.stringify({ ...tabState(tab.id), output: `(网络采集不可用：${d.error})` }) }
    const out = index > 0
      ? await devtools.formatNetworkDetail(tab, index)
      : devtools.formatNetworkList(tab, { filter: filter || '', errorsOnly: !!errorsOnly })
    return { result: JSON.stringify({ ...tabState(tab.id), output: out }) }
  },

  async screenshot({ tabId, fullPage, selector, zoom, timeoutMs }) {
    const tab = tabOf(tabId)
    const wc = tab.view.webContents
    /* 先挂上屏再等加载：等待期间视图就在合成首帧，避免等完才挂、挂上
       立刻截又撞上"未合成"（首截必超时、重试秒过的根因）。 */
    const shot = await withSurface(tab, async () => {
      await waitIdle(wc, timeoutMs || 10000)
      return screenshot(wc, !!fullPage, selector || '', Number(zoom) || 0)
    })
    return { result: JSON.stringify(tabState(tab.id)), images: shot.images, note: shot.note || '' }
  },

  async activate({ tabId }) {
    const tab = tabOf(tabId)
    selectTab(tab.id)
    return { result: JSON.stringify({ ...tabState(tab.id), note: '已切到前台（用户也会看到这张标签）' }) }
  },

  async list() {
    return { result: JSON.stringify(tabList()) }
  },

  /* 一轮结束：core 通知释放某会话占用的全部页面 */
  async release({ owner }) {
    releaseOwner(typeof owner === 'string' ? owner : '')
    return { result: '{}' }
  },

  /* 接管审批「同意」后 core 调用：清除该标签的用户接管，让本次 AI 调用能拿锁 */
  async releaseUser({ tabId }) {
    releaseUserTakeover(tabId)
    return { result: JSON.stringify({ id: tabId, released: true }) }
  },

  async close({ tabId }) {
    if (!tabs.has(tabId)) return { result: JSON.stringify({ id: tabId, closed: true, note: '标签已不存在(幂等)' }) }
    closeTab(tabId)
    return { result: JSON.stringify({ id: tabId, closed: true }) }
  },
}

function delay(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms))
}

/* ── core 桥客户端 ── */

/* bridgeURL 由本机 core 地址推出（跟随 server.json，重连即生效）。 */
/* bridgeURL 由当前 core 地址推出；地址还没就绪时返回空串（调用方跳过本轮）。 */
function bridgeURL() {
  const base = getBase()
  if (!base) return ''
  const u = new URL(base)
  return `${u.protocol === 'https:' ? 'wss:' : 'ws:'}//${u.host}/api/browser/bridge`
}

function connectBridge() {
  if (bridge) return
  if (!bridgeURL()) {
    /* core 地址还没就绪：稍后再试，绝不猜测端口 */
    if (!bridgeReconnectTimer) {
      bridgeReconnectTimer = setTimeout(() => {
        bridgeReconnectTimer = null
        connectBridge()
      }, 500)
    }
    return
  }
  const token = getToken()
  if (!token) {
    /* 未登录：等页面登录后令牌就位再试（保持轮询，登录完成即连上） */
    if (!bridgeReconnectTimer) {
      bridgeReconnectTimer = setTimeout(() => {
        bridgeReconnectTimer = null
        connectBridge()
      }, 3000)
    }
    return
  }
  const ws = new WebSocket(bridgeURL(), {
    headers: { EzHarnessToken: token },
  })
  bridge = ws
  ws.onmessage = async (ev) => {
    let req
    try { req = JSON.parse(String(ev.data)) } catch { return }
    const exec = executors[req.method]
    let reply
    if (!exec) {
      reply = { id: req.id, ok: false, error: `未知浏览器指令 ${req.method}` }
    } else {
      const params = req.params || {}
      const tab = params.tabId ? tabs.get(params.tabId) : null
      const owner = typeof req.owner === 'string' ? req.owner : ''
      const ownerName = typeof req.ownerName === 'string' ? req.ownerName : ''
      /* 页面准入：同一页面同一时刻只被一个持有者操作。
         - 用户已接管 → AI 的调用一律拒绝（直到用户释放）
         - 被别的会话占用 → 拒绝并告知是谁
         - 放行 → 本次调用的会话成为持有者（跨整轮保持，由 linger 释放） */
      const denied = NO_ADMIT_METHODS.has(req.method) ? null : admit(tab, owner, ownerName, req.method)
      if (denied) {
        reply = { id: req.id, ok: false, error: denied }
      } else {
      /* 放行即上锁：页面浮条显示「AI 操作中 · 输入已锁定」，用户输入在页面里被拦 */
      syncHold(tab)
      markAgentBusy(tab, true)
      try {
        const out = await exec(params, { owner, ownerName })
        /* 执行期间被用户接管：这次调用的结果不可信（页面已被人改过），
           如实告知模型而不是把过时结果当真 */
        if (tab && tab.holder && tab.holder.kind === 'user') {
          reply = { id: req.id, ok: false, error: '用户已接管该页面——本次操作的结果不可信，暂停对这个页面的操作并告知用户' }
        } else {
          reply = { id: req.id, ok: true, result: out.result, images: out.images, note: out.note }
        }
      } catch (err) {
        reply = { id: req.id, ok: false, error: String(err?.message || err) }
      } finally {
        markAgentBusy(tab, false)
      }
      }
    }
    if (ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify(reply))
  }
  const drop = () => {
    /* 桥断了说明 core 不在了：解除全部 AI 占用，别让页面卡在"AI 操作中" */
    for (const tab of tabs.values()) {
      if (tab.holder && tab.holder.kind === 'ai') tab.holder = null
      syncHold(tab)
    }
    broadcastTabs(true)
    if (bridge === ws) bridge = null
    bridgeReconnectTimer = setTimeout(() => {
      bridgeReconnectTimer = null
      connectBridge()
    }, 3000)
  }
  ws.onclose = drop
  ws.onerror = () => ws.close()
}

/* ── renderer IPC（浏览器页 UI + 联动入口；上报者可来自主窗口或弹出窗口） ── */

function registerIpc() {
  /* 浏览器页内容区 rect 上报（ResizeObserver + 显隐联动）：
     非零 = 该页上屏，上报窗口成为宿主、激活视图贴靠；零 = 该页收起/
     切走，仅当上报者就是宿主时视图下线（另一窗口仍呈现则不动） */
  ipcMain.on('ez-browser:content-rect', (e, rect) => {
    const sender = BrowserWindow.fromWebContents(e.sender)
    if (!sender || sender.isDestroyed()) return
    notePane(sender)
    if (!rect || rect.width < 10 || rect.height < 10) {
      if (sender !== hostWindow) return
      paneVisible = false
      const active = tabs.get(activeTab)
      if (active) detachView(active.view, null)
      /* 让出宿主：还开着浏览器页的窗口重新报一次 rect，谁在上屏谁接手 */
      askRepane(sender)
      return
    }
    /* 已弹出为独立窗口：视图归它，其它窗口的上报一律不认（否则两边互相抢，
       表现就是一个窗口白屏 + 来回闪） */
    const owner = ownerWindow()
    if (owner && owner !== sender) {
      if (hostWindow !== owner) {
        hostWindow = owner
        paneVisible = true
        owner.webContents.send('ez-browser:refresh-rect')
      }
      return
    }
    contentRect = rect
    paneVisible = true
    hostWindow = sender
    syncHost()
  })
  /* BrowserPane 挂载时的清单拉取：同时登记"这个窗口有浏览器页"（广播对象） */
  ipcMain.handle('ez-browser:list', (e) => {
    notePane(BrowserWindow.fromWebContents(e.sender))
    return JSON.stringify(tabList())
  })
  ipcMain.on('ez-browser:create', (_e, url) => {
    createTab(hostOf(url || '') || '新标签', '', '用户', url || HOME_PAGE)
  })
  ipcMain.on('ez-browser:navigate', (_e, tabId, url) => {
    const tab = tabs.get(tabId)
    if (!tab || !url) return
    /* AI 持有时改地址栏会被前端禁用，这里再兜一层；用户接管/无主时可用。
       AI 自己的导航走 executors 直接调用，不经过这条 IPC */
    if (tab.holder?.kind === 'ai') return
    tab.view.webContents.loadURL(completeURL(url))
  })
  ipcMain.on('ez-browser:select', (_e, tabId) => selectTab(tabId))
  ipcMain.on('ez-browser:close', (_e, tabId) => closeTab(tabId))
  /* 地址栏刷新钮：与 navigate 同规则，AI 持有时不抢页面 */
  ipcMain.on('ez-browser:reload', (_e, tabId) => {
    const tab = tabs.get(tabId)
    if (!tab || tab.holder?.kind === 'ai') return
    tab.view.webContents.reload()
  })
  /* Ctrl+滚轮：preload 在页面里捕获后转发（sender 就是该标签的 webContents） */
  ipcMain.on('ez-browser:wheel-zoom', (e, dir) => zoomTab(e.sender, dir))

  /* 顶栏下拉（通知、便签）开合：开着的期间藏起视图，否则下拉被页面盖住 */
  ipcMain.on('ez-browser:overlay', (_e, reason, on) => overlayBrowser(String(reason || ''), !!on))
  /* 用户接管/释放页面（页面浮条上的按钮） */
  ipcMain.on('ez-browser:takeover', (_e, tabId) => takeOverTab(String(tabId || '')))
  ipcMain.on('ez-browser:release', (_e, tabId) => releaseTab(String(tabId || '')))
  /* 用户在该标签页里操作过（preload 报上来的真实输入）：焦点是用户自己给的，不要抢回聊天页 */
  ipcMain.on('ez-browser:page-user-input', (e) => {
    for (const tab of tabs.values()) {
      if (tab.view.webContents !== e.sender) continue
      tab.lastUserInput = Date.now()
      return
    }
  })
  /* 页面浮条：加载完先问一次当前状态（主进程之前发的消息页面还没接住）；
     点浮条上的钮就是接管/释放——用户唯一的入口，AI 锁不会把它拦掉 */
  ipcMain.on('ez-browser:hold-sync', (e) => {
    for (const tab of tabs.values()) {
      if (tab.view.webContents === e.sender) {
        syncHold(tab)
        return
      }
    }
  })
  ipcMain.on('ez-browser:hold-action', (e, kind) => {
    for (const tab of tabs.values()) {
      if (tab.view.webContents !== e.sender) continue
      if (kind === 'ai') takeOverTab(tab.id)
      else if (kind === 'user') releaseTab(tab.id)
      return
    }
  })
  /* browser:// chip 定位标签（前端同时展开抽屉页） */
  ipcMain.on('ez-browser:focus-tab', (_e, tabId) => {
    if (tabs.has(tabId)) selectTab(tabId)
  })
}

/* startBrowserModule 壳装配入口。getBase 取值器：core 换端口或切服务器后
重连即跟随。 */
function startBrowserModule({ getBase: baseGetter, getToken: tokenGetter, getParentWindow: parent, findBrowserOwner }) {
  getBase = baseGetter || (() => '')
  getToken = tokenGetter || (() => '')
  getParentWindow = parent
  findOwner = findBrowserOwner || (() => null)
  registerIpc()
  connectBridge()
}

/* overlayBrowser(reason, on)：临时藏起激活标签的视图——WebContentsView 是 OS 层
子视图，永远浮在页面 DOM 之上，页内 z-index 盖不住它（"弹框/下拉不在最上层"
的根因）。

按**原因**登记而不是单一开关：关闭确认框与顶栏下拉（通知、便签）都会藏视图，
各自独立开合，用布尔量会互相覆盖（一个关了把另一个需要的也恢复了）。
没有任何原因时才恢复；恢复时无脑 setVisible(true)（视图只可能因这里被藏）。 */
const overlayReasons = new Set()
function overlayBrowser(reason, on) {
  if (on) {
    overlayReasons.add(reason)
  } else {
    overlayReasons.delete(reason)
  }
  const t = tabs.get(activeTab)
  if (!t) return
  if (overlayReasons.size > 0) {
    const parent = getParentWindow()
    if (hostWindow && parent && hostWindow === parent && !parent.isDestroyed()) {
      t.view.setVisible(false)
    }
  } else if (!t.view.webContents.isDestroyed()) {
    t.view.setVisible(true)
  }
}

module.exports = { startBrowserModule, detachViewsFromWindow, overlayBrowser }
