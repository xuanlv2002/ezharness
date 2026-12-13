/*
 * cdp.mjs —— 极简 CDP 客户端（Node ≥22 内置 WebSocket，零依赖）。
 * 驱动 ezharness 桌面壳（EZHARNESS_TEST=1 + EZHARNESS_CDP_PORT）或任何
 * 开了远程调试端口的 Chromium，供自测脚本取元素/点击/截图/断言。
 *
 *   import { connect } from './cdp.mjs'
 *   const b = await connect(9333)
 *   const p = await b.page()                    // 主窗口页面
 *   await p.eval("document.title")
 *   await p.click('button.bell')
 *   await p.shot('/tmp/x.png')
 *   await p.wait(() => document.querySelectorAll('.notice').length > 0)
 *   b.close()
 */
import fs from 'node:fs'

export async function connect(port) {
  const base = `http://127.0.0.1:${port}`
  let targets
  for (let i = 0; i < 60; i++) {
    try {
      targets = await (await fetch(`${base}/json`)).json()
      if (targets.length) break
    } catch {
      /* 端口未就绪 */
    }
    await new Promise((r) => setTimeout(r, 500))
  }
  if (!targets?.length) throw new Error(`CDP ${base} 不可用`)

  const pages = () => targets.filter((t) => t.type === 'page')

  async function open(target) {
    const ws = new WebSocket(target.webSocketDebuggerUrl)
    await new Promise((res, rej) => {
      ws.onopen = res
      ws.onerror = () => rej(new Error('CDP 连接失败'))
    })
    let id = 0
    const pending = new Map()
    const listeners = new Map()
    ws.onmessage = (ev) => {
      const m = JSON.parse(String(ev.data))
      if (m.id && pending.has(m.id)) {
        const { res, rej } = pending.get(m.id)
        pending.delete(m.id)
        m.error ? rej(new Error(m.error.message)) : res(m.result)
      } else if (m.method && listeners.has(m.method)) {
        for (const cb of listeners.get(m.method)) cb(m.params)
      }
    }
    const send = (method, params = {}) =>
      new Promise((res, rej) => {
        const i = ++id
        pending.set(i, { res, rej })
        ws.send(JSON.stringify({ id: i, method, params }))
      })
    await send('Page.enable')
    await send('Runtime.enable')

    const page = {
      send,
      target,
      on(method, cb) {
        if (!listeners.has(method)) listeners.set(method, new Set())
        listeners.get(method).add(cb)
        return () => listeners.get(method)?.delete(cb)
      },
      /* eval：表达式求值，返回 JSON 值；异常原样抛出 */
      async eval(expression) {
        const r = await send('Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true })
        if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description || r.exceptionDetails.text)
        return r.result?.value
      },
      /* click：按 CSS 选择器点中心（走真实鼠标事件，不用物理屏幕坐标） */
      async click(selector) {
        const box = await page.eval(`(() => {
          const el = document.querySelector(${JSON.stringify(selector)})
          if (!el) return null
          el.scrollIntoView({ block: 'center' })
          const r = el.getBoundingClientRect()
          return { x: r.left + r.width / 2, y: r.top + r.height / 2 }
        })()`)
        if (!box) throw new Error(`元素不存在: ${selector}`)
        await send('Input.dispatchMouseEvent', { type: 'mouseMoved', x: box.x, y: box.y })
        await send('Input.dispatchMouseEvent', { type: 'mousePressed', x: box.x, y: box.y, button: 'left', clickCount: 1 })
        await send('Input.dispatchMouseEvent', { type: 'mouseReleased', x: box.x, y: box.y, button: 'left', clickCount: 1 })
      },
      /* type：往当前聚焦元素键入文本（逐字符真实按键事件） */
      async type(text) {
        await send('Input.insertText', { text })
      },
      async key(key, modifiers = 0) {
        await send('Input.dispatchKeyEvent', { type: 'keyDown', key, modifiers, windowsVirtualKeyCode: key.length === 1 ? key.toUpperCase().charCodeAt(0) : 0 })
        await send('Input.dispatchKeyEvent', { type: 'keyUp', key, modifiers, windowsVirtualKeyCode: key.length === 1 ? key.toUpperCase().charCodeAt(0) : 0 })
      },
      /* shot：当前视口截图落盘 */
      async shot(file) {
        const r = await send('Page.captureScreenshot', { format: 'png' })
        fs.writeFileSync(file, Buffer.from(r.data, 'base64'))
        return file
      },
      /* wait：轮询页面断言，直到为真或超时 */
      async wait(expression, { timeout = 8000, interval = 100 } = {}) {
        const end = Date.now() + timeout
        let lastErr
        while (Date.now() < end) {
          try {
            if (await page.eval(expression)) return true
          } catch (e) {
            lastErr = e
          }
          await new Promise((r) => setTimeout(r, interval))
        }
        throw new Error(`等待超时: ${expression}${lastErr ? `（${lastErr.message}）` : ''}`)
      },
      /* navigate：页面内跳转（壳内是 hash/路由） */
      async goto(url) {
        await send('Page.navigate', { url })
      },
      close: () => ws.close(),
    }
    return page
  }

  return {
    targets,
    async page(matcher) {
      const list = pages()
      const t = matcher ? list.find((p) => matcher(p)) : list[0]
      if (!t) throw new Error(`找不到页面: ${matcher ? matcher.toString() : '任意'}（现有 ${list.map((p) => p.url).join(', ')}）`)
      return open(t)
    },
    async newPage(url) {
      const r = await fetch(`${base}/json/new?${encodeURIComponent(url)}`, { method: 'PUT' })
      return open(await r.json())
    },
    close() {
      /* 各页面自行 close；此处仅占位保持接口对称 */
    },
  }
}

/* assert 工具：条件不成立抛错并打印现场 */
export function ok(cond, message) {
  if (!cond) throw new Error(`断言失败: ${message}`)
  console.log(`  ✓ ${message}`)
}
