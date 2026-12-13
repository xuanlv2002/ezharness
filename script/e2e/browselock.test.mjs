/*
 * browselock.test.mjs —— 浏览器持有：状态链 + 页面浮条 + 输入锁
 *
 * 1. AI 持有期间 holder=ai，页面里长出了「AI 操作中 · 输入已锁定」浮条
 * 2. 页面里派发 click：锁定时被拦（页面自己的按钮不响应），点浮条的「接管」能生效
 * 3. 轮结束 → 无主、浮条消失
 * 4. 接管 → 浮条变「人工接管中」，页面输入可用；点「释放」→ 回无主
 *
 * 持有窗口的制造：让 AI 在页面里 eval 一段 4 秒 sleep，轮一直 busy。
 * 浮条与输入锁都在页面 DOM 层（preload），自测可直接读到/派发事件。
 */
import http from 'node:http'
import fs from 'node:fs/promises'
import { connect, ok } from './cdp.mjs'

const port = Number(process.env.EZ_SELFTEST_CDP || 9333)
const b = await connect(port)
const p = await b.page((t) => t.url.includes('127.0.0.1:5'))
if (!p) throw new Error('主窗口页面未就绪')

const PAGE = `<!doctype html><meta charset="utf-8"><body style="margin:0">
<button id="b" style="width:300px;height:120px">click</button>
<script>window.__clicks = 0; document.getElementById('b').onclick = () => { window.__clicks++ }</script></body>`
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
  await fs.writeFile(scriptPath, JSON.stringify({ calls, final: '自测：浏览器持有' }))
  const t = await p.eval(`fetch('/api/branches/new', { method: 'POST' }).then((r) => r.json())`)
  await p.eval(
    `fetch('/api/sessions/${t.id}/prefs', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ approveMode: 'off' }) })`,
  )
  await p.eval(
    `fetch('/api/sessions/${t.id}/messages', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: ${JSON.stringify(JSON.stringify({ text }))} })`,
  )
}

/* 1. AI 建标签并 eval 4 秒 sleep：持有窗口足够长 */
await runTurn(
  [
    { name: 'browser_tab', args: { action: 'open', name: 'e2e-lock', url: pageURL } },
    { name: 'browser_action', args: { action: 'eval', tabId: '$json:id', js: 'await new Promise(r => setTimeout(r, 4000)); 1' } },
  ],
  '打开自测页面并停一下',
)

let tabId = ''
for (let i = 0; i < 120; i++) {
  const t = (await tabs()).find((x) => x.url === pageURL)
  if (t && t.holder?.kind === 'ai') {
    tabId = t.id
    break
  }
  await new Promise((r) => setTimeout(r, 100))
}
ok(!!tabId, `AI 持有期间 holder=ai ${tabId}`)

/* 连到页面本体（独立 target） */
const b2 = await connect(port)
const page = await b2.page((t) => t.url === pageURL)

/* 浮条存在且文案正确 */
const barText = await page.eval(`(() => {
  const el = [...document.documentElement.children].find(n => n.textContent.includes('AI 操作中'))
  return el ? { display: el.style.display, text: el.textContent } : null
})()`)
ok(!!barText && barText.display !== 'none', `页面浮条已显示 ${JSON.stringify(barText)}`)
ok(barText.text.includes('输入已锁定') && barText.text.includes('接管'), '浮条文案：AI 操作中 · 输入已锁定 + 接管')

/* 2. AI 持有时 AI 自己的 eval 点击必须能用（isTrusted=false 放行） */
await page.eval(`document.getElementById('b').click()`)
await new Promise((r) => setTimeout(r, 300))
ok((await page.eval('window.__clicks')) === 1, 'AI 持有时 AI 的 eval 点击仍然可用', )

/* 真实用户输入（isTrusted=true）才被拦：用 CDP 派发的输入带 isTrusted，
   但自测壳里视图未上屏时 CDP 输入到不了页面，所以这条只能实机验证 */

/* 3. 点浮条的「接管」：立刻拿回控制权 */
await page.eval(`(() => {
  const bar = [...document.documentElement.children].find(n => n.textContent.includes('AI 操作中'))
  bar.querySelector('button').click()
})()`)
await new Promise((r) => setTimeout(r, 400))
ok((await tabOf(tabId))?.holder?.kind === 'user', '点浮条「接管」后 holder=user')

const barText2 = await page.eval(`(() => {
  const el = [...document.documentElement.children].find(n => n.textContent.includes('人工接管中'))
  return el ? { display: el.style.display, text: el.textContent } : null
})()`)
ok(!!barText2 && barText2.text.includes('释放'), `浮条转为「人工接管中 + 释放」${JSON.stringify(barText2)}`)

/* 接管后页面输入可用 */
await page.eval(`document.getElementById('b').click()`)
await new Promise((r) => setTimeout(r, 300))
ok((await page.eval('window.__clicks')) === 2, '接管后页面按钮可点')

/* 4. 点浮条「释放」→ 回无主、浮条消失 */
await page.eval(`(() => {
  const bar = [...document.documentElement.children].find(n => n.textContent.includes('人工接管中'))
  bar.querySelector('button').click()
})()`)
await new Promise((r) => setTimeout(r, 400))
ok(!(await tabOf(tabId))?.holder, '点浮条「释放」后回到无主')

/* 等轮收尾（eval 还在跑），再关标签 */
await p.wait(`fetch('/api/status').then((r) => r.json()).then((s) => s.busy === false)`, { timeout: 30000 })
await p.eval(`window.ez.browser.close(${JSON.stringify(tabId)})`)
srv.close()
p.close()
console.log('browselock: PASS')
