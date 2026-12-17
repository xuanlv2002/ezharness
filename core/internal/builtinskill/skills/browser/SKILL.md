---
name: browser
description: 共享浏览器（browser_tab / browser_action）使用手册——read 选择器与退路、links 限域、核样式用 eval、截图纪律、接管与坐标
---

# 共享浏览器（browser_tab / browser_action）

真实 Chromium，画面镜像到工作区抽屉的浏览器页，用户实时共见、可接管。什么时候用浏览器、什么时候用别的见系统提示的 `guide-browser` 段。

## 标签

- 提到某个标签时说它的 **label**（返回里的字段，就是标签条上显示的「网页标题 · 标签名」），只说 name 用户对不上。
- 建标签时 name 起个能认出来的（查竞品、看文档），别用 b1/test。
- 交付入口：`<$supper_url>browser://标签id</$supper_url>`。
- 首次打开/冷启动可能很慢：`timeoutMs` 给 600000，不要用默认 20s 然后当成失败。

## 观察与操作

- 观察用 `read`（要子区域就给 selector，别读整页导航）；改页面、点按钮、填值用 `eval`；控制台报错用 `console`；接口问题用 `network`。
- **read mode=text 永远先给 selector**：整页取文本在部分站点会报 "Script failed to execute"（报错会带 mode/selector 与降级建议）；不知道结构就先 `mode=elements` 探一下，或 eval 里 `__ezOne` 自己抠。
- 找「某块里的链接/标题」：`read mode=links` 加 selector 限定到那个区块（如 #content_left），别整页拉 a 标签——导航、推荐、页脚会混进来，搜索结果反而被淹没。
- 站点改版会让老选择器失效（百度结果块已不是 #content_left h3 a）：取不到就 `mode=elements` 看现在的结构，别反复换姿势猜。
- 界面操作走 DOM/选择器/键盘语义（如 `__ezOne(sel).click()`），不按截图估算的像素坐标点击——DPI、缩放、多显示器都会让坐标漂移。
- `__ezOne` 未命中返回 **null**：拿它取属性前先判空（`const el = __ezOne(sel); if (!el) ...`），否则 getComputedStyle(null) 报的是难懂的 "parameter 1 is not of type 'Element'"。

## 核样式

- **核样式/坐标/可见性用 eval 读计算样式**（`getComputedStyle`、`getBoundingClientRect`）拿精确值，不要靠反复截图猜。
- 截图只用于看整体观感与小元素细节，且必须给 selector 并写 note；同一画面不重复截。
- 改了 html/body 的 zoom/transform/filter 会持续偏移后续所有坐标与截图，用完 eval 把它们置空。

## 接管与锁

- 用户接管后写操作会先弹「接管请求」审批框：用户同意则本次调用继续（接管锁释放），拒绝则返回用户拒绝——停下并如实告知，不要重试抢回。**只读操作照常可用**（read/screenshot/filmstrip/console/network/list）——用户接管期间想看页面现状，直接读，不用等释放。
- 页面被 AI 锁住期间用户输入被屏蔽（人只能点「接管」）；锁保持到本轮结束或用户接管。
- 看加载/动画/过渡过程：`browser_action action=filmstrip`（`seconds` 秒内 `frames` 帧，默认 3 秒 4 帧，帧数硬限 2–6）——一次拿到多帧图，比反复 screenshot 省轮次。
