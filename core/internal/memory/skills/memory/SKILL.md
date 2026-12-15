---
name: memory
description: 长期记忆 memory 工具的使用手册——什么时候写 user/soul/项目记忆、怎么写、待确认流程与排错
---

# 长期记忆（memory）

记忆只能用 `memory` 工具读写；不可用文件工具读写 `memory/` 下任何文件。当前条目与项目索引见系统提示的 `guide-memory` 段。

## 什么时候用

| 情形 | 走向 |
| --- | --- |
| 用户透露偏好、背景、长期约定（称呼、语言、工作习惯） | `action=add, target=user` |
| 用户对 agent 自己提出要求（性格、表达方式、协作原则） | `action=add, target=soul` |
| 某个项目的约束、坑点、决策（围绕明确项目的具体记忆） | `action=project-save`（name/description/content，id 缺省由 name 生成） |
| 已有条目过时/被用户纠正 | `action=update`（带 id）或 `action=remove` |
| 只是这次会话的临时上下文、一次性的中间结果 | 不写记忆 |

判据：这条信息下次会话还用得上吗？用得上才写；宁精勿杂。项目相关硬性约束写项目记忆（project-*），不写进 soul。

## 写法

- 条目（user/soul）：`action=add|update|remove`，`target=user|soul`；`update`/`remove` 必须带 `id`（id 见 `guide-memory` 段的 `[u3]`/`[s1]` 标注）。
- 一条一事、一句话写清（含必要背景）；不要流水账。
- 项目：`action=project-save` 带 `name` + `description`（名称与描述默认进索引） + `content`（全文，写坑点/约束/决策）；读全文用 `action=project-read`。
- 删除项目：`action=project-remove`（带 id）。

## 待确认流程

- 提交的变更先存待确认区，**用户在通知栏确认后才生效**（取消即丢弃），工具立即返回。
- 同一条信息不要重复提交；生效与否以下一轮 `<resource_change>` 为准。
- `project-read` 不需确认直接返回。

## 排错

| 症状 | 处置 |
| --- | --- |
| 提交后记忆没变 | 等用户确认；下一轮看 `<resource_change>` 是否出现变更条目 |
| update/remove 报找不到 | 核对 id 与 target（user/soul 两份 id 各自编号，见 guide-memory） |
| 用户要删某条 | `action=remove` 带 id，同样需用户确认 |
