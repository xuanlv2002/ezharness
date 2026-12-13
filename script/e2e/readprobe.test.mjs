/*
 * readprobe.mjs —— browser_action read 各 mode 的真机探针（selftest --keep 实例上跑）
 *
 * 评测里 B3/B4/B5 的 read 全线报 "Cannot read properties of undefined (reading 'result')"，
 * 但 selftest 的 browseopen 只测 open 不测 read，所以漏了。这里逐 mode 打一遍。
 */
import fs from 'node:fs/promises'
import { connect, ok } from './cdp.mjs'

const port = Number(process.env.EZ_SELFTEST_CDP || 9333)
const b = await connect(port)
const p = await b.page((t) => t.url.includes('127.0.0.1:5'))

const api = (method, path, body) =>
  p.eval(
    `fetch(${JSON.stringify(path)}, { method: ${JSON.stringify(method)}, headers: { 'Content-Type': 'application/json' }, body: ${body ? JSON.stringify(JSON.stringify(body)) : 'undefined'} }).then(async (r) => ({ status: r.status, body: await r.json().catch(() => null) }))`,
  )

/* 先用 OpenAPI 式的假模型轮把标签开好：直接走桥更省——这里借 agent 轮，因为
   read 必须经过 admit/owner 链路才与真实调用一致。 */
const PAGE = '<!doctype html><meta charset="utf-8"><title>readprobe</title><body><h1 id="t">标题文字</h1><p class="c">正文内容 <a href="/x">链接A</a></p><div>第二段</div></body>'
const srv = (await import('node:http')).createServer((_q, res) => {
  res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' })
  res.end(PAGE)
})
await new Promise((r) => srv.listen(0, '127.0.0.1', r))
const pageURL = `http://127.0.0.1:${srv.address().port}/`

const calls = [
  { name: 'browser_tab', args: { action: 'open', name: 'rp', url: pageURL, timeoutMs: 30000 } },
  { name: 'browser_action', args: { action: 'read', tabId: '__TAB__', mode: 'text' } },
  { name: 'browser_action', args: { action: 'read', tabId: '__TAB__', mode: 'elements', chars: 600 } },
  { name: 'browser_action', args: { action: 'read', tabId: '__TAB__', mode: 'html', chars: 300 } },
  { name: 'browser_action', args: { action: 'read', tabId: '__TAB__', mode: 'text', selector: 'p.c' } },
  { name: 'browser_action', args: { action: 'read', tabId: '__TAB__', mode: 'links' } },
]

const topic = await api('POST', '/api/branches/new', {})
const sessionId = topic.body.id
await api('POST', `/api/sessions/${sessionId}/prefs`, { approveMode: 'off' })

await fs.writeFile(
  '/Users/xuanlv/codeProject/ezharness/script/e2e/scripts/term-run.json',
  JSON.stringify({
    /* 第一轮只开标签，拿到 id；后面几轮逐个 read */
    calls: [calls[0]],
    final: 'probe',
  }),
)
await api('POST', `/api/sessions/${sessionId}/messages`, { text: 'open' })
await p.wait(`fetch('/api/status').then((r) => r.json()).then((s) => s.busy === false)`, { timeout: 30000 })

const tabs = await p.eval(`window.ez.browser.list().then((s) => JSON.parse(s))`)
const tab = tabs.find((t) => t.url.startsWith(pageURL)) || tabs[0]
ok(!!tab?.id, `标签 ${tab?.id}`)

const results = []
for (const c of calls.slice(1)) {
  const args = { ...c.args, tabId: tab.id }
  const sid = (await api('POST', '/api/branches/new', {})).body.id
  await api('POST', `/api/sessions/${sid}/prefs`, { approveMode: 'off' })
  await fs.writeFile(
    '/Users/xuanlv/codeProject/ezharness/script/e2e/scripts/term-run.json',
    JSON.stringify({ calls: [{ name: c.name, args }], final: 'probe' }),
  )
  await api('POST', `/api/sessions/${sid}/messages`, { text: 'go' })
  await p.wait(`fetch('/api/status').then((r) => r.json()).then((s) => s.busy === false)`, { timeout: 30000 })
  const trace = await api('GET', `/api/topics/${sid}/trace`)
  const spans = (trace.body?.spans || trace.body || []).filter((s) => s.kind === 'tool')
  const span = spans.find((s) => /browser_action/.test(s.name))
  const out = span ? JSON.stringify(span.attrs || {}).slice(0, 400) : '(无 span)'
  results.push({ mode: args.mode || '-', sel: args.selector || '', out })
}

for (const r of results) {
  console.log(`\n=== read mode=${r.mode}${r.sel ? ` selector=${r.sel}` : ''}`)
  console.log(String(r.out).slice(0, 320))
}
const broken = results.filter((r) => /Cannot read properties|undefined \(reading/.test(String(r.out)))
ok(broken.length === 0, `read 各 mode 不应报 undefined.result（${broken.length} 个坏）`)

await p.eval(`window.ez.browser.close(${JSON.stringify(tab.id)})`)
srv.close()
p.close()
console.log('\nreadprobe: PASS')
