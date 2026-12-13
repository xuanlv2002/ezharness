/*
 * browseopen.test.mjs —— 浏览器打开页面的超时余量
 *
 * 复现过的 bug：core 等待桥回执的上限与 desktop 内部等页面加载的上限**相同**。
 * desktop 在等满上限那一刻才发回执，core 同时判定超时——页面明明加载完了，
 * 模型却拿到「浏览器操作超时」。
 *
 * 验证：AI 以 timeoutMs=3000 打开一个 2.5 秒才响应的页面，必须成功（无超时）。
 */
import http from 'node:http'
import fs from 'node:fs/promises'
import path from 'node:path'
import { connect, ok } from './cdp.mjs'

const port = Number(process.env.EZ_SELFTEST_CDP || 9333)
const dataDir = process.env.EZ_SELFTEST_DATA
const b = await connect(port)
const p = await b.page((t) => t.url.includes('127.0.0.1:5'))

const PAGE = '<!doctype html><meta charset="utf-8"><title>slow page</title><body>ok</body>'
const srv = http.createServer((_q, res) => {
  setTimeout(() => {
    res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' })
    res.end(PAGE)
  }, 2500)
})
await new Promise((r) => srv.listen(0, '127.0.0.1', r))
const pageURL = `http://127.0.0.1:${srv.address().port}/`

await fs.writeFile(
  '/Users/xuanlv/codeProject/ezharness/script/e2e/scripts/term-run.json',
  JSON.stringify({ calls: [{ name: 'browser_tab', args: { action: 'open', name: 'e2e-open', url: pageURL, timeoutMs: 3000 } }], final: '自测：打开页面超时余量' }),
)

const api = (method, path, body) =>
  p.eval(
    `fetch(${JSON.stringify(path)}, { method: ${JSON.stringify(method)}, headers: { 'Content-Type': 'application/json' }, body: ${body ? JSON.stringify(JSON.stringify(body)) : 'undefined'} }).then(async (r) => ({ status: r.status, body: await r.json().catch(() => null) }))`,
  )

const topic = await api('POST', '/api/branches/new', {})
const sessionId = topic.body.id
await api('POST', `/api/sessions/${sessionId}/prefs`, { approveMode: 'off' })
await api('POST', `/api/sessions/${sessionId}/messages`, { text: '打开这个页面' })
await p.wait(`fetch('/api/status').then((r) => r.json()).then((s) => s.busy === false)`, { timeout: 30000 })

/* 从会话 trace 里取工具结果原文 */
const tracePath = path.join(dataDir, 'sessions', sessionId, 'trace.jsonl')
const lines = (await fs.readFile(tracePath, 'utf8')).split('\n').filter(Boolean)
let toolResult = ''
for (const line of lines) {
  try {
    const o = JSON.parse(line)
    if (o.kind === 'message' && o.message?.role === 'tool') toolResult = String(o.message.content || '')
  } catch {
    /* 非 JSON 行忽略 */
  }
}
ok(!!toolResult, `拿到工具结果 ${toolResult.slice(0, 80)}`)
ok(!toolResult.includes('超时'), '打开页面没有误报超时')
ok(toolResult.includes('"id"'), '返回了标签 id')

/* 收尾：关标签 */
const tabs = await p.eval(`window.ez.browser.list().then((s) => JSON.parse(s))`)
for (const t of tabs) {
  if (t.url === pageURL) await p.eval(`window.ez.browser.close(${JSON.stringify(t.id)})`)
}
srv.close()
p.close()
console.log('browseopen: PASS')
