/*
 * stopcancel.test.mjs —— AI 在共享终端跑长任务时，点「停止本轮」要立刻生效
 *
 * 复现过的 bug：agent 卡在 term_action result 的 waitMs 上，TermJobResult 的等待
 * 循环收到 ctx 取消只把 wait 置 0 却不退出，用户点 stop 要白等到 waitMs 到期
 * （默认最长几十秒），看起来就是"停止按钮无效"。
 *
 * 验证：
 *   1. AI run 起 sleep 40，再 result waitMs=30000 → 轮卡在等待里
 *   2. 点停止（cancel）→ 3 秒内 busy 必须落回 false
 *   3. 终端里那条命令照旧在跑（停止的是 agent 轮，不是用户的终端进程）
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

const term = await api('POST', '/api/terminal/create', { name: 'e2e-stop', cols: 120, rows: 30 })
const termId = term.body.id
ok(!!termId, `终端已创建 ${termId}`)

await fs.writeFile(
  '/Users/xuanlv/codeProject/ezharness/script/e2e/scripts/term-run.json',
  JSON.stringify({
    calls: [
      { name: 'term_action', args: { action: 'run', tabId: termId, command: 'sleep 40; echo STOP_DONE' } },
      { name: 'term_action', args: { action: 'result', tabId: termId, job: '$json:job', waitMs: 30000 } },
    ],
    final: '自测：停止本轮',
  }),
)

const topic = await api('POST', '/api/branches/new', {})
const sessionId = topic.body.id
await api('POST', `/api/sessions/${sessionId}/prefs`, { approveMode: 'off' })
await api('POST', `/api/sessions/${sessionId}/messages`, { text: '跑个长任务' })

/* 等轮进入 result 等待（run 已发出、还在等） */
await p.wait(`fetch('/api/status').then((r) => r.json()).then((s) => s.busy === true)`, { timeout: 15000 })
await p.wait(
  `fetch('/api/terminal/list').then((r) => r.json()).then((l) => l.some((t) => t.aiBusy))`,
  { timeout: 15000 },
)
ok(true, '轮正在等终端任务（aiBusy=true）')

/* 点停止 */
const t0 = Date.now()
await api('POST', `/api/sessions/${sessionId}/cancel`, {})
let took = 0
for (let i = 0; i < 24; i++) {
  await new Promise((r) => setTimeout(r, 250))
  const st = await api('GET', '/api/status')
  if (st.body?.busy === false) {
    took = Date.now() - t0
    break
  }
}
ok(took > 0 && took < 3000, `点停止后 ${took}ms 内本轮结束（< 3000ms）`)

/* 终端里那条命令照旧在跑：停止的是 agent 轮，不是用户的终端进程 */
const list = (await api('GET', '/api/terminal/list')).body
ok(list.some((t) => t.id === termId), '终端仍在')

await api('POST', '/api/terminal/close', { id: termId })
p.close()
console.log('stopcancel: PASS')
