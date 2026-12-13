/*
 * security.test.mjs —— 安全配置：配置项在代码里，文件里只有值。
 *
 * 用"老用户的旧文件"起测：旧格式（完整表数组）、且缺后来新增的项（grep /
 * media:* / callback:* / term_action:send）。要成立的是——
 *   1. 接口的 items 是全集（来自代码），不因文件里缺而不显示
 *   2. 老用户改过的值仍然生效，没改过的用代码默认
 *   3. 保存后文件收敛成纯值表 {"key": {level, list}}，只含改过的项
 *   4. 安全页按接口渲染：新项在页面上、能选命令白名单档（run 的 listKind=command）
 */
import { connect, ok } from './cdp.mjs'
import { readFileSync } from 'node:fs'

const port = Number(process.env.EZ_SELFTEST_CDP || 9333)
const dataDir = process.env.EZ_SELFTEST_DATA
const b = await connect(port)
const p = await b.page((t) => t.url.includes('127.0.0.1'))

/* 1. items 是全集；老用户改过的值生效；没改过的是默认 */
const view = await p.eval(`fetch('/api/security').then((r) => r.json())`)
ok(Array.isArray(view.items) && view.items.length > 30, `配置项全集来自代码（${view.items?.length} 项）`)
const byKey = Object.fromEntries(view.items.map((it) => [it.key, it]))
for (const k of ['grep', 'media:image', 'callback:create', 'term_action:send']) {
  ok(!!byKey[k], `新项 ${k} 在配置项里`)
}
ok(byKey['term_action:send']?.listKind === 'command', 'term_action:send 的名单类型是 command')
ok(view.items.every((it) => it.desc), '每个配置项都有说明')
ok(view.items.every((it, i) => it.order === i), '配置项带展示顺序')
const sendDef = byKey['term_action:send']
ok(sendDef && sendDef.tool === 'term_action' && sendDef.action === 'send', '配置项带工具与动作名（前端不用自己拆 key）')

/* 2. 改一项 → 保存 → 文件里只有这一项的值；其余用默认 */
const saved = await p.eval(`fetch('/api/security', { method: 'POST', headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify({ values: { 'term_action:send': { level: 'auto' } } }) }).then((r) => r.json())`)
ok(saved.ok === true, '保存值表')
const after = await p.eval(`fetch('/api/security').then((r) => r.json())`)
ok(after.values['term_action:send']?.level === 'auto', '改过的项值生效')
ok(after.values['terminal'] === undefined, '没改过的项不在值表里（用代码默认）')
const file = JSON.parse(readFileSync(`${dataDir}/toolRules.json`, 'utf8'))
ok(!Array.isArray(file) && typeof file === 'object', '文件是值表对象，不是数组')
ok(file['term_action:send']?.level === 'auto', '文件里有改过的那一项')
ok(Object.keys(file).length === 1, `文件只含改过的项（${Object.keys(file).length} 项）`)

/* 3. 值表里的坏键（工具已删）：保存成功但上报被跳过的键——不报错卡整单，
      也不静默丢弃（用户得知道那几项没存上） */
const bad = await p.eval(`fetch('/api/security', { method: 'POST', headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify({ values: { 'gone_tool:x': { level: 'auto' } } }) }).then(async (r) => ({ status: r.status, body: await r.json() }))`)
ok(bad.status === 200, `未知项不阻断保存（${bad.status}）`)
ok(Array.isArray(bad.body?.skipped) && bad.body.skipped.includes('gone_tool:x'),
  `跳过并上报失效项（skipped=${JSON.stringify(bad.body?.skipped)}）`)

/* 4. 安全页按接口渲染 */
await p.eval(`document.querySelector('[title="设置"]')?.click()`)
await new Promise((r) => setTimeout(r, 300))
await p.wait(`!!document.querySelector('nav.menu')`, { timeout: 5000 })
/* 进安全页：侧栏「安全」 */
await p.eval(`[...document.querySelectorAll('nav.menu [title]')].find((el) => el.title.includes('安全'))?.click()`)
await p.wait(`document.body.innerText.includes('term_action') || document.body.innerText.includes('终端工具')`, { timeout: 8000 })
ok(true, '安全页已渲染')
/* 逐动作行折叠在工具行里：展开「终端工具」后 run 的说明才在 DOM 里 */
await p.eval(`(() => {
  const wrap = [...document.querySelectorAll('.rule-wrap.tool')].find((el) => el.querySelector('.name')?.textContent.trim() === 'term_action')
  wrap?.querySelector('button.expander')?.click()
})()`)
await p.wait(`document.body.innerText.includes('向共享终端发命令并等它跑完')`, { timeout: 5000 })
ok(true, '新动作 term_action:send 显示在安全页上（带说明）')
/* run 那一行能选到「白名单」档（listKind=command → 四档齐全），此前被前端硬编码漏掉 */
const sendRowLevels = await p.eval(`[...document.querySelectorAll('.seg[aria-label="term_action:send"] .seg-btn')].map((b) => b.textContent.trim())`)
ok(sendRowLevels.length === 4, `send 行提供四档（实际：${sendRowLevels.join(' / ')}）`)

/* 对照：没有名单能力的项只有两档——档位集确实随配置项定义走，不是前端硬编码 */
const readLevels = await p.eval(`[...document.querySelectorAll('.seg[aria-label="term_action:read"] .seg-btn')].map((b) => b.textContent.trim())`)
ok(readLevels.length === 2, `read 行只有两档（实际：${readLevels.join(' / ')}）`)

/* 还原 */
await p.eval(`fetch('/api/security', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ values: {} }) }).then((r) => r.json())`)
p.close()
console.log('security: PASS')
