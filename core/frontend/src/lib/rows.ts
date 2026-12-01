/*
时间线的行组装（主时间线与分身抽屉共用）：user 块独立成行，其余并入其后的回复组，组 key 用前置 user 块 uid（组内增删不换 key，流式不抖）。
trim / archive 是上下文边界，独立成行，方便时间线从边界处开始懒加载。
*/

import type { Block } from './store.svelte'
import type { TimelineMode } from './timelineMode.svelte'

/* 过程段至少两块才折成一条；单独一个工具/思考照常平铺 */
const STEP_GROUP_MIN = 2

export type ToolBlockB = Extract<Block, { kind: 'tool' }>
export type AssistantB = Extract<Block, { kind: 'assistant' }>
export type StepB = ToolBlockB | AssistantB
/* steps = 折叠条；segs 是它展开后的二级段（纯工具段平铺，带思考的极简段落到标准形态），
   里面只会出现工具与思考块 */
export type StepSeg = { type: 'one'; b: StepB } | { type: 'steps'; blocks: StepB[]; segs: StepSeg[] }
export type Seg = { type: 'one'; b: Block } | { type: 'steps'; blocks: StepB[]; segs: StepSeg[] }
export type Row =
  | { kind: 'leader'; key: 'L'; segs: Seg[] }
  | { kind: 'user'; key: string; b: Extract<Block, { kind: 'user' }> }
  | { kind: 'marker'; key: string; b: Extract<Block, { kind: 'trim' | 'archive' }> }
  | { kind: 'group'; key: string; segs: Seg[] }

const flat = (blocks: StepB[]): StepSeg[] => blocks.map((b) => ({ type: 'one', b }))

/* 极简段展开 = 标准形态：思考回 details、连续 ≥2 个工具再折一层子组 */
function splitStandard(blocks: StepB[]): StepSeg[] {
  const out: StepSeg[] = []
  let tools: ToolBlockB[] = []
  const flush = () => {
    if (tools.length >= STEP_GROUP_MIN) out.push({ type: 'steps', blocks: tools, segs: flat(tools) })
    else for (const b of tools) out.push({ type: 'one', b })
    tools = []
  }
  for (const b of blocks) {
    if (b.kind === 'tool') tools.push(b)
    else {
      flush()
      out.push({ type: 'one', b })
    }
  }
  flush()
  return out
}

/* 过程段按渲染方案分：standard 只收连续工具调用；minimal 连没有正文的
   思考块一起收，正文一到即独立成卡；full 不成段，逐个工具平铺 */
export function buildRows(blocks: Block[], mode: TimelineMode): Row[] {
  const out: Row[] = []
  let segs: Seg[] = []
  let run: StepB[] = []
  let curKey = 'L'
  const flushRun = () => {
    if (run.length >= STEP_GROUP_MIN) {
      const nested = mode === 'minimal' && run.some((b) => b.kind === 'assistant')
      segs.push({ type: 'steps', blocks: run, segs: nested ? splitStandard(run) : flat(run) })
    } else {
      for (const b of run) segs.push({ type: 'one', b })
    }
    run = []
  }
  const flushGroup = () => {
    flushRun()
    if (!segs.length) return
    if (curKey === 'L') out.push({ kind: 'leader', key: 'L', segs })
    else out.push({ kind: 'group', key: 'g' + curKey, segs })
    segs = []
  }
  for (const b of blocks) {
    if (b.kind === 'user') {
      flushGroup()
      out.push({ kind: 'user', key: 'u' + b.uid, b })
      curKey = String(b.uid)
    } else if (b.kind === 'trim' || b.kind === 'archive') {
      flushGroup()
      out.push({ kind: 'marker', key: 'm' + b.uid, b })
      curKey = 'm' + b.uid
    } else if (b.kind === 'tool') {
      // 被分身入口卡接管的 task 工具卡不参与组装
      if (b.hidden) continue
      // 记忆变更卡常显：不折进过程段，避免 diff 被"N 个工具调用"盖住
      if (b.name === 'memory') {
        flushRun()
        segs.push({ type: 'one', b })
      } else if (mode === 'full') {
        segs.push({ type: 'one', b })
      } else {
        run.push(b)
      }
    } else if (mode === 'minimal' && b.kind === 'assistant' && !b.text.trim()) {
      // 纯思考（含流式中）并入过程段；流式转到正文时 text 非空，重算即独立
      run.push(b)
    } else {
      flushRun()
      segs.push({ type: 'one', b })
    }
  }
  flushGroup()
  return out
}
