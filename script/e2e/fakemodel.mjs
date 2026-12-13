/*
 * fakemodel.mjs —— 本地假模型（OpenAI 兼容 /chat/completions，SSE 流式）。
 * 自测时替代真实大模型：按脚本吐工具调用，端到端跑 agent 轮，不花 token。
 *
 * 回复脚本由请求里的工具调用历史决定（无全局状态，可重放）：
 *   本轮（最后一条 user 之后）已有 0 次工具调用 → 发起 CALLS 里的第一个
 *   已有 k 次 → 发起第 k+1 个；用完 → 输出 FINAL 结束。
 *
 * 用法：node fakemodel.mjs <port> <script.json>
 *   script.json: { "calls": [ {"name": "...", "args": {...}} ], "final": "..." }
 *
 * 参数里的 "$json:键路径" 从上一条工具结果（JSON）里取值再填进来——模型真实
 * 用法就是这样（run 返回 job id，下一步 result 要带上它）：
 *   { "action": "result", "job": "$json:job" }
 * 取不到时原样保留，用例能从结果里看出问题。
 */
import http from 'node:http'
import fs from 'node:fs'

const [port, scriptFile] = process.argv.slice(2)
/* 每次请求重读脚本：用例可以改写脚本文件来切换"模型下一步做什么"，
   不必重启假模型 */
const loadScript = () => JSON.parse(fs.readFileSync(scriptFile, 'utf8'))
let n = 0

/* fillPlaceholders 把参数里的 "$json:a.b" 换成上一条工具结果里对应的值。 */
function fillPlaceholders(value, prev) {
  if (typeof value === 'string' && value.startsWith('$json:')) {
    const path = value.slice(6).split('.')
    let cur = prev
    try {
      cur = JSON.parse(prev)
      for (const key of path) cur = cur?.[key]
    } catch {
      return value
    }
    return cur === undefined ? value : cur
  }
  if (Array.isArray(value)) return value.map((v) => fillPlaceholders(v, prev))
  if (value && typeof value === 'object') {
    return Object.fromEntries(Object.entries(value).map(([k, v]) => [k, fillPlaceholders(v, prev)]))
  }
  return value
}

http
  .createServer((req, res) => {
    let body = ''
    req.on('data', (c) => (body += c))
    req.on('end', () => {
      if (!req.url.endsWith('/chat/completions')) {
        res.writeHead(404).end()
        return
      }
      const msgs = JSON.parse(body).messages
      /* 本轮工具调用数：以"本轮的用户输入"为界往后数 tool 消息。
         不能用"最后一条 user"——harness 会在工具结果之后注入 user 消息
         （agent_status / resource_change，内容以 '<' 开头），那样永远数出 0。
         也不能数整段历史——会话里可能有上一轮留下的 tool 消息。 */
      let start = 0
      for (let i = msgs.length - 1; i >= 0; i--) {
        const c = String(msgs[i].content ?? '')
        if (msgs[i].role === 'user' && !c.trimStart().startsWith('<')) {
          start = i
          break
        }
      }
      const k = msgs.slice(start).filter((m) => m.role === 'tool').length
      n++
      const script = loadScript()
      const call = script.calls[k]
      const id = `call_${n}`
      /* 上一条工具结果（文本），供 $json: 占位符取值 */
      let prev = ''
      for (let i = msgs.length - 1; i >= 0; i--) {
        if (msgs[i].role === 'tool') { prev = String(msgs[i].content ?? ''); break }
      }
      if (process.env.FAKEMODEL_LOG) console.error(`[fakemodel] k=${k} toolMsgs=${msgs.filter((m) => m.role === 'tool').length} prev=${prev.slice(0, 60)}`)
      res.writeHead(200, { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-cache' })
      const send = (obj) => res.write(`data: ${JSON.stringify(obj)}\n\n`)
      const base = { id: `c${n}`, object: 'chat.completion.chunk', created: Date.now(), model: 'fakemodel' }
      const args = call ? fillPlaceholders(call.args, prev) : null
      if (call) {
        send({ ...base, choices: [{ index: 0, delta: { role: 'assistant', tool_calls: [{ index: 0, id, type: 'function', function: { name: call.name, arguments: '' } }] }, finish_reason: null }] })
        send({ ...base, choices: [{ index: 0, delta: { tool_calls: [{ index: 0, function: { arguments: JSON.stringify(args) } }] }, finish_reason: null }] })
        send({ ...base, choices: [{ index: 0, delta: {}, finish_reason: 'tool_calls' }] })
      } else {
        send({ ...base, choices: [{ index: 0, delta: { role: 'assistant', content: script.final ?? 'done' }, finish_reason: null }] })
        send({ ...base, choices: [{ index: 0, delta: {}, finish_reason: 'stop' }] })
      }
      res.write('data: [DONE]\n\n')
      res.end()
      if (process.env.FAKEMODEL_LOG) console.error(`[fakemodel] req#${n} k=${k} → ${call ? call.name : 'final'}`)
    })
  })
  .listen(Number(port), '127.0.0.1', () => console.log(`fakemodel on 127.0.0.1:${port}`))
