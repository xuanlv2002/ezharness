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
 */
import http from 'node:http'
import fs from 'node:fs'

const [port, scriptFile] = process.argv.slice(2)
const script = JSON.parse(fs.readFileSync(scriptFile, 'utf8'))
let n = 0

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
      /* 本轮工具调用数：最后一条 user 之后的 tool 消息条数 */
      let k = 0
      for (let i = msgs.length - 1; i >= 0; i--) {
        if (msgs[i].role === 'user') break
        if (msgs[i].role === 'tool') k++
      }
      n++
      const call = script.calls[k]
      const id = `call_${n}`
      res.writeHead(200, { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-cache' })
      const send = (obj) => res.write(`data: ${JSON.stringify(obj)}\n\n`)
      const base = { id: `c${n}`, object: 'chat.completion.chunk', created: Date.now(), model: 'fakemodel' }
      if (call) {
        send({ ...base, choices: [{ index: 0, delta: { role: 'assistant', tool_calls: [{ index: 0, id, type: 'function', function: { name: call.name, arguments: '' } }] }, finish_reason: null }] })
        send({ ...base, choices: [{ index: 0, delta: { tool_calls: [{ index: 0, function: { arguments: JSON.stringify(call.args) } }] }, finish_reason: null }] })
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
