/*
 * browselock.test.mjs —— AI 持有期间页面被锁：holder=ai + 输入锁 + 交接
 *
 * 自测壳里浏览器抽屉没打开，WebContentsView 没挂上窗口，CDP 派发的真实鼠标
 * 事件到不了页面（实测 pointerdown 计数恒为 0），所以这里验证的是锁的**状态链**：
 *   1. AI 持有一段时间内标签 holder=ai（admit 生效）
 *   2. 轮结束 → holder 释放（release-owner）
 *   3. 接管 → holder=user；交还 → 无主；AI 再调用又能锁上
 *
 * 持有窗口的制造方法：让 AI eval 一段页面内 sleep（4 秒），期间轮一直 busy。
 */
import http from 'node:http'
import fs from 'node:fs/promises'
import { connect, ok } from './cdp.mjs'

const port = Number(process.env.EZ_SELFTEST_CDP || 9333)
const b = await connect(port)
const p = await b.page((t) => t.url.includes('127.0.0.1:5'))

const PAGE = '<!doctype html><meta charset="utf-8"><body style="margin:0"><div style="height:300px;background:#eef">page</div></body>'
const srv = http.createServer((_q, res) => {
  res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' })
  res.end(PAGE)
})
await new Promise((r) => srv.listen(0, '127.0.0.1', r))
const pageURL = `http://127.0.0.1:${srv.address().port}/`

const tabs = () => p.eval(`window.ez.browser.list().then((s) => JSON.parse(s))`)
const tabOf = async (id) => (await tabs()).find((t) => t.id === id)

const scriptPath = '/Users/xuanlv/codeProject/ezharness/script/e2e/scripts/term-run.json'
const runTurn = async (calls, text) => {
  await fs.writeFile(scriptPath, JSON.stringify({ calls, final: '自测：浏览器持有锁' }))
  const t = await p.eval(`fetch('/api/branches/new', { method: 'POST' }).then((r) => r.json())`)
  await p.eval(
    `fetch('/api/sessions/${t.id}/prefs', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ approveMode: 'off' }) })`,
  )
  await p.eval(
    `fetch('/api/sessions/${t.id}/messages', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: ${JSON.stringify(JSON.stringify({ text }))} })`,
  )
}

/* 1. AI 建标签并 eval 一段 4 秒的页面内 sleep：持有窗口足够长 */
await runTurn(
  [
    { name: 'browser_tab', args: { action: 'open', name: 'e2e-lock', url: pageURL } },
    { name: 'browser_action', args: { action: 'eval', tabId: '$json:id', js: 'await new Promise(r => setTimeout(r, 4000)); 1' } },
  ],
  '打开自测页面并停一下',
)

let tabId = ''
let held = false
for (let i = 0; i < 100; i++) {
  const t = (await tabs()).find((x) => x.url === pageURL)
  if (t && t.holder?.kind === 'ai') {
    tabId = t.id
    held = true
    break
  }
  await new Promise((r) => setTimeout(r, 100))
}
ok(held, `AI 持有期间 holder=ai ${tabId}`)

/* 2. 轮结束 → 释放 */
await p.wait(`fetch('/api/status').then((r) => r.json()).then((s) => s.busy === false)`, { timeout: 30000 })
ok(!(await tabOf(tabId))?.holder, '轮结束后 holder 释放（无主）')

/* 3. 接管 / 交还 */
await p.eval(`window.ez.browser.takeOver(${JSON.stringify(tabId)})`)
await new Promise((r) => setTimeout(r, 300))
ok((await tabOf(tabId))?.holder?.kind === 'user', '接管后 holder=user')

await p.eval(`window.ez.browser.releaseTab(${JSON.stringify(tabId)})`)
await new Promise((r) => setTimeout(r, 300))
ok(!(await tabOf(tabId))?.holder, '交还后回到无主')

/* 4. AI 再调用一次：又能锁上（不是一次性的） */
await runTurn(
  [{ name: 'browser_action', args: { action: 'eval', tabId, js: 'await new Promise(r => setTimeout(r, 3000)); 2' } }],
  '再停一下',
)
let again = false
for (let i = 0; i < 80; i++) {
  if ((await tabOf(tabId))?.holder?.kind === 'ai') {
    again = true
    break
  }
  await new Promise((r) => setTimeout(r, 100))
}
ok(again, '交还后 AI 能再次锁定同一页面')
await p.wait(`fetch('/api/status').then((r) => r.json()).then((s) => s.busy === false)`, { timeout: 30000 })

await p.eval(`window.ez.browser.close(${JSON.stringify(tabId)})`)
srv.close()
p.close()
console.log('browselock: PASS')
