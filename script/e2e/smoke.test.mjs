/*
 * smoke.test.mjs —— 自测通道冒烟：壳页面可驱动、能取元素/点击/截图。
 * 这是其余用例的前提：本用例不过，后面的断言都没有意义。
 */
import { connect, ok } from './cdp.mjs'

const port = Number(process.env.EZ_SELFTEST_CDP || 9333)
const core = process.env.EZ_SELFTEST_CORE
const b = await connect(port)
const p = await b.page((t) => t.url.includes('127.0.0.1'))

console.log('页面:', await p.eval('location.href'))

/* 页面已通过壳完成静默登录并加载出应用骨架 */
await p.wait(`!!document.querySelector('nav.menu')`, { timeout: 15000 })
ok(true, '应用骨架已渲染（侧栏菜单存在）')

/* 壳注入的桌面桥可用（说明是桌面壳而不是纯浏览器页） */
ok(await p.eval('!!window.ez'), 'window.ez 桌面桥已注入')
ok(await p.eval('typeof window.ez?.browser?.list === "function"'), '浏览器桥已注入')

/* core 接口经壳可达 */
const health = await p.eval(`fetch("/api/app/health").then((r) => r.json())`)
ok(health && (health.ok === true || health.version), `core 健康检查可达 ${JSON.stringify(health).slice(0, 60)}`)

/* 真实鼠标点击 + 截图链路 */
await p.click('[title="设置"]')
await p.wait(`!!document.querySelector('#set-context')`, { timeout: 8000 })
ok(true, '点击侧栏进入设置页')

const shot = process.env.EZ_SELFTEST_SHOT || '/tmp/ez-selftest-smoke.png'
await p.shot(shot)
ok(true, `截图落盘 ${shot}`)

p.close()
console.log('smoke: PASS')
