---
name: term
description: 共享终端（term_tab / term_action）使用手册——send 打字语义、read 按绝对行号读日志、atPrompt、用户接管、装依赖前测网络
---

# 共享终端（term_tab / term_action）

用户在看板里实时可见、可随时接管。什么时候用共享终端、什么时候用 `terminal` 见系统提示的 `guide-term` 段（速记：需要看见过程/交互/长驻 → 共享终端；几秒就完 → terminal）。

## send：就是打字

- 把 `command` 原样写进去、补一个回车，最多等 `waitMs`（默认 1000ms）采集新输出；150ms 没有新字节就提前返回。
- 所以短命令秒回、长命令到点返回已产出的部分（之后用 `read` 接着看）；交互程序（python REPL、ssh、密码提示、vim）也能用：一条条 send 就是一次次敲键。
- send **不返回退出码**（那要多打一条命令，就不是"人敲的字"了）：需要时 send `echo $?`。
- **如何知道命令跑完了**：`read`/`send` 结果里 `atPrompt: true`（note 里也写了「已回到提示符（终端空闲）」）表示 shell 已经回到提示符、上一条命令结束了——看到它就不用再 sleep 等，直接看结果继续；命令还没结束才需要等（不要用 sleep 死等，先 read 看是否已 atPrompt）。
- send 的输出超过 260 行只回头 40 + 尾 200（中间标「已省略」）：要找关键行用 grep -n 或 read from=<行号>。
- shell 意外退出（比如 source 了个带 exit 的脚本）不会丢标签：历史仍可 read，下一次 send 会自动重启 shell。
- 本机 shell 是 zsh：`read -p` 在 zsh 里是读 coprocess 而不是提示符。

## read：按绝对行号读日志

- 行号是**日志绝对行号**，与窗口宽度无关（长 JSON 就是一行）；增量读就把上次 range 的末行号 +1 传给 `from`。
- 失败先看 `problems`（错误，带绝对行号）与 `warnings`（只计数，不占 problems）——别通读全量日志。
- 参数：`lines`（默认 100，上限 300）、`from`（起始行，1 基）、`offset`（从末尾往回跳过多少行，不知道行号时翻页）、`truncate`（单行超长截断）。

## 占用与接管

- 用户接管后 send 返回「用户已接管」：停下并如实告知，不要重试抢回。**read 仍可用**——用户接管期间想看终端里发生了什么，直接 read，不用等释放。
- 终端被 AI 锁住期间用户输入被屏蔽（人只能点「接管」）；锁保持到本轮结束或用户接管，不必担心途中被别人抢走。

## 装依赖前先测网络

装依赖（npm/pip/cargo 等）前先花几秒测网络（`npm ping` 或 `curl -I --max-time 5 <registry>`）：不通或明显很慢就先告知用户、换镜像或跳过——直接跑安装大概率干等一轮。
