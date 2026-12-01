/*
时间线渲染方案的响应式唯一源（设置页三选一）：纯前端显示偏好，落
localStorage——不走后端 settings，免受 agent 重建的 busy 拒绝。
*/
export type TimelineMode = 'standard' | 'minimal' | 'full'

const saved = localStorage.getItem('ez-timeline-mode')
export const timelineMode = $state<{ current: TimelineMode }>({
  current: saved === 'minimal' || saved === 'full' ? saved : 'standard',
})

export function setTimelineMode(m: TimelineMode) {
  timelineMode.current = m
  localStorage.setItem('ez-timeline-mode', m)
}
