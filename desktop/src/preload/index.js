/*
preload：向渲染层暴露 desktop 能力（contextBridge，最小面）。
浏览器（web 端）直接访问 core 时没有本脚本——渲染层据此降级。
*/
const { contextBridge, ipcRenderer } = require('electron')

contextBridge.exposeInMainWorld('ez', {
  desktop: true,
  /* 渲染层按平台切换窗口按钮形态（macOS 用原生红绿灯，不再自绘，见 TitleBar） */
  platform: process.platform,
  window: {
    minimize: () => ipcRenderer.send('ez:minimize'),
    toggleMaximize: () => ipcRenderer.invoke('ez:toggle-maximize'),
    isMaximized: () => ipcRenderer.invoke('ez:is-maximized'),
    /* 点 X：返回 {prompt:true} 表示需用户确认（前端弹关闭框），否则已直接隐藏到托盘 */
    closeRequest: () => ipcRenderer.invoke('ez:close-request'),
    /* 关闭框决策：tray=true 隐藏到托盘（remember 记住选择），false 整体退出 */
    closeDecision: (tray, remember) => ipcRenderer.send('ez:close-decision', tray, remember),
    /* 取消关闭确认：恢复被确认框临时藏起的共享浏览器视图 */
    closeCanceled: () => ipcRenderer.send('ez:close-cancel'),
    openUrl: (url) => ipcRenderer.send('ez:open-url', url),
    openApp: (url, title) => ipcRenderer.send('ez:open-app', url, title),
    /* 在系统文件管理器中定位本机文件（资源查看器的当前 tab） */
    reveal: (p) => ipcRenderer.send('ez:reveal', p),
    /* 原生目录选择对话框（资源页目录树），取消返回 null */
    pickDir: () => ipcRenderer.invoke('ez:pick-dir'),
    /* 路径是文件夹时在资源管理器打开它,返回是否已处理 */
    openDir: (p) => ipcRenderer.invoke('ez:open-dir', p),
    /* 系统级关闭（Alt+F4/任务栏）由主进程转到前端弹框 */
    onClosePrompt: (cb) => ipcRenderer.on('ez:close-prompt', () => cb()),
  },
  /* 开机自启动（OS 登录项为唯一事实源）：get/set 均回 {supported, enabled}，
     不支持平台（web/Linux/开发态）supported:false，设置页据此隐藏开关 */
  autolaunch: {
    get: () => ipcRenderer.invoke('ez:get-autolaunch'),
    set: (on) => ipcRenderer.invoke('ez:set-autolaunch', !!on),
  },
  /* 会话令牌同步：页面静默登录后把令牌交给主进程（浏览器桥/coreFetch 用，
     存应用根 session.json） */
  auth: {
    save: (token) => ipcRenderer.send('ez:auth-token', token),
  },
  /* core 进程启停（设置页）：网页端无此组能力，只能看状态 */
  core: {
    stop: () => ipcRenderer.invoke('ez:core-stop'),
    start: () => ipcRenderer.invoke('ez:core-start'),
    restart: () => ipcRenderer.invoke('ez:core-restart'),
  },
  /* 抽屉工具弹出窗口（view: term/file/browser） */
  popout: {
    /* 弹出（已弹出则聚焦）；state 是资源页初始状态快照；
       x/y 是屏幕坐标落点（拖拽脱离用，不给就默认居中） */
    open: (view, state, x, y) => ipcRenderer.invoke('ez:popout', view, state, x, y),
    /* 当前已弹出的工具列表（主窗口启动时同步） */
    tools: () => ipcRenderer.invoke('ez:popout-tools'),
    /* 弹出窗口取初始状态 / 持续上报最新状态（关窗回流快照） */
    take: (view) => ipcRenderer.invoke('ez:popout-take-state', view),
    push: (view, json) => ipcRenderer.send('ez:popout-state', view, json),
    /* 主窗口 → 弹出窗口的外部定位转发 */
    signal: (view, name, value) => ipcRenderer.send('ez:popout-signal', view, name, value),
    /* 关窗回流（主窗口收）：view + 最新状态快照 */
    onClosed: (cb) => ipcRenderer.on('ez:popout-closed', (_e, view, state) => cb(view, state)),
    onSignal: (cb) => ipcRenderer.on('ez:popout-signal', (_e, name, value) => cb(name, value)),
  },
  /* 桌面宠物：打开主窗口；主进程 60ms 推光标窗口内坐标（穿透时渲染层
     收不到 DOM 鼠标事件），渲染层据此判定悬浮并回推是否穿透 */
  pet: {
    openMain: () => ipcRenderer.send('ez:pet-open-main'),
    onMove: (cb) => ipcRenderer.on('ez:pet-move', (_e, x, y) => cb(x, y)),
    passthrough: (on) => ipcRenderer.send('ez:pet-passthrough', !!on),
    drag: (on) => ipcRenderer.send('ez:pet-drag', !!on),
    dragMove: (x, y) => ipcRenderer.send('ez:pet-dragmove', x, y),
    /* 设置页保存成功后通知主进程切显隐（持久化由设置页直连 core 完成） */
    setEnabled: (on) => ipcRenderer.send('ez:pet-set-enabled', !!on),
  },
  /* 桌面通知用：把当前活动会话同步给主进程（正在看的会话完成时不弹系统通知） */
  app: {
    setActiveSession: (rootId) => ipcRenderer.send('ez:active-session', String(rootId || '')),
  },
  /* 通知：铃铛球开独立通知窗（open）；通知窗点条目 → 主进程亮主窗并把
     跳转载荷（{rootId,forkId,id,target}）转给主窗渲染层（jump / onJump） */
  notice: {
    open: () => ipcRenderer.send('ez:notice-open'),
    jump: (payload) => ipcRenderer.send('ez:notice-jump', payload),
    onJump: (cb) => ipcRenderer.on('ez:notice-jump', (_e, payload) => cb(payload)),
  },
  /* 电脑接管提示（独立覆盖窗）：主进程轮询 /api/cua/active 后推状态 */
  cua: {
    onState: (cb) => ipcRenderer.on('ez:cua-state', (_e, info) => cb(info)),
  },
  /* 便签：便签球开小窗；小窗点条目 → 主进程亮主窗并转发卡片 id
     （空串 = 只打开便签页，不定位） */
  pin: {
    open: () => ipcRenderer.send('ez:pin-open'),
    jump: (cardId) => ipcRenderer.send('ez:pin-jump', typeof cardId === 'string' ? cardId : ''),
    onJump: (cb) => ipcRenderer.on('ez:pin-focus', (_e, cardId) => cb(cardId)),
  },
  browser: {
    /* 标签清单（JSON 字符串）订阅与拉取 */
    onTabs: (cb) => ipcRenderer.on('ez-browser:tabs', (_e, payload) => cb(payload)),
    list: () => ipcRenderer.invoke('ez-browser:list'),
    create: (url) => ipcRenderer.send('ez-browser:create', url),
    navigate: (tabId, url) => ipcRenderer.send('ez-browser:navigate', tabId, url),
    select: (tabId) => ipcRenderer.send('ez-browser:select', tabId),
    close: (tabId) => ipcRenderer.send('ez-browser:close', tabId),
    reload: (tabId) => ipcRenderer.send('ez-browser:reload', tabId),
    /* 主窗口抽屉页（BrowserPane）：内容区 rect 上报（WebContentsView 贴靠） */
    reportRect: (rect) => ipcRenderer.send('ez-browser:content-rect', rect),
    /* 视图被摘出窗口（弹窗关闭/拖拽取消）后请抽屉页重新上报 rect 回挂 */
    onRefreshRect: (cb) => ipcRenderer.on('ez-browser:refresh-rect', () => cb()),
    /* browser:// chip 定位标签（前端同时展开抽屉页） */
    focusTab: (tabId) => ipcRenderer.send('ez-browser:focus-tab', tabId),
    /* 顶栏下拉开合期间藏起页面视图（否则原生视图盖住下拉） */
    overlay: (reason, on) => ipcRenderer.send('ez-browser:overlay', reason, on),
    /* 用户接管页面（AI 的操作立即被拒）/ 释放锁 */
    takeOver: (tabId) => ipcRenderer.send('ez-browser:takeover', tabId),
    releaseTab: (tabId) => ipcRenderer.send('ez-browser:release', tabId),
  },
  /* 资源页 HTML 内嵌预览（独立 WebContentsView，按窗口上报矩形） */
  preview: {
    load: (url) => ipcRenderer.send('ez-preview:load', url),
    show: (rect) => ipcRenderer.send('ez-preview:show', rect),
    hide: () => ipcRenderer.send('ez-preview:hide'),
    reload: (url) => ipcRenderer.send('ez-preview:reload', url),
    /* 预览页里按 Ctrl+S → 通知宿主页面保存当前 HTML tab */
    onSave: (cb) => ipcRenderer.on('ez-preview:save', () => cb()),
    offSave: () => ipcRenderer.removeAllListeners('ez-preview:save'),
  },
})
