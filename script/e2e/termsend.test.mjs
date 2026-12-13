/*
 * termsend.test.mjs —— 共享终端 send 的端到端（假模型驱动真实 agent 轮）
 *
 * 验证：
 *   1. 一轮里 send 一条短命令，一次拿到命令输出（send 就是打字）
 *   2. 输出里有命令回显与结果，且不含任何包装痕迹（旧实现会注入哨兵）
 *   3. 轮结束后该会话锁定的终端被释放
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

const created = await api('POST', '/api/terminal/create', { name: 'e2e-send', cols: 120, rows: 30 })
const termId = created.body.id
ok(!!termId, `终端已创建 ${termId}`)

await fs.writeFile(
  '/Users/xuanlv/codeProject/ezharness/script/e2e/scripts/term-run.json',
  JSON.stringify({
    calls: [{ name: 'term_action', args: { action: 'send', tabId: termId, command: 'echo E2E_SEND_DONE' } }],
    final: '自测：send 完成',
  }),
)

const newTopic = await api('POST', '/api/branches/new', {})
const sessionId = newTopic.body?.id
ok(!!sessionId, `新会话 ${sessionId}`)
await api('POST', `/api/sessions/${sessionId}/prefs`, { approveMode: 'off' })

const sent = await api('POST', `/api/sessions/${sessionId}/messages`, { text: '在共享终端跑个短命令' })
ok(sent.status === 200, `消息已发送（${sent.status}）`)

await p.wait(`fetch('/api/status').then((r) => r.json()).then((s) => s.busy === true)`, { timeout: 10000 })
await p.wait(`fetch('/api/status').then((r) => r.json()).then((s) => s.busy === false)`, { timeout: 40000 })
ok(true, '轮已结束')

/* 从调用链读工具结果 */
const trace = await api('GET', `/api/topics/${sessionId}/trace`)
const spans = (trace.body?.spans || trace.body || []).filter((s) => s.kind === 'tool')
const sendSpan = spans.find((s) => /term_action/.test(s.name))
ok(!!sendSpan, '调用链里有 term_action')
const out = sendSpan?.attrs?.content || ''
ok(/E2E_SEND_DONE/.test(out), `输出包含命令结果（${out.slice(0, 120)}）`)
ok(!/7777|__ez|printf|\$SHELL/.test(out), '输出不含包装与哨兵')
ok(!/"exitCode"/.test(out), '不再返回退出码（要看就 send "echo $?"）')

/* 轮结束后终端已释放 */
const list = await api('GET', '/api/terminal/list')
const me = (list.body || []).find((x) => x.id === termId)
ok(me && !me.owner && !me.aiBusy, `轮结束后终端已释放（owner=${me?.owner} busy=${me?.aiBusy}）`)

await api('POST', '/api/terminal/close', { id: termId })
p.close()
console.log('termsend: PASS')
