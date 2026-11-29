# 工具快查

这是 agent 实际可调用的工具、参数与默认审批速查。工具清单随内核装配生成；这里只记「怎么调、边界在哪」。


## 一、文件与终端

| 工具 | 参数 | 返回 / 边界 | 默认 |
| --- | --- | --- | --- |
| `read_file` | `path`、`offset?`、`limit?`、`line_numbers?`、`note?` | 文本或图片标记；2000 行、20 万字符、图片 8MB；`line_numbers` 时每行前缀「行号+Tab」（仅引用，勿抄进编辑原文）；文本结果末尾附 `<read_file_meta>`（总行数/本次行区间/续读 offset；截断、越界等提醒收在 `warning` 属性里并以 `!` 开头；非文件内容） | 免审 |
| `grep` | `pattern`、`path?`、`include?`、`ignore_case?`、`fixed_string?`、`context_lines?`、`max_results?` | `路径:行号: 内容`；跳过 .git/node_modules/dist/build/.next、二进制、非 UTF-8 与超 2MB 文件（摘要报跳过数） | 免审 |
| `write_file` | `path`、`content` | 写入字节数 | 审批；路径白名单内免审 |
| `edit_file` | `path`、`edits[]`（每项 `old_text`、`new_text`、`replace_all?`） | 每处替换次数与行号；整批原子；`old_text` 须与原文精确一致（缩进/空行，CRLF/LF 自动归一），不命中报错；默认要求唯一，`replace_all` 才替换全部命中 | 审批；路径白名单内免审 |
| `terminal` | `command`、`timeout_s?` | stdout + stderr + exit code；默认 600 秒，上限 3600 秒 | 命令白名单内免审，否则审批 |

`read_file` 读到图片时返回图片标记，由引擎在下一轮转成图片消息；`note`（看图目的）会随图片一起写入该消息。无视觉模型会被拒绝。

## 二、共享终端与浏览器

| 工具 | 参数 | 返回 / 边界 | 默认 |
| --- | --- | --- | --- |
| `term_tab` | `action`（new / list / close）、`name?`、`desc?`、`tabId?` | 终端标签信息 | list 免审，其余审批 |
| `term_action` | `action`（send / read）、`tabId`、`command?`、`lines?` | send 返回前后屏差异；read 返回末尾 N 行（默认 100） | send 白名单内免审；read 免审 |
| `browser_tab` | `action`（open / list / select / close）、`url?`、`tabId?` 等 | 标签信息 | list 免审，其余审批 |
| `browser_action` | `action` 七选一、`tabId`、`url?`、`selector?`、`js?`、`note?`、`files?` 等 | 页面文本 / 控制台 / 网络 / 截图路径 | navigate/eval/upload 审批；read/console/network/screenshot 免审 |

`browser_action` 的七个动作：`navigate`、`read`、`eval`、`console`、`network`、`screenshot`、`upload`。点击、输入、滚动都通过 `eval` 完成。

### eval 示例

```js
// 点击「保存」按钮
__ezOne('button[data-action="save"]')?.click()

// 读取列表里的所有标题
__ezAll('.item .title').map((el) => el.textContent.trim())
```

`__ezOne` / `__ezAll` 是页面上下文里注入的查询辅助函数。

## 三、多媒体生成

| 工具 | 参数 | 返回 / 边界 | 默认 |
| --- | --- | --- | --- |
| `media` | `action`（image / audio / video / status）、`prompt?`、`negative_prompt?`、`image_size?`、`image?`、`watermark?`、`batch_size?`、`seed?`、`input?`、`voice?`、`format?`、`speed?`、`duration?`、`resolution?`、`ratio?`、`first_frame?`、`last_frame?`、`id?` | 产物绝对路径；未完成给任务 id；status 列最近任务 | image / audio / video 审批，status 免审；每日配额 |

图片、语音、视频共用一个 `media` 工具，按 `action` 分派。提交是异步任务：工具内短等待约 15 秒，完成直接返回产物路径，未完成返回任务 id——隔 1–2 分钟用 `action=status` 查一次，不要密轮询。

能力未配置或已关闭时工具仍然存在，调用返回「当前无…能力」的正常结果，模型应如实告知用户，不重试、不硬凑。任务、产物与配额在「多媒体」页的工作台统一可见；生成模型配置见[多媒体](多媒体.md)，参数与成本详情先 `load_skill media`。

## 四、编排与记忆

| 工具 | 参数 | 返回 / 边界 | 默认 |
| --- | --- | --- | --- |
| `task` | `task`、`model?` | 分身执行的最终答案 | 免审 |
| `ask_user` | `question`、`options?` | 用户回答；阻塞等待 | 免审 |
| `plan` | `action`（new / update / clear）、`plan?`、`progress?` | 计划面板状态 | new 审批，其余免审 |
| `memory` | `action`（add / update / remove / project-save / project-remove / project-read）、`target?`、`id?`、`text?` 等 | 待确认操作 JSON | 免审；变更须用户确认 |
| `model_call` | `prompt`、`model?`、`images?` | 模型文本；最多 4 张图、5 分钟 | 免审 |
| `sleep` | `seconds`（1–900） | 等待 | 免审 |
| `callback` | `action`（list / create / update / delete / enable / disable / run）、`id?`、`title?`、`kind?`、`schedule?`、`session?`、`app?`、`script?` | 任务清单 / 变更结果；会话任务绑定选定会话（缺省当前会话），归档/换代后失败 | list 免审，其余审批 |

## 五、技能、MCP 与上下文

| 工具 | 参数 | 返回 / 边界 | 默认 |
| --- | --- | --- | --- |
| `load_skill` | `name` | 技能全文 + 目录树 | 免审 |
| `mcp_router` | `action`（mcp_list / tool_list / tool_call）、`server?`、`tool?`、`args?` | 服务器 / 工具 / 调用结果 | 发现免审，调用审批 |
| `trim_context` | 无 | 就地折叠上下文，产出四节摘要 | 免审 |
| `save_app` | `name`、`html?`（新建必填）、`title?`、`description?`、`version?`、`document?`、`backend?`、`icon?`、`callbacks?` | 应用路径；未传字段保持原值，空串/空数组清除 | 审批 |
| `load_app` | `name` | 元数据 + 调用文档 | 免审 |

## 六、审批规则

四档策略在设置页选择，即时生效：

| 档位 | 行为 |
| --- | --- |
| 每次审批 | 除免审名单外全部询问 |
| 黑名单 | 列表内询问，其余放行 |
| 白名单 | 列表内放行，其余询问 |
| 全免审 | 不询问（谨慎使用） |

具体判定：

- 所有 `list` 类动作恒免审：`term_tab list`、`browser_tab list`、`mcp_list`、`tool_list`。
- 命令与路径白名单分别作用于 `terminal` 与文件写入类工具。
- 多媒体按 action 分档：`media:image` / `media:audio` / `media:video` 默认审批，`media:status` 免审；每日配额是审批之外的第二道闸。
- 未登记默认值的工具一律按「需要审批」处理，宁烦不漏。
- 全局策略可以覆盖单工具的默认值。

审批卡出现在时间线里，同时顶栏通知会提醒；切到任何分支都能看到属于那条线的待处理请求。

<figure>
  <img src="../assets/approval.png" alt="时间线里的审批卡" loading="lazy">
  <figcaption>审批卡带着完整参数出现在时间线里：可批可拒，拒绝理由会回给模型</figcaption>
</figure>

## 七、结果多大才会被卸载

超过阈值（默认 4096 字节）的工具结果会被卸载到文件，上下文只保留摘要头、尾（各默认 512 字节，随阈值放宽但封顶 1KB）与绝对路径。豁免：`ask_user`、`task`、`load_skill`、`read_file`（回放工具）。阈值可在设置页调整，上限 1MB。

详见[上下文管理](上下文设计.md)。

---

上一篇：[定时回调](定时回调.md) · 下一篇：[认证与 OpenAPI](认证与openapi.md)
