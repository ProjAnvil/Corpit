/**
 * P2 需求6 — 编排模式标签:MODE_LABELS + orchestrationLabel 现居
 * utils/orchestration.ts(最初从已删除的 RoomDetailView.vue 移植),含未知 mode
 * 回退(返回原始字符串)与空值处理(返回 null,头部据此不显示徽章)。
 */
import { describe, it, expect } from 'vitest'
import { MODE_LABELS, orchestrationLabel } from '../orchestration'
import type { ChatOrchestrationMode } from '@/types'

describe('MODE_LABELS', () => {
  it('covers every ChatOrchestrationMode', () => {
    const modes: ChatOrchestrationMode[] = ['freeform', 'sequential', 'concurrent', 'handoff', 'groupchat']
    for (const mode of modes) {
      expect(MODE_LABELS[mode]).toBeTruthy()
    }
  })

  it('keeps the canonical Chinese labels', () => {
    expect(MODE_LABELS.freeform).toBe('自由涌现')
    expect(MODE_LABELS.sequential).toBe('严格链式')
    expect(MODE_LABELS.concurrent).toBe('并发扇出')
    expect(MODE_LABELS.handoff).toBe('社交转交')
    expect(MODE_LABELS.groupchat).toBe('编排主导')
  })
})

describe('orchestrationLabel', () => {
  it('maps known modes to Chinese labels', () => {
    expect(orchestrationLabel('freeform')).toBe('自由涌现')
    expect(orchestrationLabel('handoff')).toBe('社交转交')
  })

  it('falls back to the raw string for unknown modes', () => {
    expect(orchestrationLabel('turbo' as ChatOrchestrationMode)).toBe('turbo')
  })

  it('returns null for missing / empty values (badge hidden)', () => {
    expect(orchestrationLabel(undefined)).toBeNull()
    expect(orchestrationLabel('')).toBeNull()
    expect(orchestrationLabel(null as unknown as string)).toBeNull()
  })
})
