/*
 * termlock.test.mjs —— 终端持有锁（与浏览器 holder 同款语义）
 *
 * 锁不是"一次调用闪一下"，而是一轮 loop 的边界：
 *   1. 新建的终端清单里就带 aiBusy/takenOver（WS/前端据此锁输入、亮接管钮）
 *   2. AI 这一轮锁定后，一次调用结束锁仍在（aiBusy 保持 true、owner 有值）
 *   3. 轮结束（release-owner）就释放，后台 run 没跑完也不算锁
 *   4. 用户接管 → takenOver=true 且不算 AI 操作；释放 → 都回到 false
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

/* 2. 假模型驱动一轮：run 一条 20 秒的长命令 + result 等 6 秒。
   这一轮里终端被 AI 持有；轮结束后那条命令还在后台跑（这就是关键场景）*/
await fs.writeFile(
  new URL('./scripts/term-run.json', import.meta.url),
  JSON.stringify({
    calls: [
      { name: 'term_action', args: { action: 'run', tabId: termId, command: 'sleep 20; echo LOCK_DONE' } },
      { name: 'term_action', args: { action: 'result', tabId: termId, job: '$json:job', waitMs: 6000 } },
    ],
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

/* 3. 轮结束（那条 sleep 20 还在跑）：必须已释放——后台任务不算锁 */
await p.wait(`fetch('/api/status').then((r) => r.json()).then((s) => s.busy === false)`, { timeout: 30000 })
const free = await termOf(termId)
ok(free && free.aiBusy === false && !free.owner, `轮结束即释放（后台命令还在跑）${JSON.stringify({ aiBusy: free?.aiBusy, owner: free?.owner })}`)

/* 4. 接管 / 释放 */
await api('POST', '/api/terminal/takeover', { id: termId })
const taken = await termOf(termId)
ok(!!taken?.takenOver && taken?.aiBusy === false, `接管后 takenOver=${taken?.takenOver} aiBusy=${taken?.aiBusy}`)

await api('POST', '/api/terminal/release', { id: termId })
const back = await termOf(termId)
ok(back && !back.takenOver && !back.aiBusy, '释放后回到无主')

/* 5. 接管→释放期间后台还有长任务：释放后不能再翻回 AI 操作中（用户报的 bug）*/
await api('POST', '/api/terminal/takeover', { id: termId })
await api('POST', '/api/terminal/release', { id: termId })
const after = await termOf(termId)
ok(after && !after.aiBusy && !after.takenOver, `后台任务在跑也不翻回 AI 操作中 ${JSON.stringify({ aiBusy: after?.aiBusy, takenOver: after?.takenOver })}`)

await api('POST', '/api/terminal/close', { id: termId })
p.close()
console.log('termlock: PASS')
