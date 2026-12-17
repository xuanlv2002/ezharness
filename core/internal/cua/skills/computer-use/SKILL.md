---
name: computer-use
description: 电脑操作（computer use）完整手册——接管（active/cancel）、桌面应用截图/点击/输入/UIA 元素定位/OCR 的标准流程、坐标、Esc 退出接管与确认规则
---

# 电脑操作（computer use）

任务必须在用户桌面上的某个应用里完成（操作 GUI、看某个应用窗口里的内容），且没有 terminal/browser/read_file 能替代时使用。能用 terminal、browser、read_file 完成的事不要用 computer。

## 接管态（先 active）

- 开始操作前先调用 `computer action=active`（可在 `reason` 里写清要做什么）——这会弹「接管电脑」确认卡，**必须用户同意**才进入接管态；屏幕显示「AI 正在控制电脑 · 按 Esc 退出接管」。
- 未接管时调用其他 action 会返回「尚未接管电脑」。
- 接管态内：只读动作（list_windows / screenshot / elements / wait_for / ocr / clipboard_get）直接执行；有副作用的动作（click / drag / scroll / type / key / clipboard_set）按目标应用判定——安全页「电脑操作」白名单内免确认，名单外弹应用授权卡（仅本会话 / 加入白名单并同意 / 拒绝）。
- 操作完成后主动调用 `computer action=cancel` 结束接管（退出接管态，屏幕提示消失）。
- 用户按 Esc：仅退出接管（等同 `action=cancel`，本轮继续不取消）；之后的 computer 动作返回「尚未接管电脑」，需重新 `active`。本轮结束（正常/取消/出错）也自动退出接管。被拒绝时读理由后停手或换方案，不要绕过拦截反复请求。

## 标准流程

1. `active` 进入接管。
2. `list_windows` 看窗口与应用名（exe 名；同名多窗用 window 标题子串 `window` 挑目标）。带 `dialog=true` 的是同进程对话框（另存为等），`app` 指向它所属进程即可，工具会自动优先对话框窗口。
3. `screenshot`（=看清当前画面、确定坐标；`note` 写清这次看图要确认什么）；`app` 不给则截整屏（多窗口/多层对话框并存时用）。
4. 小图标/按钮/菜单项优先 `elements` 查 UIA 元素（role/name/aid/x/y/w/h），再 `role`/`name` 定位点击（如 action=click, role=Button, name=保存），不要凭截图猜像素坐标；像素坐标只在不支持 UIA 的自绘界面用。
5. 动作（click / type / key / scroll / drag）。
6. 看动作回执（命中目标 + 前后像素差异）；画面有变化时**动作后画面已随回执直接进上下文**，不用再 screenshot/read_file 取图——只有回执说「画面无变化」或你需要看其他窗口/区域时才重新 screenshot。回执提示「画面变化极小（<0.05%）」时多半只变了标题栏/悬停高亮（例如点 UWP 按钮时窗口刚被激活的标题栏高亮），**操作可能没生效**：对照动作后画面确认，必要时重点一次或改用 keyboard/type。
7. 全部做完 `cancel` 结束接管。

## 要点

- 坐标以 screenshot 图片像素为准（左上角 0,0）；窗口被移动/改大小/切前台后旧坐标失效，必须重新截图。
- 输入一律是真实鼠标键盘（SendInput）：动作前会自动激活目标窗口——会切前台、动鼠标，这正是接管提示存在的原因。
- 长文本输入：先 `clipboard_set` 写入剪贴板，再 `key ctrl+v` 粘贴，比逐字 `type` 快且稳。
- 等窗口弹出/按钮可用/绘制完成：用 `wait_for`（condition=window / window_gone / element / stable，timeout_ms），不要用 sleep 硬等。`app` 填 list_windows 里看到的 exe 名；UWP 应用（计算器、设置、照片等）的顶层窗口常是 `applicationframehost.exe`，list_windows 的 `hosted` 字段给出真实应用 exe（如 calculatorapp.exe），两者都能当 `app` 用；给了 `window` 标题时 `app` 可省（按标题找任意窗口）。
- 启动应用：`terminal` 里 `start <exe>` **只认 PATH 里的程序**。UWP 应用的真实 exe 名（calculatorapp.exe、SystemSettings.exe 等）不在 PATH，直接 `start calculatorapp.exe` 会弹「Windows 找不到文件」对话框把命令卡到 60s 超时——用 `start calc`（计算器）、`start ms-settings:`（设置）、`start explorer.exe shell:AppsFolder\<AppUserModelId>` 或 `start notepad.exe` 这类在 PATH 里的名字。
- 细字号菜单或看不清的截图文字：`ocr`（对截图做文字识别，可选 lang）辅助核对。
- 下拉菜单/弹出菜单/菜单栏下拉属于独立弹出窗口；screenshot 已把同进程弹出层叠到窗口截图上，点开后直接 screenshot 就能看到；若仍看不到，先 list_windows 确认是否出现了新窗口。
- 每次动作带 `reason`（一句话说明这一步的目的，展示在确认卡上）；一次只做一步，确认结果后再做下一步，不要连发多个盲操作。
- 平台不支持时调用返回「当前不支持 compute use」，如实告知用户即可。

## 确认规则

- 「接管电脑」确认卡：`active` 必弹，只有「接管 / 拒绝」。
- 应用授权卡：接管态内操作白名单外应用时弹（看该次动作的 `app`）：
  - 仅本会话：本会话内该应用后续免卡（新分支不继承）。
  - 加入白名单并同意：写入「电脑操作」页允许访问白名单（全局生效）。
  - 拒绝：理由交回模型。
- 需确认时弹确认卡并阻塞等待用户——等待是正常流程，不要为躲避确认改用其他工具变相完成同一操作。
- 安全页「电脑操作」页可配置：白名单（默认，按应用 exe 名）/ 免审（全部应用免确认，接管卡仍必弹）。

## 排错

| 症状 | 处置 |
| --- | --- |
| 返回「尚未接管电脑」 | 先 `computer action=active`，等用户同意 |
| click 没反应 / 点错位置 | 重新 screenshot 确认坐标；窗口可能移动/缩放 |
| 动作回执「画面无变化」 | 截图看是否弹了模态对话框，或该操作本身不改变画面；不要连发同一动作盲试 |
| elements 查不到控件 | 自绘界面（Canvas/Chromium 等）没有 UIA 树：用截图 + 坐标，或 `ocr` 辅助 |
| 输入中文变乱码 | 用 clipboard_set + key ctrl+v，不要逐字 type |
| 看不清小字号 | screenshot 后 `ocr`（lang=zh-Hans-CN）辅助核对 |
