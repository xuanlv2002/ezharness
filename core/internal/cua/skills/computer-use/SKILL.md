---
name: computer-use
description: 电脑操作（computer use）完整手册——桌面应用截图/点击/输入/UIA 元素定位/OCR 的标准流程、坐标、前后台与权限确认
---

# 电脑操作（computer use）

任务必须在用户桌面上的某个应用里完成（操作 GUI、看某个应用窗口里的内容），且没有 terminal/browser/read_file 能替代时使用。能用 terminal、browser、read_file 完成的事不要用 computer。

## 标准流程

1. `list_windows` 看窗口与应用名（exe 名；同名多窗用 window 标题子串 `window` 挑目标）。带 `dialog=true` 的是同进程对话框（另存为等），`app` 指向它所属进程即可，工具会自动优先对话框窗口。
2. `screenshot`（=看清当前画面、确定坐标；`note` 必填，写清这次看图要确认什么）；多个窗口/多层对话框并存时用 `screen` 整屏截图。
3. 小图标/按钮/菜单项优先 `elements` 查 UIA 元素（role/name/aid/x/y/w/h），再 `role`/`name` 定位点击（如 action=click, role=Button, name=保存），不要凭截图猜像素坐标；像素坐标只在不支持 UIA 的自绘界面用。
4. 动作（click / type / key / scroll / drag / hover…）。
5. 看动作回执（命中目标 + 前后像素差异）；有疑问再 screenshot 确认。

## 要点

- 坐标以 screenshot 图片像素为准（左上角 0,0）；窗口被移动/改大小/切前台后旧坐标失效，必须重新截图。
- 后台优先：`background` 默认 true，不切前台、不动鼠标、不抢用户焦点。自绘类应用（Chromium/Electron/WinUI/MFC——窗口类 Chrome_WidgetWin/Afx:/MSPaintApp 等）工具直接前台执行并注明；其他应用后台无变化会自动切前台重试一次并记住该应用。回执显示「前台重试后仍无变化」时先截图确认，不要反复盲试同一动作。`activate` 本身即切前台。
- 画图/框选这类按住拖动：`mouse_down` → 多次 `mouse_move`（steps/duration_ms 控平滑）→ `mouse_up`，或直接 `drag`。
- 长文本输入：先 `clipboard_set` 写入剪贴板，再 `key ctrl+v` 粘贴，比逐字 `type` 快且稳。
- 等窗口弹出/按钮可用/绘制完成：用 `wait_for`（condition=window / window_gone / element / stable，timeout_ms），不要用 sleep 硬等。
- 细字号菜单或看不清的截图文字：`ocr`（对最近一次截图做文字识别，可选 lang）辅助核对。
- 带修饰键的组合键（ctrl+a、alt+f4 等）后台 PostMessage 带不了修饰键，工具会自动切前台执行，不用手动传 background=false。
- 下拉菜单/弹出菜单/菜单栏下拉属于独立弹出窗口；screenshot 已把同进程弹出层叠到窗口截图上，点开后直接 screenshot 就能看到；若仍看不到，先 list_windows 确认是否出现了新窗口。
- 每次动作带 `reason`（一句话说明这一步的目的，展示在审批确认卡上）；一次只做一步，确认结果后再做下一步，不要连发多个盲操作。
- 平台不支持时调用返回「当前不支持 compute use」，如实告知用户即可。

## 权限与确认

「电脑操作」页 → 允许访问：两档。

- 白名单（默认）：按应用 exe 名匹配（不区分 action），名单内免确认、名单外每次弹确认卡。
- 免审：全部免确认卡，直接执行。

- 需确认时弹确认卡并阻塞等待用户——等待是正常流程，不要为躲避确认改用其他工具变相完成同一操作。
- 用户同意后该应用记入本会话已授权列表，同应用下次免卡（新会话重新计算）。
- 被拒绝时理由作为工具结果返回：读理由后停手或换方案，不要原样重试，不要绕过拦截。
- 审批卡的「加入白名单并同意」会写全局白名单（全局生效）；「仅本会话」只记当前会话。

## 排错

| 症状 | 处置 |
| --- | --- |
| click 没反应 / 点错位置 | 重新 screenshot 确认坐标；窗口可能移动/缩放；先 `activate` 再重试 |
| 后台动作无变化 | 回执会提示已自动切前台重试；仍无变化就截图看是否弹了模态对话框 |
| elements 查不到控件 | 自绘界面（Canvas/Chromium 等）没有 UIA 树：用截图 + 坐标，或 `ocr` 辅助 |
| 输入中文变乱码 | 用 clipboard_set + key ctrl+v，不要逐字 type |
| 看不清小字号 | screenshot 后 `ocr`（lang=zh-Hans-CN）辅助核对 |
