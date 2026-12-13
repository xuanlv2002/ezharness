/*
 * settings.test.mjs —— 设置页「整理水位」保存后回读一致。
 * 回归背景：后端请求体字段名曾是 compactPercent、前端传 trimPercent，
 * 提交被当成"未传"静默跳过——表现为"保存无效"，提示却显示成功。
 */
import { connect, ok } from './cdp.mjs'

const port = Number(process.env.EZ_SELFTEST_CDP || 9333)
const b = await connect(port)
const p = await b.page((t) => t.url.includes('127.0.0.1'))
const readAPI = () => p.eval(`fetch('/api/settings').then((r) => r.json()).then((s) => s.trimPercent)`)

await p.wait(`!!document.querySelector('nav.menu')`, { timeout: 15000 })
await p.click('[title="设置"]')
await p.wait(`!!document.querySelector('#set-context input[type=number]')`, { timeout: 8000 })
/* 等设置接口回填完毕（origPercent 有值），否则下面算出的 target 可能与它相同，
   按钮一直是 disabled、等不到可点态——全量跑时前一个用例刚写过设置，最容易中招 */
await p.wait(
  `fetch('/api/settings').then((r) => r.json()).then((s) => document.querySelector('#set-context input[type=number]').value === String(s.trimPercent))`,
  { timeout: 10000 },
)

/* 换一个与当前值不同的水位，保证保存按钮可点。
   取「不等于当前值」而不是写死两个值——前一个用例可能已经把它设成 30 或 45 */
const before = await readAPI()
const target = before === 30 ? 45 : 30
if (before === target) throw new Error(`target 与当前值相同（${before}），无法验证保存触发`)
await p.eval(`(() => {
  const input = document.querySelector('#set-context input[type=number]')
  input.value = '${target}'
  input.dispatchEvent(new Event('input', { bubbles: true }))
})()`)
await p.wait(`!document.querySelector('#set-context button.primary').disabled`, { timeout: 5000 })
await p.click('#set-context button.primary')
await p.wait(`document.querySelector('#set-context button.primary').disabled`, { timeout: 8000 })

/* 等落盘再回读：接口值、刷新后的输入框值都要是新值 */
await p.wait(`fetch('/api/settings').then((r) => r.json()).then((s) => s.trimPercent === ${target})`, { timeout: 8000 })
ok(true, `接口回读水位 = ${target}`)

await p.eval(`location.reload()`)
/* 刷新后回到默认页（聊天），重新进设置页再看输入框 */
await p.wait(`!!document.querySelector('[title="设置"]')`, { timeout: 15000 })
await p.click('[title="设置"]')
/* 输入框先渲染、后由设置接口回填：等值就绪而不是等元素出现 */
await p.wait(`document.querySelector('#set-context input[type=number]')?.value === '${target}'`, { timeout: 15000 })
const shown = await p.eval(`document.querySelector('#set-context input[type=number]').value`)
ok(Number(shown) === target, `刷新后设置页显示 ${shown}`)

/* 还原，避免影响其他用例 */
await p.eval(`fetch('/api/settings', { method: 'POST', headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify({ systemExtra: '', trimPercent: ${before} }) }).then((r) => r.json())`)
p.close()
console.log('settings: PASS')
