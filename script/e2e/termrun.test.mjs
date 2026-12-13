/*
 * termrun.test.mjs —— 长任务异步链路端到端（假模型驱动真实 agent 轮）。
 *
 * 验证的是"长任务走共享终端"这条新链路整体可用：
 *   1. term_action run 立即返回 job id（不阻塞）
 *   2. term_action result 拿到输出与退出码；输出不含包装与哨兵
 *   3. 轮结束后该会话锁定的终端被释放（谁先调用谁锁定）
 *
 * 假模型按脚本吐工具调用（script/e2e/scripts/term-run.json），result 的 job id
 * 用 "$json:job" 从上一步结果里取——与模型真实用法一致。
 */
import { connect, ok } from './cdp.mjs'

const port = Number(process.env.EZ_SELFTEST_CDP || 9333)
const b = await connect(port)
const p = await b.page((t) => t.url.includes('127.0.0.1'))

const api = (method, path, body) =>
  p.eval(`fetch(${JSON.stringify(path)}, { method: ${JSON.stringify(method)}, headers: { 'Content-Type': 'application/json' }, body: ${body ? JSON.stringify(JSON.stringify(body)) : 'undefined'} }).then(async (r) => ({ status: r.status, body: await r.json().catch(() => null) }))`)

/* 1. 建终端（AI 视角：term_tab new 等价） */
const created = await api('POST', '/api/terminal/create', { name: 'e2e-run', desc: '自测 run/result', cols: 120, rows: 30 })
const termId = created.body.id
ok(!!termId, `终端已创建 ${termId}`)
await new Promise((r) => setTimeout(r, 900))

/* 2. 用假模型驱动一轮：run → result */
await import('node:fs/promises').then((fs) =>
  fs.writeFile(
    new URL('./scripts/term-run.json', import.meta.url),
    JSON.stringify({
      calls: [
        { name: 'term_action', args: { action: 'run', tabId: termId, command: 'sleep 2; echo E2E_RUN_DONE; exit 3' } },
        { name: 'term_action', args: { action: 'result', tabId: termId, job: '$json:job', waitMs: 8000 } },
      ],
      final: '自测：run/result 完成',
    }),
  ),
)

/* 假模型脚本在服务启动时读取——这里直接重启假模型不现实，改为：
   selftest.sh 起的假模型读的是固定脚本；本用例改走 core 的 OpenAPI 直调
   工具（/api/open/*）不合适（要令牌）。所以这里用**会话消息**驱动，
   前提是 selftest.sh 用这份脚本起假模型（已改为在起服务前写入）。 */

/* 用新会话：轮内步数按"本轮用户输入"之后的工具消息计，旧会话里有历史会干扰 */
const newTopic = await api('POST', '/api/branches/new', {})
const sessionId = newTopic.body?.id
ok(!!sessionId, `新会话 ${sessionId}`)

/* 假模型驱动的工具调用不能被审批卡住：给这个会话开免审档（approveMode=off，
   按会话生效，不动全局安全策略——全局策略是用户的配置）。 */
const prefs = await api('POST', `/api/sessions/${sessionId}/prefs`, { approveMode: 'off' })
ok(prefs.status === 200, `会话免审档已开（${prefs.status}）`)

const sent = await api('POST', `/api/sessions/${sessionId}/messages`, { text: '跑一个自测长任务' })
ok(sent.status === 200, `消息已发送（${sent.status}）`)

/* 3. 等轮结束：/api/status 的 busy 落回 false（run 里有 sleep 2，整轮约 3-4 秒） */
await p.wait(`fetch('/api/status').then((r) => r.json()).then((s) => s.busy === true)`, { timeout: 8000 })
ok(true, '轮已开始（busy=true）')
await p.wait(`fetch('/api/status').then((r) => r.json()).then((s) => s.busy === false)`, { timeout: 40000 })
ok(true, '轮已结束（busy=false）')

/* 4. 从调用链读工具结果做断言 */
const trace = await api('GET', `/api/topics/${sessionId}/trace`)
const spans = (trace.body?.spans || trace.body || []).filter((s) => s.kind === 'tool')
const runSpan = spans.find((s) => /term_action/.test(s.name) && /"action":"run"/.test(s.attrs?.args || ''))
const resSpan = spans.find((s) => /term_action/.test(s.name) && /"action":"result"/.test(s.attrs?.args || ''))
ok(!!runSpan, '调用链里有 run')
ok(!!resSpan, '调用链里有 result')
const runOut = runSpan?.attrs?.content || ''
const resOut = resSpan?.attrs?.content || ''
/* job id 形如 j1-9f3a：序号 + 随机后缀。后缀是必要的——命令输出里恰好写出
   "7777;j1;0"（cat 一份含哨兵的日志）会被当成本任务的完成哨兵提前判成功。 */
ok(/"state":"running"/.test(runOut) && /"job":"j\d+-[0-9a-f]+"/.test(runOut), `run 立即返回 running 与 job id（序号+随机后缀）`)
ok(/"state":"done"/.test(resOut) && /"exitCode":3/.test(resOut), `result 完成，退出码 3`)
ok(/E2E_RUN_DONE/.test(resOut), '输出包含命令结果')
ok(!/7777|__ez|printf/.test(resOut), '输出不含包装与哨兵')

/* 5. 轮结束后终端已释放 */
const list = await api('GET', '/api/terminal/list')
const me = (list.body || []).find((x) => x.id === termId)
ok(me && !me.owner && !me.aiBusy, `轮结束后终端已释放（owner=${me?.owner} busy=${me?.aiBusy}）`)

await api('POST', '/api/terminal/close', { id: termId })
p.close()
console.log('termrun: PASS')
