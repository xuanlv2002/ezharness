/*
ezharness desktop：Electron 壳主进程——拉起 core sidecar，健康就绪后开主窗口加载 core 伺服的页面。
core 是唯一业务后端，本进程只做壳与桌面资产，不做业务。
*/
const { app, BrowserWindow, Tray, Menu, ipcMain, shell, nativeImage, screen, dialog, Notification } = require('electron')
const path = require('path')
const fs = require('fs')
const http = require('http')
const https = require('https')
const { spawn, execFileSync } = require('child_process')
const { startBrowserModule, overlayBrowser } = require('./browser')
const { startPreviewModule, overlayPreview } = require('./preview')
const { attachInspectMenu } = require('./inspect')

/*
testMode 自测模式（EZHARNESS_TEST=1）：给自动化验收用的第二个壳实例。
正式端同时开着也不冲突——userData 跟着 EZHARNESS_ROOT 走（单实例锁按
userData 目录算），不建托盘与悬浮球，按 EZHARNESS_CDP_PORT 开远程调试
端口供 CDP 脚本驱动。不传该变量时一切照旧。
*/
const testMode = process.env.EZHARNESS_TEST === '1'

/* 应用名先行确定：mac/Linux 的用户数据目录由 app.getPath('userData') 推导，
   不设置时开发态会用 package.json 的 name（ezharness-desktop）。 */
app.setName('ezharness')
/* Windows 系统通知（右下角弹窗）需要 AppUserModelID 与安装包的 appId 对应 */
if (process.platform === 'win32') app.setAppUserModelId('ezharness')

/*
userData 的归属决定"这是不是同一个应用"——单实例锁、窗口状态、登录项都按它算。

- 安装版：系统用户数据目录（见下方 rootDir），全部安装版实例共用，互为同一应用
- 开发态：跟着应用根走（release/dev/user-data）。这样开发版和已安装的正式版是
  **两个应用**：可以同时开着，谁也不会把谁顶掉（单实例锁各算各的），窗口状态
  互不污染。开发阶段不必为了调试先卸载正式版。
- 显式给了 EZHARNESS_ROOT：userData 放在该根下，多套开发数据互不干扰。

安装版**不能**改 userData：rootDir() 在安装态返回的正是 app.getPath('userData')，
再拼一层就会变成 userData/user-data，等于把老用户的窗口状态与登录项搬走。
*/
if (!app.isPackaged || process.env.EZHARNESS_ROOT) {
  app.setPath('userData', path.join(rootDir(), 'user-data'))
  fs.mkdirSync(app.getPath('userData'), { recursive: true })
}
if (testMode && process.env.EZHARNESS_CDP_PORT) {
  // 必须在 ready 前挂：之后 Chromium 不再接受该开关
  app.commandLine.appendSwitch('remote-debugging-port', String(process.env.EZHARNESS_CDP_PORT))
}

let mainWindow = null
let tray = null
let coreProc = null
let quitting = false
let coreReady = false
let corePort = 5260
/* 本机 core origin。初始为空而不是写死 5260：写死的话，refreshActiveBase 之前
   任何一次 apiBase() 都会打到 5260——那个端口上可能是另一个实例（开发版与
   安装版并存时），等于拿别人的数据办事。空值时 apiBase() 先刷新再返回。 */
let activeBase = ''
/* 桌面宠物：透明置顶小窗，固定 288×288 一次到位（不动态扩缩）。默认
   整窗鼠标穿透（透明区点击归下层应用）。悬浮/穿透判定：主进程 60ms 轮询
   把光标换算成窗口内坐标推给渲染层（ez:pet-move），渲染层用
   elementFromPoint 判断光标是否压在实体小部件（头像/球/应用栏）上——
   压上才关穿透、并据此放展开动画；透明处一律保持穿透。不用"离中心多少
   距离"的圆判定：那样圈内整片透明白区都会被吃掉，垃圾桶这类就点不到。 */
let petWindow = null
let noticeWindow = null
let notifyTimer = null
/* 渲染层当前活动会话（前端 activate 时经 IPC 同步）：桌面完成通知据此跳过「正在看」的会话 */
let activeRootId = ''
let pinWindow = null
let cuaOverlay = null // 电脑接管提示窗（透明置顶，不抢焦点/鼠标穿透）
let cuaOverlayInfo = { active: false }
let cuaPollTimer = null
const PET_SIZE = 288
/* 头像（悬浮球）在宠物窗内的可见尺寸与居中偏移：拖拽钳制以「球」为准，
   窗口可以越过屏幕顶，但球必须留在工作区内 */
const PET_AVATAR = 72
const PET_AVATAR_OFFSET = (PET_SIZE - PET_AVATAR) / 2
/* 工作区 pane（浏览器 / 终端 / 资源）共用的最小内容尺寸。抽屉底宽、
   主窗口与弹出窗的最小尺寸都以它为基准——pane 被压成细条后页面会错位 */
const PANE_MIN_WIDTH = 640
const PANE_MIN_HEIGHT = 480
let petHoverTimer = null
let petDrag = null // { dx, dy }：拖拽中光标与窗口左上角的偏移（JS 拖拽替代 app-region）
/* 会话令牌：页面静默登录后经 ez:auth-token 交给主进程，存 <应用根>/session.json。
   令牌持久（core 重启不换），主进程的浏览器桥/coreFetch 都用它；文件丢失 =
   页面启动时自动登录再同步一次。 */
let sessionToken = ''
function loadSessionToken() {
  try {
    sessionToken = JSON.parse(fs.readFileSync(path.join(rootDir(), 'session.json'), 'utf8')).token || ''
  } catch {
    sessionToken = ''
  }
}
function saveSessionToken(t) {
  sessionToken = t || ''
  try {
    fs.writeFileSync(path.join(rootDir(), 'session.json'), JSON.stringify({ token: sessionToken }, null, 2))
  } catch {
    /* 只写内存：本次会话仍可用 */
  }
}
let findBrowserPopout = () => null // registerIpc 注入：当前浏览器页的独立窗口（无则 null）

/* 页面基地址：开发模式（EZHARNESS_DEV_URL=vite dev server）走热更页面
   （其 /api 代理到 core）；否则用本机 core。每次取前重读 server.json，
   core 换端口后新窗口与桥跟着走。 */
function pageBase() {
  refreshActiveBase()
  if (process.env.EZHARNESS_DEV_URL) return process.env.EZHARNESS_DEV_URL
  return activeBase
}

/* apiBase 主进程访问 core 的真实地址（开发模式也不走 Vite 代理）。 */
function apiBase() {
  if (!activeBase) refreshActiveBase()
  return activeBase
}

/* refreshActiveBase 跟随本机 server.json。 */
function refreshActiveBase() {
  refreshPort()
  activeBase = `http://127.0.0.1:${corePort}`
}

/*
probeBase 探活本机 core，并确认它是不是**我这个根**的 core。

开发版与安装版可能同时在跑，各自的端口是各自动态挑的；端口号撞上（或
server.json 残留着旧端口）时，盲目附着会连到对方的 core——界面里出现的
就是另一套数据。core 的 health 带 dataDir，比对一致才算"我的"。
wantDir 为空时只探活不校验（首次拉起前的可用性检查）。
*/
function probeBase(base, timeoutMs = 1500, wantDir = '') {
  return new Promise((resolve) => {
    let u
    try {
      u = new URL(base)
    } catch {
      resolve(false)
      return
    }
    const mod = u.protocol === 'https:' ? https : http
    const req = mod.get(
      {
        host: u.hostname.replace(/^\[|\]$/g, ''),
        port: u.port || (u.protocol === 'https:' ? 443 : 80),
        path: '/api/app/health',
        timeout: timeoutMs,
      },
      (res) => {
        let body = ''
        res.setEncoding('utf8')
        res.on('data', (chunk) => {
          body += chunk
        })
        res.on('end', () => {
          try {
            const info = JSON.parse(body)
            if (res.statusCode !== 200 || info.ok !== true) return resolve(false)
            /* 给了 wantDir 就必须是同一套数据；否则说明端口上是别人的 core */
            if (wantDir && path.resolve(String(info.dataDir || '')) !== path.resolve(wantDir)) {
              console.log(`[probe] ${base} 上是另一个 core（dataDir=${info.dataDir}），不附着`)
              return resolve(false)
            }
            resolve(true)
          } catch {
            resolve(false)
          }
        })
      },
    )
    req.on('error', () => resolve(false))
    req.on('timeout', () => {
      req.destroy()
      resolve(false)
    })
  })
}

/* 页面地址：鉴权由页面启动时静默完成（令牌入 localStorage，cookie 由登录响应下发）。 */
function pageUrl(suffix) {
  return `${pageBase()}${suffix}`
}

/* failStart 打包环境没有终端可看：启动失败弹系统对话框，细节留在日志里。 */
function failStart(msg) {
  if (app.isPackaged) dialog.showErrorBox('ezharness 启动失败', msg)
}

/*
installAppMenu 固定应用菜单：macOS 需要标准编辑快捷键（Cmd+C/V/A），但
默认 View 菜单的 Cmd+＋/－ 会抢掉共享浏览器的缩放；Windows/Linux 无自定义
菜单需求，直接去掉（标题栏自绘）。只保留 app/编辑/窗口三组。
*/
function installAppMenu() {
  if (process.platform !== 'darwin') {
    Menu.setApplicationMenu(null)
    return
  }
  Menu.setApplicationMenu(
    Menu.buildFromTemplate([{ role: 'appMenu' }, { role: 'editMenu' }, { role: 'windowMenu' }]),
  )
}

/* coreFetch 主进程访问 core API，统一带头。 */
function coreFetch(pathname, opts = {}) {
  return fetch(`${apiBase()}${pathname}`, {
    ...opts,
    headers: { 'Content-Type': 'application/json', EzHarnessToken: sessionToken, ...(opts.headers || {}) },
  })
}

/* guardWebContents 导航守卫：只许停留在 core origin，外部目标转系统浏览器。 */
function guardWebContents(wc) {
  const coreOrigin = () => new URL(pageBase()).origin
  wc.on('will-navigate', (e, url) => {
    let same = false
    try {
      same = new URL(url).origin === coreOrigin()
    } catch {
      /* 非法 URL 一律拦 */
    }
    if (same) return
    e.preventDefault()
    if (/^https?:\/\//.test(url)) shell.openExternal(url)
  })
  wc.setWindowOpenHandler(({ url }) => {
    let same = false
    try {
      same = new URL(url).origin === coreOrigin()
    } catch {
      /* 非法 URL 一律拒 */
    }
    if (same) return { action: 'allow' }
    if (/^https?:\/\//.test(url)) shell.openExternal(url)
    return { action: 'deny' }
  })
}

/*
core exe 所在目录：打包后三 exe 同放应用根（安装器布局，PATH 直达）；
开发模式在 release/dev/。mac 的 extraFiles 落 .app/Contents/，可执行文件
在 Contents/MacOS/，所以 packaged 取 exe 目录的上一级。
*/
function coreDir() {
  if (!app.isPackaged) return path.join(path.resolve(__dirname, '../../..'), 'release', 'dev')
  const exeDir = path.dirname(process.execPath)
  return process.platform === 'darwin' ? path.join(exeDir, '..') : exeDir
}

/*
rootDir 是配置与数据根（ezharness.json + data/）：
- 开发态：release/dev（与 core 产物同目录，dev.bat 的既有习惯）
- 安装版（Windows NSIS / macOS / Linux）：系统用户数据目录
  （%APPDATA%\ezharness、~/Library/Application Support/ezharness、
  ~/.config/ezharness）。安装目录会被升级/卸载整目录删除，配置与数据
  放这里才能跨版本保留。EZHARNESS_ROOT 可显式覆盖。
安装版的 userData 才是系统目录；开发态的 userData 跟着应用根走（见顶部），
这样开发版与正式版是两个应用、可以并存。
*/
function rootDir() {
  if (process.env.EZHARNESS_ROOT) return path.resolve(process.env.EZHARNESS_ROOT)
  if (!app.isPackaged) return coreDir()
  return app.getPath('userData')
}

/*
migrateLegacyRoot 旧版 Windows 安装版把数据放在安装目录 resources/ 下，
升级时会被 NSIS 连目录一起删掉。新版本改用用户数据目录后，这里把仍能
找到的旧数据补过去：只迁 data/、只补缺不覆盖（新目录已有 data/ 就跳过）。
ezharness.json 不迁移——由 core 在新根下按默认重建（旧版 dataDir 是指向
安装目录的绝对路径，沿用会让数据继续落在会被卸载器删除的位置）。
注意升级安装会先跑旧版卸载器、旧目录多半已被清空——这个迁移兜的是
覆盖安装/手动搬运的场景，不能挽回已被卸载器删除的数据。
*/
function migrateLegacyRoot() {
  if (!app.isPackaged || process.platform !== 'win32') return
  if (process.env.EZHARNESS_ROOT) return
  const legacy = coreDir()
  const root = rootDir()
  if (path.resolve(legacy) === path.resolve(root)) return
  const dst = path.join(root, 'data')
  if (fs.existsSync(dst)) return
  const src = path.join(legacy, 'data')
  if (!fs.existsSync(src)) return
  try {
    copyMissing(src, dst)
    console.log(`[migrate] ${src} -> ${dst}`)
  } catch (err) {
    console.error(`旧数据迁移失败（${src}）：`, err.message)
  }
}

/* copyMissing 递归复制，目标已存在的文件一律不覆盖。 */
function copyMissing(src, dst) {
  const st = fs.statSync(src)
  if (st.isDirectory()) {
    fs.mkdirSync(dst, { recursive: true })
    for (const name of fs.readdirSync(src)) copyMissing(path.join(src, name), path.join(dst, name))
  } else if (!fs.existsSync(dst)) {
    fs.copyFileSync(src, dst)
  }
}

/*
loginPath 解析登录 shell 的 PATH：macOS 从 Finder/Dock 启动时只有 launchd
的最小 PATH，go/node/python 等工具找不到。开发态继承终端环境，不用探测。
*/
function loginPath() {
  if (process.platform !== 'darwin' || !app.isPackaged) return process.env.PATH
  try {
    const { execFileSync } = require('child_process')
    const sh = process.env.SHELL || '/bin/zsh'
    /* fish 的 $PATH 是列表，需显式用冒号连接 */
    const expr = path.basename(sh) === 'fish' ? 'string join : $PATH' : 'printf %s "$PATH"'
    const out = execFileSync(sh, ['-ilc', expr], {
      encoding: 'utf8',
      timeout: 5000,
      stdio: ['ignore', 'pipe', 'ignore'],
    })
    const lines = out.trim().split(/\r?\n/).filter(Boolean)
    return lines.length ? lines[lines.length - 1] : process.env.PATH
  } catch {
    return process.env.PATH
  }
}

/* readCoreConfig 读配置目录 ezharness.json（缺失按默认端口） */
function readCoreConfig() {
  try {
    return JSON.parse(fs.readFileSync(path.join(rootDir(), 'ezharness.json'), 'utf8'))
  } catch {
    return {}
  }
}

/*
readServerInfo 读应用根的 server.json（core 常驻实例簿记）。端口以它
为准（core 换端口重启后重读即跟随）；首次运行没有该文件，回落
ezharness.json 的 port。
*/
/*
refreshPort 决定连哪个端口。server.json 是"当前跑着的 core"的簿记，优先信它
（core 换端口重启后能跟上）；但它可能残留——上一次运行留下的记录，指向的端口
现在也许是**另一个实例**（开发版与安装版并存时）。所以带 dataDir 的这份记录
必须自证归属：数据目录对不上就不用它，回落到 ezharness.json 里配的端口。
*/
function refreshPort() {
  const wantDir = dataDirOf(rootDir())
  try {
    const si = JSON.parse(fs.readFileSync(path.join(rootDir(), 'server.json'), 'utf8'))
    const siDir = si.dataDir ? path.resolve(String(si.dataDir)) : ''
    if (si.port > 0 && (!siDir || siDir === path.resolve(wantDir))) {
      corePort = si.port
      return
    }
    if (si.port > 0) {
      console.log(`[port] server.json 指向 ${si.port}，但那是另一个 core 的数据（${si.dataDir}），忽略`)
    }
  } catch {
    /* 无 server.json：首次运行 */
  }
  const cfg = readCoreConfig()
  corePort = cfg.port || 5260
}

/*
ensureCore 附着或拉起本机 core 并等健康就绪（30s 超时）：已在跑（可能是
ezharness server / cli 拉起的）直接附着，没跑则 detached 拉起。core 是
独立常驻进程：CLI 与桌面退出都不碰它（stop 走 ezharness stop 或设置页）。
仅当本进程是拉起者时保留子进程句柄用于崩溃检测。
*/
async function ensureCore() {
  refreshActiveBase()
  /* 附着前确认是自己这套数据的 core：端口可能与另一个实例（开发版/安装版）
     撞上，附错了界面里就是别人的数据 */
  if (await probeBase(activeBase, 1500, dataDirOf(rootDir()))) {
    console.log(`core 已在运行（${activeBase}），附着`)
    return
  }
  return spawnCore(rootDir())
}

/* dataDirOf 取某个应用根解析后的数据目录（与 core 的 chdir 目标一致）。 */
function dataDirOf(root) {
  try {
    const cfg = JSON.parse(fs.readFileSync(path.join(root, 'ezharness.json'), 'utf8'))
    if (cfg.dataDir) return path.isAbsolute(cfg.dataDir) ? cfg.dataDir : path.join(root, cfg.dataDir)
  } catch {
    /* 没有配置：core 会落在 <root>/data */
  }
  return path.join(root, 'data')
}

/* spawnCore detached 拉起 core 并等健康就绪（30s 超时）。 */
function spawnCore(root) {
  const exe = process.env.EZHARNESS_CORE_EXE ||
    path.join(coreDir(), 'ezharness-core.exe')
  if (!fs.existsSync(exe)) {
    console.error(`core 不存在: ${exe}（先构建 core）`)
    app.quit()
    return Promise.reject(new Error('core missing'))
  }
  try {
    fs.mkdirSync(root, { recursive: true })
  } catch (err) {
    console.error(`数据目录不可用: ${root}（${err.message}）`)
    app.quit()
    return Promise.reject(new Error('root dir unavailable'))
  }
  /* 打包产物经压缩/解压后可能丢可执行位（mac/Linux） */
  if (process.platform !== 'win32') {
    try {
      fs.chmodSync(exe, 0o755)
    } catch {
      /* 只读挂载或权限不足：交给 spawn 报错 */
    }
  }
  /* detached + windowsHide：core 独立常驻（stop 走 ezharness stop 或设置页）。
     windowsHide 下 core 没有控制台，由 core 自己分配隐藏控制台，避免它
     spawn 的控制台程序（git/cmd/taskkill）各弹一个黑框。日志走 core 自己的文件 */
  const proc = spawn(exe, ['--root', root], {
    cwd: root, stdio: 'ignore', detached: true, windowsHide: true,
    env: { ...process.env, PATH: loginPath() },
  })
  coreProc = proc
  proc.on('error', (err) => {
    if (proc !== coreProc) return
    console.error('core 启动失败:', err.message)
    failStart(`无法启动 core：${err.message}`)
    quitting = true
    app.quit()
  })
  /* 本进程拉起的 core 崩溃：桌面壳报错退出（附着场景无句柄，由 ezharness server 兜）。
     设置页停/重启时先把 coreProc 置空，旧进程的退出事件据此忽略。 */
  proc.on('exit', (code) => {
    if (proc !== coreProc) return
    if (!quitting) {
      console.error('core 进程退出，桌面壳随之退出')
      if (!coreReady) {
        failStart(`core 启动失败（退出码 ${code}）。\n请确认数据目录可写：${root}\n日志：${path.join(root, 'data', 'logs')}`)
      }
      quitting = true
      app.quit()
    }
  })
  const started = Date.now()
  return new Promise((resolve, reject) => {
    const tick = async () => {
      if (quitting) {
        reject(new Error('quitting'))
        return
      }
      // 新进程可能按 ezharness.json 落在别的端口（上一轮 server.json 已失效）
      refreshActiveBase()
      /* 必须带 wantDir 校验：自己的 core 没起来、而该端口上恰好是另一个实例
         （开发版/安装版共存）的 core 时，不带校验会误判启动成功并附到别人的
         数据上——这正是本 commit 要根治的问题。 */
      if (await probeBase(activeBase, 1500, dataDirOf(rootDir()))) {
        coreReady = true
        resolve()
        return
      }
      if (Date.now() - started > 30000) {
        console.error('core 健康检查超时（30s）')
        failStart(`core 30 秒内未就绪。\n请确认端口 ${corePort} 未被占用、数据目录可写：${root}\n日志：${path.join(root, 'data', 'logs')}`)
        quitting = true
        app.quit()
        reject(new Error('health timeout'))
        return
      }
      setTimeout(tick, 300)
    }
    void tick()
  })
}

/* corePid 读 server.json 的 core 进程号。 */
function corePid() {
  try {
    const si = JSON.parse(fs.readFileSync(path.join(rootDir(), 'server.json'), 'utf8'))
    return si.pid > 0 ? si.pid : 0
  } catch {
    return 0
  }
}

/* stopCore 停本机 core 并等探活失败（设置页进程控制用）。 */
async function stopCore() {
  refreshActiveBase()
  if (!(await probeBase(activeBase))) return { ok: true }
  const pid = corePid()
  if (!pid) return { ok: false, error: 'server.json 里没有 core 进程号' }
  const proc = coreProc
  coreProc = null // 停进程期间旧句柄的退出不算崩溃
  try {
    if (process.platform === 'win32') execFileSync('taskkill', ['/PID', String(pid), '/T', '/F'])
    else process.kill(pid, 'SIGTERM')
    const deadline = Date.now() + 5000
    while (Date.now() < deadline) {
      if (!(await probeBase(activeBase, 300))) return { ok: true }
      await new Promise((r) => setTimeout(r, 200))
    }
    if (proc) coreProc = proc // 没停掉：恢复崩溃监听
    return { ok: false, error: 'core 未在 5 秒内退出' }
  } catch (err) {
    if (proc && proc.exitCode === null && proc.signalCode === null) coreProc = proc
    return { ok: false, error: err.message }
  }
}

/* startCore 拉起本机 core；已在运行则直接附着。 */
async function startCore() {
  refreshActiveBase()
  if (await probeBase(activeBase)) return { ok: true }
  try {
    await spawnCore(rootDir())
    return { ok: true }
  } catch (err) {
    return { ok: false, error: err.message }
  }
}

/* restartCore 先停再起（换新构建的二进制）。 */
async function restartCore() {
  const stopped = await stopCore()
  if (!stopped.ok) return stopped
  return startCore()
}

/* createMainWindow 主窗口：Windows/Linux 无边框（前端 TitleBar 自绘 +
   app-region 拖拽）；macOS 保留原生红绿灯并放到左侧，贴合系统习惯 */
function createMainWindow() {
  const cfg = readCoreConfig()
  mainWindow = new BrowserWindow({
    width: cfg.windowWidth || 1280,
    height: cfg.windowHeight || 800,
    /* 侧栏 64 + 聊天主列 480 + 抽屉 pane 底宽；高度 = 标题栏 + pane 头部 + 内容 */
    minWidth: 64 + 480 + PANE_MIN_WIDTH,
    minHeight: PANE_MIN_HEIGHT + 120,
    /* macOS：hiddenInset 隐藏标题栏但保留原生交通灯（前端不再自绘三键）；
       位置按 34px 自绘标题栏垂直居中、与侧栏 logo 左缘对齐 */
    ...(process.platform === 'darwin'
      ? { titleBarStyle: 'hiddenInset', trafficLightPosition: { x: 16, y: 11 } }
      : { frame: false }),
    /* 不可全屏：共享浏览器标签里的页面 requestFullscreen（双击视频/图片常见）
       会把承载它的窗口整个拉成全屏——主窗本就无边框、独立窗全屏后框也没了，
       用户拿不到关闭入口。禁掉窗口全屏后页面改在视图框内铺满，不接管整屏。
       macOS 下该选项同时让绿灯执行「最大化」而非全屏，与前端自绘按钮语义一致。 */
    fullscreenable: false,
    show: false,
    autoHideMenuBar: true,
    webPreferences: {
      preload: path.join(__dirname, '../preload/index.js'),
    },
  })
  mainWindow.loadURL(pageUrl('/?desktop=1'))
  guardWebContents(mainWindow.webContents)
  attachInspectMenu(mainWindow.webContents)
  mainWindow.once('ready-to-show', () => mainWindow.show())
  /* 系统级关闭（Alt+F4/任务栏 X）拦截：与标题栏 X 同一条询问流程 */
  mainWindow.on('close', (e) => {
    if (!quitting) {
      e.preventDefault()
      void handleCloseRequest()
    }
  })
}

/* coreSettings 读/写 core 的用户设置（关闭到托盘等） */
async function coreSettings() {
  try {
    const res = await coreFetch('/api/settings')
    return await res.json()
  } catch {
    return {}
  }
}
/* saveSetting 写 core 的单个用户设置（core 不可达时保持现状） */
async function saveSetting(patch) {
  try {
    await coreFetch('/api/settings', { method: 'POST', body: JSON.stringify(patch) })
  } catch {
    /* core 不可达时保持现状 */
  }
}

/* createPetWindow 桌面宠物：透明置顶 288 固定小窗，头像中心落在鼠标
   所在屏右下（距边 72）。默认整窗穿透，悬浮判定与穿透切换见 ez:pet-hover。 */
function createPetWindow() {
  const area = screen.getDisplayNearestPoint(screen.getCursorScreenPoint()).workArea
  const win = new BrowserWindow({
    width: PET_SIZE,
    height: PET_SIZE,
    x: area.x + area.width - PET_SIZE / 2 - 72,
    y: area.y + area.height - PET_SIZE / 2 - 72,
    frame: false,
    transparent: true,
    resizable: false,
    skipTaskbar: true,
    alwaysOnTop: true,
    /* macOS 默认把窗口 y 钳制在菜单栏下方；头像在 288 窗内居中（y=108），
       不加这个拖到最上方仍会留约 108px 空隙。放开后窗口可越过屏幕顶，
       悬浮球才能贴到菜单栏（仅 macOS 生效，其他平台无副作用） */
    enableLargerThanScreen: true,
    hasShadow: false,
    show: false,
    autoHideMenuBar: true,
    webPreferences: {
      preload: path.join(__dirname, '../preload/index.js'),
    },
  })
  win.loadURL(pageUrl('/?desktop=1&pet=1'))
  guardWebContents(win.webContents)
  /* 右键只弹「关闭悬浮球」（头像层放行 contextmenu，见 AssistantPet） */
  win.webContents.on('context-menu', () => {
    Menu.buildFromTemplate([{ label: '关闭悬浮球', click: () => { if (petWindow && !petWindow.isDestroyed()) petWindow.hide(); void saveSetting({ petEnabled: false }) } }]).popup()
  })
  win.once('ready-to-show', () => win.show())
  win.on('closed', () => {
    petWindow = null
  })
  return win
}

/*
电脑接管提示（Windows）：desktop 主进程每 400ms 轮询 core 的
/api/cua/active；接管态（computer action=active 经用户同意）显示透明
置顶全屏覆盖层——四边呼吸光晕 + 顶部胶囊「AI 正在控制电脑 · 按 Esc 紧急退出」。
不抢焦点、鼠标穿透、不进任务栏；Esc 急停在 core（低级键盘钩子）里取消本轮。
*/
function createCuaOverlayWindow() {
  const d = screen.getPrimaryDisplay()
  const b = d.bounds
  const win = new BrowserWindow({
    x: b.x,
    y: b.y,
    width: b.width,
    height: b.height,
    frame: false,
    transparent: true,
    resizable: false,
    movable: false,
    minimizable: false,
    maximizable: false,
    fullscreenable: false,
    skipTaskbar: true,
    alwaysOnTop: true,
    focusable: false,
    hasShadow: false,
    enableLargerThanScreen: true,
    show: false,
    autoHideMenuBar: true,
    webPreferences: {
      preload: path.join(__dirname, '../preload/index.js'),
    },
  })
  win.setAlwaysOnTop(true, 'screen-saver')
  /* 不要用 { forward: true }：Electron 在 Windows 上会因此装一个低级鼠标钩子把移动事件
     转发给该窗渲染层，光标就会在自定义手型与默认箭头之间疯狂闪烁（electron#35414/#48035）。
     覆盖层是纯展示、pointer-events:none，根本不需要鼠标事件 → 只设 ignore。 */
  win.setIgnoreMouseEvents(true)
  try {
    win.setVisibleOnAllWorkspaces(true)
  } catch {
    /* 部分平台不支持，忽略 */
  }
  win.loadURL(pageUrl('/?desktop=1&cua=1'))
  guardWebContents(win.webContents)
  win.webContents.on('did-finish-load', () => {
    if (!win.isDestroyed()) win.webContents.send('ez:cua-state', cuaOverlayInfo)
  })
  win.on('closed', () => {
    cuaOverlay = null
  })
  return win
}

function syncCuaOverlay(info) {
  cuaOverlayInfo = info && info.active ? info : { active: false }
  if (process.platform !== 'win32') return // 仅 Windows 抢占输入，才需要提示
  if (!cuaOverlayInfo.active) {
    /* 退出接管时直接销毁覆盖窗（不是 hide）：窗口留着的话 ignore+forward 的鼠标钩子
       会长期存在，之后光标在正常窗口上移动会一直闪（见 createCuaOverlayWindow 注释）。 */
    if (cuaOverlay && !cuaOverlay.isDestroyed()) cuaOverlay.destroy()
    cuaOverlay = null
    return
  }
  if (!cuaOverlay || cuaOverlay.isDestroyed()) cuaOverlay = createCuaOverlayWindow()
  if (!cuaOverlay.isVisible()) cuaOverlay.showInactive()
  if (cuaOverlay && !cuaOverlay.isDestroyed()) cuaOverlay.webContents.send('ez:cua-state', cuaOverlayInfo)
}

function startCuaOverlayWatcher() {
  if (cuaPollTimer) return
  const poll = async () => {
    try {
      const res = await coreFetch('/api/cua/active')
      if (!res.ok) {
        syncCuaOverlay({ active: false })
        return
      }
      syncCuaOverlay(await res.json())
    } catch {
      syncCuaOverlay({ active: false })
    }
  }
  void poll()
  cuaPollTimer = setInterval(() => void poll(), 400)
}

/* createNoticeWindow 独立通知窗（铃铛球打开）：复用客户端通知面板，普通
   有边框窗口——不用 alwaysOnTop/opacity/focusable（那些在 Windows 上会让
   合成面白屏）。单例，已开则聚焦；位置摆在宠物窗左侧并夹进工作区。 */
function createNoticeWindow() {
  if (noticeWindow && !noticeWindow.isDestroyed()) {
    noticeWindow.show()
    noticeWindow.focus()
    return
  }
  const W = 360
  const H = 540
  let at = {}
  if (petWindow && !petWindow.isDestroyed()) {
    const p = petWindow.getBounds()
    const area = screen.getDisplayNearestPoint({ x: p.x, y: p.y }).workArea
    const x = Math.min(Math.max(p.x - W + 48, area.x), area.x + area.width - W)
    const y = Math.min(Math.max(p.y - H + 120, area.y), area.y + area.height - H)
    at = { x: Math.round(x), y: Math.round(y) }
  }
  const win = new BrowserWindow({
    width: W,
    height: H,
    title: 'ezharness · 通知',
    autoHideMenuBar: true,
    webPreferences: {
      preload: path.join(__dirname, '../preload/index.js'),
    },
    ...at,
  })
  win.loadURL(pageUrl('/?desktop=1&notice=1'))
  guardWebContents(win.webContents)
  win.on('closed', () => {
    noticeWindow = null
  })
  noticeWindow = win
}

/*
startNotifyWatcher 桌面通知：轮询 core 的未决人机请求（/api/notifications），
出现新的待处理请求时在屏幕右下角弹系统通知（Electron Notification）。
设置页开关：desktopNotify（总开关）/ notifySound（提示音，传 !sound 给 silent）。
点击通知唤回主窗口。只在桌面端生效；自测模式不跑。
*/
const notifiedKeys = new Set()
function notifyTitleBody(it) {
  let a = {}
  try { a = it.args ? JSON.parse(it.args) : {} } catch { /* 非法 JSON 忽略 */ }
  const tool = it.tool || ''
  switch (it.kind) {
    case 'approve':
      return { title: '工具审批请求', body: `${tool} 等待确认` }
    case 'ask':
      return { title: 'AI 想问你', body: a.question || tool }
    case 'plan':
      return { title: '任务计划待确认', body: a.goal || tool }
    case 'cua':
      return { title: a.action === 'active' ? '电脑接管待确认' : '电脑操作待确认', body: a.purpose || a.app || tool }
    case 'takeover':
      return { title: '接管请求', body: `${a.kind === 'browser' ? '浏览器页面' : '共享终端'} ${a.target || ''}`.trim() }
    case 'mcp_auth':
      return { title: 'MCP 需要授权', body: tool }
    case 'memory':
      return { title: '记忆待确认', body: tool }
    case 'info':
      return { title: '执行完成', body: a.detail || tool }
  }
  return { title: 'ezharness', body: tool }
}

function startNotifyWatcher() {
  if (notifyTimer) return
  /* 需要弹的通知：待处理交互请求 + 后台会话的执行完成（info）；
     完成通知只弹「没看到的」：主窗口聚焦且当前正看着该会话时不弹（由前端当已读消费） */
  const NOTIFIABLE = new Set(['approve', 'ask', 'plan', 'cua', 'takeover', 'mcp_auth', 'memory', 'info'])
  const poll = async () => {
    try {
      const [sres, nres] = await Promise.all([coreFetch('/api/settings'), coreFetch('/api/notifications')])
      if (!nres.ok) return
      const settings = sres.ok ? await sres.json() : {}
      const notifyOn = settings.desktopNotify !== false
      const soundOn = settings.notifySound !== false
      const groups = await nres.json()
      const alive = new Set()
      for (const g of groups || []) {
        for (const it of g.items || []) {
          if (!NOTIFIABLE.has(it.kind)) continue
          const key = `${g.rootId}:${it.callId || it.id || ''}:${it.kind}`
          alive.add(key)
          if (notifiedKeys.has(key)) continue
          /* 正在看的会话完成：不弹通知（不算已通知，留给前端聚焦/切换时消费） */
          if (it.kind === 'info' && g.rootId === activeRootId && mainWindow && !mainWindow.isDestroyed() && mainWindow.isFocused()) continue
          notifiedKeys.add(key)
          if (!notifyOn) continue
          const { title, body } = notifyTitleBody(it)
          try {
            const n = new Notification({ title, body, silent: !soundOn })
            n.on('click', () => {
              showMain()
              /* 执行完成通知：点通知直接切到那个会话（打开即消费掉完成通知） */
              if (it.kind === 'info' && mainWindow && !mainWindow.isDestroyed()) {
                mainWindow.webContents.send('ez:notice-jump', { rootId: g.rootId, forkId: it.forkId || '', id: it.callId || it.id || '', target: '' })
              }
            })
            n.show()
          } catch {
            /* 系统不支持通知时忽略 */
          }
        }
      }
      /* 已处理/消失的请求从已通知集合移除，避免集合无限增长 */
      for (const k of [...notifiedKeys]) if (!alive.has(k)) notifiedKeys.delete(k)
    } catch {
      /* core 不可达：下一轮重试 */
    }
  }
  void poll()
  notifyTimer = setInterval(() => void poll(), 3000)
}

/* createPinWindow 便签小窗（便签球打开）：轮询便签板的小列表，普通有边框
   窗口；单例，已开则聚焦。位置在宠物窗左侧，通知窗也开着时再往左让一格。 */
function createPinWindow() {
  if (pinWindow && !pinWindow.isDestroyed()) {
    pinWindow.show()
    pinWindow.focus()
    return
  }
  const W = 360
  const H = 460
  let at = {}
  if (petWindow && !petWindow.isDestroyed()) {
    const p = petWindow.getBounds()
    const area = screen.getDisplayNearestPoint({ x: p.x, y: p.y }).workArea
    let x = Math.min(Math.max(p.x - W + 48, area.x), area.x + area.width - W)
    if (noticeWindow && !noticeWindow.isDestroyed()) x = Math.max(area.x, x - W - 8)
    const y = Math.min(Math.max(p.y - H + 120, area.y), area.y + area.height - H)
    at = { x: Math.round(x), y: Math.round(y) }
  }
  const win = new BrowserWindow({
    width: W,
    height: H,
    title: 'ezharness · 便签',
    autoHideMenuBar: true,
    webPreferences: {
      preload: path.join(__dirname, '../preload/index.js'),
    },
    ...at,
  })
  win.loadURL(pageUrl('/?desktop=1&pins=1'))
  guardWebContents(win.webContents)
  win.on('closed', () => {
    pinWindow = null
  })
  pinWindow = win
}

/* handleCloseRequest 点 X：已配置托盘则直接隐藏；否则让前端弹确认框 */
async function handleCloseRequest() {
  const settings = await coreSettings()
  if (settings.closeToTray === true) {
    hideMainToTray()
    return { prompt: false }
  }
  /* 确认框是主窗内的页面 modal——主窗若被别的窗口（弹出窗/快应用/
     其他程序）压住，弹框就跟着"不在最上层"。弹之前先把主窗带前台；
     共享浏览器视图是 OS 层子视图（永远在页面 DOM 之上），一并临时
     藏起，否则浏览器内容会盖住确认框 */
  if (mainWindow && !mainWindow.isDestroyed()) showMain()
  overlayBrowser('confirm', true)
  overlayPreview('confirm', true)
  mainWindow.webContents.send('ez:close-prompt')
  return { prompt: true }
}

/* quitApp 退出桌面壳（最小化到托盘不退出）。 */
function quitApp() {
  quitting = true
  app.quit()
}

/* createTray 托盘：左键切换主窗口显隐，右键菜单显示/退出 */
function createTray() {
  const iconPath = app.isPackaged
    ? path.join(process.resourcesPath, 'icon.png')
    : path.resolve(__dirname, '../../../assets/icon.png')
  const icon = nativeImage.createFromPath(iconPath)
  /* macOS 菜单栏图标按 18pt 绘制，用原图（512）会撑满整条菜单栏 */
  tray = new Tray(process.platform === 'darwin' ? icon.resize({ width: 18, height: 18 }) : icon)
  tray.setToolTip('ezharness')
  tray.setContextMenu(Menu.buildFromTemplate([
    { label: '显示主窗口', click: () => showMain() },
    { type: 'separator' },
    { label: '退出', click: () => quitApp() },
  ]))
  tray.on('click', () => {
    if (mainWindow.isVisible()) hideMainToTray()
    else showMain()
  })
}

/* hideMainToTray 最小化到托盘：隐藏主窗；macOS 同时收起 Dock 图标
   （只留菜单栏托盘）。窗口仅最小化（黄色按钮）时 Dock 图标照常保留 */
function hideMainToTray() {
  if (!mainWindow || mainWindow.isDestroyed()) return
  mainWindow.hide()
  if (process.platform === 'darwin') app.dock?.hide()
}

function showMain() {
  if (!mainWindow) return
  if (process.platform === 'darwin') void app.dock?.show()
  mainWindow.show()
  mainWindow.focus()
}

/* 开机自启动：win/mac 有登录项 API（Linux 没有）。开发态注册的会是
   electron 本体而非应用，所以只在进程内记模拟状态——设置页能正常显示、
   调样式，打包版才真正写系统登录项。 */
let devAutoLaunch = false
function autoLaunchSupported() {
  return process.platform === 'win32' || process.platform === 'darwin'
}
function autoLaunchState() {
  const enabled = app.isPackaged ? app.getLoginItemSettings().openAtLogin : devAutoLaunch
  return { supported: autoLaunchSupported(), enabled: autoLaunchSupported() && enabled }
}

/*
win 登录项显式写当前 exe：2.0 之前桌面端叫 ezharness.exe，升级后这个文件名
变成 CLI（无参启动即 TUI），老登录项会拉起错程序。启动时按当前 exe 重写
已启用的项；另外扫一遍登录项清单，把指向 ezharness.exe 的旧项迁到桌面端
（旧项路径与当前 exe 不同时 getLoginItemSettings().openAtLogin 可能为 false，
只看开关会漏掉它）。
*/
function repairAutoLaunch() {
  if (!app.isPackaged || process.platform !== 'win32') return
  const settings = app.getLoginItemSettings()
  if (settings.openAtLogin) {
    app.setLoginItemSettings({ openAtLogin: true, path: process.execPath, args: [] })
    return
  }
  const stale = (settings.launchItems ?? []).find((it) => {
    const name = String(it.name || '').toLowerCase()
    const exe = path.basename(String(it.path || '')).toLowerCase()
    return it.scope === 'user' && exe === 'ezharness.exe' && name.includes('ezharness')
  })
  if (!stale) return
  app.setLoginItemSettings({ openAtLogin: false, name: stale.name, path: stale.path, args: stale.args })
  app.setLoginItemSettings({ openAtLogin: true, path: process.execPath, args: [] })
}

/* registerIpc 窗口控制与桌面能力 */
function registerIpc() {
  ipcMain.on('ez:minimize', () => mainWindow?.minimize())
  ipcMain.handle('ez:toggle-maximize', () => {
    if (!mainWindow) return false
    if (mainWindow.isMaximized()) mainWindow.unmaximize()
    else mainWindow.maximize()
    return mainWindow.isMaximized()
  })
  ipcMain.handle('ez:is-maximized', () => mainWindow?.isMaximized() ?? false)
  ipcMain.handle('ez:close-request', () => handleCloseRequest())
  ipcMain.on('ez:close-decision', (_e, tray, remember) => {
    overlayBrowser('confirm', false) /* 恢复被确认框临时藏起的浏览器视图 */
    overlayPreview('confirm', false)
    if (tray) {
      hideMainToTray()
      if (remember) void saveSetting({ closeToTray: true })
    } else {
      quitApp()
    }
  })
  /* 取消关闭：同样恢复浏览器视图（关闭确认框把它临时藏起了） */
  ipcMain.on('ez:close-cancel', () => {
    overlayBrowser('confirm', false)
    overlayPreview('confirm', false)
  })
  /* 顶栏下拉开合：浏览器视图由 browser 模块自己处理，这里同步预览视图 */
  ipcMain.on('ez-browser:overlay', (_e, reason, on) => overlayPreview(String(reason || ''), !!on))
  ipcMain.on('ez:open-url', (_e, url) => {
    if (typeof url === 'string' && /^https?:\/\//.test(url)) shell.openExternal(url)
  })
  /* 在系统文件管理器中定位本机文件（资源查看器的当前 tab） */
  ipcMain.on('ez:reveal', (_e, p) => {
    if (typeof p === 'string' && p) shell.showItemInFolder(p)
  })
  /* 原生目录选择对话框（资源页目录树的「选择目录」），取消返回 null */
  ipcMain.handle('ez:pick-dir', async () => {
    const win = BrowserWindow.getFocusedWindow() ?? mainWindow
    const r = await dialog.showOpenDialog(win, { properties: ['openDirectory'] })
    return r.canceled || r.filePaths.length === 0 ? null : r.filePaths[0]
  })
  /* 开机自启动：OS 登录项是唯一事实源（get 读实际状态渲染开关，set 写后
     回读实际结果——企业策略等写不进去时 UI 如实回落；不进 core 设置，避免
     双源不同步）。Linux 不支持，返回 supported:false 供设置页隐藏开关 */
  ipcMain.handle('ez:get-autolaunch', () => autoLaunchState())
  ipcMain.handle('ez:set-autolaunch', (_e, on) => {
    if (!autoLaunchSupported()) return autoLaunchState()
    if (app.isPackaged) {
      if (process.platform === 'win32') {
        app.setLoginItemSettings({ openAtLogin: !!on, path: process.execPath, args: [] })
      } else {
        app.setLoginItemSettings({ openAtLogin: !!on })
      }
    } else devAutoLaunch = !!on
    return autoLaunchState()
  })
  /* 打开文件夹：是目录就在资源管理器直接打开,返回是否已处理 */
  ipcMain.handle('ez:open-dir', async (_e, p) => {
    if (typeof p !== 'string' || !p) return false
    try {
      const st = await fs.promises.stat(p)
      if (!st.isDirectory()) return false
      await shell.openPath(p)
      return true
    } catch {
      return false
    }
  })
  /* 快应用子窗口：加载 core 同源页面，独立标题；右键可检查元素。
     页面本身免鉴权，其 /api/open/* 调用只带页面自己的 ez.config 令牌，
     不依赖登录 cookie。 */
  ipcMain.on('ez:open-app', (_e, url, title) => {
    if (typeof url !== 'string' || !url.startsWith('/')) return
    const win = new BrowserWindow({
      width: 1000,
      height: 700,
      title: title || 'ezharness',
      autoHideMenuBar: true,
    })
    attachInspectMenu(win.webContents)
    win.loadURL(pageBase() + url)
    guardWebContents(win.webContents)
  })
  /* 桌面宠物：点小按钮 → 显示主窗口 */
  ipcMain.on('ez:pet-open-main', () => showMain())
  /* 设置页保存成功后通知：只切显隐，不落盘（设置页已直连 core 持久化，
     双写会有竞态）。开=show（窗不在则建），关=hide（保位，不销毁） */
  ipcMain.on('ez:pet-set-enabled', (_e, on) => {
    if (on) {
      if (!petWindow || petWindow.isDestroyed()) petWindow = createPetWindow()
      else petWindow.show()
    } else if (petWindow && !petWindow.isDestroyed()) {
      petWindow.hide()
    }
  })
  /* 渲染层同步当前活动会话（切会话/启动时）：桌面通知跳过正在看的会话的完成通知 */
  ipcMain.on('ez:active-session', (_e, rootId) => {
    activeRootId = String(rootId || '')
  })
  /* 通知：铃铛球开独立通知窗；通知窗点条目 → 亮主窗 + 把跳转载荷转给主窗渲染层 */
  ipcMain.on('ez:notice-open', () => createNoticeWindow())
  ipcMain.on('ez:notice-jump', (_e, payload) => {
    showMain()
    mainWindow?.webContents.send('ez:notice-jump', payload)
  })
  /* 便签：便签球开小窗；小窗点条目 → 亮主窗 + 把卡片 id 转给便签页定位 */
  ipcMain.on('ez:pin-open', () => createPinWindow())
  ipcMain.on('ez:pin-jump', (_e, cardId) => {
    showMain()
    if (mainWindow && !mainWindow.isDestroyed()) {
      mainWindow.webContents.send('ez:pin-focus', typeof cardId === 'string' ? cardId : '')
    }
  })
  /* 宠物光标轮询：只把光标换算成窗口内坐标推给渲染层（穿透时渲染层收不到
     DOM 鼠标事件，只能主进程喂坐标）。悬浮/穿透由渲染层 elementFromPoint
     判定后回推 ez:pet-passthrough。 */
  if (!petHoverTimer) {
    petHoverTimer = setInterval(() => {
      const win = petWindow
      if (!win || win.isDestroyed()) return
      /* 隐藏期（悬浮球被关闭）停推坐标，show 后自动恢复 */
      if (!win.isVisible()) return
      const pt = screen.getCursorScreenPoint()
      // 拖拽中：移窗改由 ez:pet-dragmove 事件驱动（指针频率，平滑）；
      // 也不再推 pet-move（穿透已关，渲染层收得到真实鼠标事件，省 IPC）
      if (petDrag) return
      const b = win.getBounds()
      win.webContents.send('ez:pet-move', pt.x - b.x, pt.y - b.y)
    }, 60)
  }
  /* 宠物拖拽移动：渲染层 pointermove 上报屏幕坐标（指针采样频率），
     主进程即时 setPosition——比轮询移窗平滑得多。窗口开了
     enableLargerThanScreen（macOS 下才能贴到菜单栏），系统钳制随之失效，
     所以这里自己把可见头像限制在工作区内：球可以贴住菜单栏/屏幕边缘，
     但不会越过去（也不会被拖出屏幕丢球） */
  ipcMain.on('ez:pet-dragmove', (_e, x, y) => {
    const win = petWindow
    if (!win || win.isDestroyed() || !petDrag) return
    /* 渲染层坐标或拖拽锚点里混进 NaN 时，min/max 钳制拦不住（NaN 可穿透），
       进 setPosition 就是类型转换错——主进程未捕获异常会弹系统级错误框。
       锚点脏了按当前光标重锚一帧自愈，重锚还脏则丢弃本次移动 */
    if (!Number.isFinite(x) || !Number.isFinite(y)) return
    let nx = Math.round(x - petDrag.dx)
    let ny = Math.round(y - petDrag.dy)
    if (!Number.isFinite(nx) || !Number.isFinite(ny)) {
      const b = win.getBounds()
      const pt = screen.getCursorScreenPoint()
      petDrag = { dx: pt.x - b.x, dy: pt.y - b.y }
      nx = Math.round(pt.x - petDrag.dx)
      ny = Math.round(pt.y - petDrag.dy)
      if (!Number.isFinite(nx) || !Number.isFinite(ny)) return
    }
    const wa = screen.getDisplayNearestPoint({ x: Math.round(x), y: Math.round(y) }).workArea
    const minX = wa.x - PET_AVATAR_OFFSET
    const maxX = wa.x + wa.width - PET_AVATAR_OFFSET - PET_AVATAR
    const minY = wa.y - PET_AVATAR_OFFSET
    const maxY = wa.y + wa.height - PET_AVATAR_OFFSET - PET_AVATAR
    win.setPosition(
      Math.min(Math.max(nx, minX), maxX),
      Math.min(Math.max(ny, minY), maxY),
    )
  })
  /* 宠物 JS 拖拽：按下记光标与窗口左上角偏移
     （不用 app-region:drag——那会把右键变成系统窗口菜单） */
  /* 页面登录/登出同步会话令牌：存 session.json 供主进程（浏览器桥/coreFetch）用 */
  ipcMain.on('ez:auth-token', (_e, t) => saveSessionToken(typeof t === 'string' ? t : ''))
  /* core 进程启停（设置页；网页端没有这组 IPC，只能看状态） */
  ipcMain.handle('ez:core-stop', () => stopCore())
  ipcMain.handle('ez:core-start', () => startCore())
  ipcMain.handle('ez:core-restart', () => restartCore())

  ipcMain.on('ez:pet-drag', (_e, on) => {
    const win = petWindow
    if (!win || win.isDestroyed()) return
    if (!on) {
      petDrag = null
      return
    }
    const b = win.getBounds()
    const pt = screen.getCursorScreenPoint()
    petDrag = { dx: pt.x - b.x, dy: pt.y - b.y }
  })
  /* 宠物鼠标穿透：默认整窗穿透（透明区点击归下层应用）。
     不加 forward: true（Electron Windows 的转发鼠标钩子会让光标在箭头/手型间闪烁，
     electron#35414/#48035）；悬浮判定本来就用主进程 60ms 推的 ez:pet-move，
     不依赖转发的 DOM 鼠标事件 */
  ipcMain.on('ez:pet-passthrough', (_e, on) => {
    const win = petWindow
    if (win && !win.isDestroyed()) win.setIgnoreMouseEvents(!!on)
  })
  /* 抽屉工具弹出窗口：view → BrowserWindow。popoutState 是各工具最新
     的 pane 状态快照（file 弹出时由弹窗持续上报），关窗回流给主窗口。 */
  const popoutWindows = new Map()
  const popoutState = new Map()
  const POPOUT_VIEWS = ['term', 'file', 'browser']
  const POPOUT_TITLES = { term: 'ezharness · 终端', file: 'ezharness · 资源', browser: 'ezharness · 浏览器' }

  /* createPopoutWindow 建窗并加载单工具页面；x/y 给了就按落点摆。
     一律用普通窗口状态（不碰 opacity/focusable/alwaysOnTop/showInactive）：
     这些状态在 Windows 上会让窗口的合成面进入异常态，表现为内容区白屏——
     抽屉从不需要它们，所以抽屉从来没这个问题。 */
  function createPopoutWindow(view, x, y) {
    const at = Number.isFinite(x) && Number.isFinite(y) ? { x: Math.round(x), y: Math.round(y) } : {}
    const win = new BrowserWindow({
      width: 1100,
      height: 760,
      /* 最小窗口 = pane 最小内容 + 系统边框/标题栏余量 */
      minWidth: PANE_MIN_WIDTH + 40,
      minHeight: PANE_MIN_HEIGHT + 80,
      title: POPOUT_TITLES[view],
      autoHideMenuBar: true,
      fullscreenable: false, // 弹出窗里的浏览器页全屏只铺满视图框，不拉整窗（同主窗）
      webPreferences: {
        preload: path.join(__dirname, '../preload/index.js'),
      },
      ...at,
    })
    win.loadURL(pageUrl(`/?desktop=1&popout=${view}`))
    guardWebContents(win.webContents)
    return win
  }

  /* commitPopout 落定弹出窗口：入册 + 关窗回流抽屉（主窗口重开抽屉到
     该工具页并带回最新状态） */
  function commitPopout(view, win) {
    popoutWindows.set(view, win)
    win.on('closed', () => {
      popoutWindows.delete(view)
      const state = view === 'file' ? (popoutState.get(view) ?? null) : null
      popoutState.delete(view)
      if (mainWindow && !mainWindow.isDestroyed() && !quitting) {
        mainWindow.webContents.send('ez:popout-closed', view, state)
      }
    })
  }

  /* 拖拽脱离（tear-off）：拖拽期间不开任何窗口（渲染层只画一个跟随光标的
     幽灵卡片），松手在落点时**新建一个普通窗口**——窗口状态全程只有默认值，
     不存在"预览态 → 落定态"的切换。 */
  ipcMain.handle('ez:popout', (_e, view, stateJson, x, y) => {
    if (!POPOUT_VIEWS.includes(view)) return
    /* 已弹出：聚焦既有窗口（mini 图标/AI 拉开抽屉都走这里）。
       顺带请它重报一次 rect：视图归属只认上报，窗口若被重新显示过，
       重报即重新认领并按当前结构重绘（用户手点 mini 图标能恢复的正是这件事）。 */
    const existing = popoutWindows.get(view)
    if (existing && !existing.isDestroyed()) {
      existing.show()
      existing.focus()
      existing.webContents.send('ez-browser:refresh-rect')
      return
    }
    if (view === 'file' && typeof stateJson === 'string') popoutState.set(view, stateJson)
    commitPopout(view, createPopoutWindow(view, x, y))
  })
  ipcMain.handle('ez:popout-tools', () => [...popoutWindows.keys()])
  /* 浏览器页的独立窗口（浏览器视图全程归它，见 browser 模块 findOwner） */
  findBrowserPopout = () => {
    const w = popoutWindows.get('browser')
    return w && !w.isDestroyed() ? w : null
  }
  /* 弹出窗口启动时取初始状态；之后每次变化上报覆盖（关窗取最新回流） */
  ipcMain.handle('ez:popout-take-state', (_e, view) => popoutState.get(view) ?? null)
  ipcMain.on('ez:popout-state', (_e, view, json) => {
    if (typeof json === 'string') popoutState.set(view, json)
  })
  /* 主窗口 → 弹出窗口的外部定位转发（term:// / file:// 点击） */
  ipcMain.on('ez:popout-signal', (_e, view, name, value) => {
    const win = popoutWindows.get(view)
    if (!win || win.isDestroyed()) return
    win.show()
    win.focus()
    win.webContents.send('ez:popout-signal', name, value)
  })
}

/* 桌面壳单实例：第二个进程只负责唤醒已开的窗口。core 可以多客户端，但托盘、
   悬浮球和真实浏览器桥都绑在本进程，多开会互相抢窗口。 */
const hasLock = app.requestSingleInstanceLock()
if (!hasLock) {
  app.quit()
} else {
  app.on('second-instance', () => {
    if (mainWindow && !mainWindow.isDestroyed()) {
      if (mainWindow.isMinimized()) mainWindow.restore()
      showMain()
    }
  })
}

app.whenReady().then(async () => {
  if (!hasLock) return
  installAppMenu()
  migrateLegacyRoot()
  if (!testMode) repairAutoLaunch() // 内部已判 !app.isPackaged：开发态不碰登录项
  loadSessionToken()
  await ensureCore()
  startPreviewModule()
  registerIpc()
  createMainWindow()
  if (!testMode) createTray()
  startBrowserModule({
    /* 桥断开后每 3s 重连一次：地址跟随本机 server.json */
    getBase: () => apiBase(),
    getToken: () => sessionToken,
    getParentWindow: () => mainWindow,
    findBrowserOwner: () => findBrowserPopout(),
  })
  /* 悬浮球默认开：读 petEnabled !== false（coreSettings 失败返回 {} 时也开）。
     自测模式不建：它常驻置顶，会挡住测试壳自己的窗口 */
  if (!testMode) {
    const settings = await coreSettings()
    if (settings.petEnabled !== false) petWindow = createPetWindow()
    startCuaOverlayWatcher()
    startNotifyWatcher()
  }
}).catch((err) => {
  console.error('启动失败:', err)
  failStart(String(err?.message || err))
})

/* 托盘常驻：全部窗口关闭不退出（退出只走托盘菜单/关闭确认）。自测模式没有
   托盘，关了最后一个窗口就没法再唤出——直接退出 */
app.on('window-all-closed', () => {
  if (testMode) app.quit()
})

/* macOS 点 Dock 图标恢复主窗（窗口是 hide 不是销毁，showMain 即可） */
app.on('activate', () => {
  if (mainWindow && !mainWindow.isDestroyed()) showMain()
})

/* core 是常驻服务：桌面退出不碰它（stop 走 ezharness stop 或设置页进程控制）。 */
app.on('before-quit', () => {
  quitting = true
})
