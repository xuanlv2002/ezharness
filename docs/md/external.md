# 工具快查

这是 agent 实际能调用的工具、参数与默认审批速查。工具清单随内核装配生成；这里只记「怎么调、边界在哪」。

基础工具 20 个，另有按配置启用的 `media`、`callback`、`create_openapi_token`，以及会自动追加的 MCP 动态工具。

## 一、文件与终端

| 工具 | 参数 | 返回 / 边界 | 默认 |
| --- | --- | --- | --- |
| `read_file` | `path`、`offset?`、`limit?`、`line_numbers?`、`note?` | 文本或图片；2000 行、20 万字符、图片 8MB；结果末尾附 `<read_file_meta>`（总行数、本次区间、续读 offset） | 免审 |
| `grep` | `pattern`、`path?`、`include?`、`ignore_case?`、`fixed_string?`、`context_lines?`、`max_results?` | `路径:行号: 内容`；跳过 .git/node_modules/dist/build/.next、二进制、非 UTF-8 和超 2MB 文件 | 免审 |
| `write_file` | `path`、`content` | 写入字节数 | 审批；路径白名单内免审 |
| `edit_file` | `path`、`edits[]`（每项 `old_text`、`new_text`、`replace_all?`） | 每处替换次数与行号；整批原子；`old_text` 必须精确匹配（缩进/空行，CRLF/LF 自动归一），不命中就报错；默认要求唯一 | 审批；路径白名单内免审 |
| `terminal` | `command`、`timeout_s?` | stdout + stderr + exit code；默认 600 秒，上限 3600 秒 | 命令白名单内免审，否则审批 |

`read_file` 读到图片时返回图片标记，引擎在下一轮转成图片消息；`note`（看图目的）随图片一起写入。无视觉模型会被拒绝。

## 二、共享终端与浏览器

| 工具 | 参数 | 返回 / 边界 | 默认 |
| --- | --- | --- | --- |
| `term_tab` | `action`（new / list / close）、`name?`、`desc?`、`tabId?` | 终端标签信息 | 审批 |
| `term_action` | `action`（send / read）、`tabId`、`command?`、`lines?` | send 返回前后屏差异；read 返回末尾 N 行（默认 100） | send 命令白名单内免审；read 免审 |
| `browser_tab` | `action`（open / list / select / close）、`url?`、`tabId?` 等 | 标签信息 | 审批 |
| `browser_action` | `action` 七选一、`tabId`、`url?`、`selector?`、`js?`、`note?`、`files?` 等 | 页面文本 / 控制台 / 网络 / 截图路径 | navigate/eval/upload 审批；read/console/network/screenshot 免审 |

`browser_action` 的七个动作：`navigate`、`read`、`eval`、`console`、`network`、`screenshot`、`upload`。点击、输入、滚动都通过 `eval` 完成——没有单独的 `click` / `type` / `scroll`。

### eval 示例

```js
// 点击「保存」按钮
__ezOne('button[data-action="save"]')?.click()

// 读取列表里的所有标题
__ezAll('.item .title').map((el) => el.textContent.trim())
```

`__ezOne` / `__ezAll` 是注入到页面上下文的查询辅助函数。

## 三、多媒体生成

| 工具 | 参数 | 返回 / 边界 | 默认 |
| --- | --- | --- | --- |
| `media` | `action`（image / audio / video / status）、`prompt?`、`negative_prompt?`、`image_size?`、`image?`、`watermark?`、`batch_size?`、`seed?`、`input?`、`voice?`、`format?`、`speed?`、`duration?`、`resolution?`、`ratio?`、`first_frame?`、`last_frame?`、`id?` | 产物绝对路径；未完成给任务 id；status 列最近任务 | image/audio/video 审批，status 免审；另有每日配额 |

图片、语音、视频共用一个 `media` 工具，按 `action` 分派。提交后工具内短等约 15 秒：完成直接返回产物路径，没完成返回任务 id——隔 1–2 分钟用 `action=status` 查一次，不要密轮询。

能力未配置或已关闭时工具仍然存在，调用返回「当前无…能力」的正常结果，模型应如实告知用户，不重试、不硬凑。任务、产物和配额统一在「多媒体」页可见；参数和成本详情先 `load_skill media`，见[多媒体](多媒体.md)。

## 四、编排与记忆

| 工具 | 参数 | 返回 / 边界 | 默认 |
| --- | --- | --- | --- |
| `task` | `task`、`model?` | 分身执行的最终答案 | 免审 |
| `ask_user` | `question`、`options?` | 用户回答；阻塞等待 | 免审 |
| `plan` | `action`（new / update / clear）、`plan?`、`progress?` | 计划面板状态；new 走计划确认卡 | 免审 |
| `memory` | `action`（add / update / remove / project-save / project-remove / project-read）、`target?`、`id?`、`text?` 等 | 待确认操作 JSON；用户在记忆页确认后生效 | 免审 |
| `model_call` | `prompt`、`model?`、`images?` | 模型文本；最多 4 张图、5 分钟 | 免审 |
| `sleep` | `seconds`（1–900） | 等待 | 免审 |
| `callback` | `action`（list / create / update / delete / enable / disable / run）、`id?`、`title?`、`kind?`、`schedule?`、`session?`、`app?`、`script?` | 任务清单 / 变更结果；会话任务绑定选定会话（缺省当前会话），归档或换代后失败 | list 免审，其余审批 |

## 五、技能、应用、MCP 与安全

| 工具 | 参数 | 返回 / 边界 | 默认 |
| --- | --- | --- | --- |
| `load_skill` | `name` | 技能全文 + 目录树 | 免审 |
| `save_app` | `name`、`html?`（新建必填）、`title?`、`description?`、`version?`、`document?`、`backend?`、`icon?`、`callbacks?` | 应用路径；未传字段保持原值，空串/空数组清除 | 审批 |
| `load_app` | `name` | 元数据 + 调用文档 | 免审 |
| `mcp_router` | `action`（mcp_list / tool_list / tool_call）、`server?`、`tool?`、`args?` | 服务器 / 工具 / 调用结果 | 发现免审，调用审批 |
| `trim_context` | 无 | 就地折叠上下文，产出四节摘要 | 免审 |
| `create_openapi_token` | `name?` | 新令牌（供脚本、快应用调用 `/api/open/*`） | 免审 |

## 六、审批规则

四档策略在设置页选择，即时生效：

| 档位 | 行为 |
| --- | --- |
| 每次审批 | 除免审名单外全部询问 |
| 黑名单 | 列表内询问，其余放行 |
| 白名单 | 列表内放行，其余询问 |
| 全免审 | 不询问（谨慎使用） |

判定细节：

- 所有 `list` 类动作恒免审：`term_tab list`、`browser_tab list`、`mcp_list`、`tool_list`、`callback:list`。
- 命令白名单作用于 `terminal` 和 `term_action:send`；路径白名单作用于 `write_file` / `edit_file`。
- 浏览器按动作分档：导航、脚本、上传审批，读取、控制台、网络、截图免审。
- 多媒体按 action 分档：生成类默认审批，查询免审；每日配额是第二道闸。
- 计划 `new` 免审是因为它走单独的计划确认卡；`memory` 提案本身要在记忆页确认，不再叠一层审批。
- 没有登记默认值的工具一律按「需要审批」处理，宁烦不漏。全局策略可以覆盖单工具的默认值。

审批卡出现在时间线里，顶栏通知会同时提醒；切到任何分支都能看到属于那条线的待处理请求。

<figure>
  <img src="../assets/approval.png" alt="时间线里的审批卡" loading="lazy">
  <figcaption>审批卡带着完整参数出现在时间线里：可批可拒，拒绝理由会回给模型</figcaption>
</figure>

## 七、结果多大才会被卸载

超过阈值（默认 4096 字节）的工具结果会卸载到文件，上下文只保留摘要头、尾（各默认 512 字节，随阈值放宽但封顶 1KB）和绝对路径。豁免：`ask_user`、`task`、`load_skill`、`read_file`（回放工具）。阈值可在设置页调整，上限 1MB。

详见[上下文管理](上下文设计.md)。

---

上一篇：[定时回调](定时回调.md) · 下一篇：[认证与 OpenAPI](认证与openapi.md)
