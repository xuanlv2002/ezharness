/*
 * termlock.test.mjs —— 终端持有锁（与浏览器 holder 同款语义）
 *
 * 锁不是"一次调用闪一下"，而是一轮 loop 的边界：
 *   1. 新建的终端清单里就带 aiBusy/takenOver（WS/前端据此锁输入、亮接管钮）
 *   2. AI 这一轮锁定后，一次调用结束锁仍在（aiBusy 保持 true、owner 有值）
 *   3. 轮结束（release-owner）后回到无主
 *   4. 用户接管 → takenOver=true 且不算 AI 操作；交还 → 都回到 false
 */
import { connect, ok } from './cdp.mjs'
import fs from 'node:fs/promises'

const port = Number(process.env.EZ_SELFTEST_CDP || 9333)
const b = await connect(port)
const p = await b.page((t) => t.url.includes('127.0.0.1'))

const api = (method, path, body) =>
  p.eval(`fetch(${JSON.stringify(path)}, { method: ${JSON.stringify(method)}, headers: { 'Content-Type': 'application/json' }, body: ${body ? JSON.stringify(JSON.stringify(body)) : 'undefined'} }).then(async (r) => ({ status: r.status, body: await r.json().catch(() => null) }))`)

const termOf = async (id) => (await api('GET', '/api/terminal/list')).body.find((t) => t.id === id)

const created = await api('POST', '/api/terminal/create', { name: 'e2e-lock', desc: '自测持有锁', cols: 120, rows: 30 })
const termId = created.body.id
ok(!!termId, `终端已创建 ${termId}`)

/* 1. 字段必须下发：缺了它前端永远锁不住（曾经的真 bug） */
const idle = await termOf(termId)
ok(idle && idle.aiBusy === false && idle.takenOver === false, `无主时清单带锁字段 ${JSON.stringify({ aiBusy: idle?.aiBusy, takenOver: idle?.takenOver })}`)

/* 2. 假模型驱动一轮：run 一个 3 秒任务，期间查清单 */
await fs.writeFile(
  new URL('./scripts/term-run.json', import.meta.url),
  JSON.stringify({
    calls: [{ name: 'term_action', args: { action: 'run', tabId: termId, command: 'sleep 3; echo LOCK_DONE' } }],
    final: '自测：持有锁',
  }),
)

const topic = await api('POST', '/api/branches/new', {})
const sessionId = topic.body?.id
ok(!!sessionId, `新会话 ${sessionId}`)
await api('POST', `/api/sessions/${sessionId}/prefs`, { approveMode: 'off' })
await api('POST', `/api/sessions/${sessionId}/messages`, { text: '跑一个自测任务' })

await p.wait(`fetch('/api/status').then((r) => r.json()).then((s) => s.busy === true)`, { timeout: 10000 })

/* run 在途：AI 持有 */
let held = null
for (let i = 0; i < 40; i++) {
  held = await termOf(termId)
  if (held?.aiBusy) break
  await new Promise((r) => setTimeout(r, 250))
}
ok(!!held?.aiBusy, `run 在途时 AI 持有 aiBusy=${held?.aiBusy}`)

/* 3. 等这一轮结束（任务 3 秒 + 收尾） */
await p.wait(`fetch('/api/status').then((r) => r.json()).then((s) => s.busy === false)`, { timeout: 20000 })
/* 轮结束先释放持有；但它起的 run 还在跑时仍算锁（人在此敲字会插进在途命令） */
let running = await termOf(termId)
ok(running?.aiBusy === true, `任务未跑完时仍锁 aiBusy=${running?.aiBusy}`)
await p.wait(
  `fetch('/api/terminal/list').then((r) => r.json()).then((l) => l.every((t) => !t.aiBusy))`,
  { timeout: 15000 },
)
const free = await termOf(termId)
ok(free && free.aiBusy === false && !free.owner, `任务结束后释放 ${JSON.stringify({ aiBusy: free?.aiBusy, owner: free?.owner })}`)

/* 4. 接管 / 交还 */
await api('POST', '/api/terminal/takeover', { id: termId })
const taken = await termOf(termId)
ok(!!taken?.takenOver && taken?.aiBusy === false, `接管后 takenOver=${taken?.takenOver} aiBusy=${taken?.aiBusy}`)

await api('POST', '/api/terminal/release', { id: termId })
const back = await termOf(termId)
ok(back && !back.takenOver && !back.aiBusy, '交还后回到无主')

await api('POST', '/api/terminal/close', { id: termId })
p.close()
console.log('termlock: PASS')
