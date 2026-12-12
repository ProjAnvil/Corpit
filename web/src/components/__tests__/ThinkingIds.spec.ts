import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount } from '@vue/test-utils'
import type { DecisionRecord, DecisionRecordDetail } from '@/types'
import ThinkingFeedCard from '@/components/thinking/ThinkingFeedCard.vue'
import ThinkingDetailPanel from '@/components/thinking/ThinkingDetailPanel.vue'

const writeText = vi.fn().mockResolvedValue(undefined)

beforeEach(() => {
  writeText.mockClear()
  Object.assign(navigator, { clipboard: { writeText } })
})

function record(): DecisionRecord {
  return {
    id: 'dec-01',
    event_id: 'msg-01',
    agent_id: 'agent-01',
    room_id: 'room-01',
    graph_score: 0.5,
    semantic_score: 0.6,
    topic_score: 0.7,
    composite_score: 0.8,
    decision: 'SILENCE',
    monologue_action: 'SILENCE',
    final_action: 'SILENCE',
    reasoning: 'LLM error: 401',
    thinking_text: '',
    created_at: '2026-12-11T20:44:33+08:00',
  }
}

function detail(): DecisionRecordDetail {
  return {
    ...record(),
    trigger_message: {
      id: 'trigger-01',
      sender_id: 'user',
      content: 'say something',
      type: 'text',
      created_at: '2026-12-11T20:44:30+08:00',
    },
  }
}

describe('ThinkingFeedCard identifiers', () => {
  it('renders the decision id and message id', () => {
    const wrapper = mount(ThinkingFeedCard, {
      props: { record: record(), agentName: 'Alice', roomName: 'Dev Room' },
    })
    expect(wrapper.text()).toContain('dec-01')
    expect(wrapper.text()).toContain('msg-01')
  })

  it('copies the decision id without selecting the card', async () => {
    const wrapper = mount(ThinkingFeedCard, {
      props: { record: record(), agentName: 'Alice', roomName: 'Dev Room' },
    })
    const buttons = wrapper.findAll('button[title="复制决策 ID"]')
    expect(buttons).toHaveLength(1)
    await buttons[0]!.trigger('click')
    expect(writeText).toHaveBeenCalledWith('dec-01')
    expect(wrapper.emitted('click')).toBeUndefined()
  })

  it('copies the message id', async () => {
    const wrapper = mount(ThinkingFeedCard, {
      props: { record: record(), agentName: 'Alice', roomName: 'Dev Room' },
    })
    const buttons = wrapper.findAll('button[title="复制消息 ID"]')
    expect(buttons).toHaveLength(1)
    await buttons[0]!.trigger('click')
    expect(writeText).toHaveBeenCalledWith('msg-01')
  })
})

describe('ThinkingDetailPanel identifiers', () => {
  const baseProps = {
    record: detail(),
    loading: false,
    agentName: () => 'Alice',
    roomName: () => 'Dev Room',
  }

  it('shows all identifiers including the trigger message id', () => {
    const wrapper = mount(ThinkingDetailPanel, { props: baseProps })
    expect(wrapper.text()).toContain('dec-01')
    expect(wrapper.text()).toContain('msg-01')
    expect(wrapper.text()).toContain('trigger-01')
    expect(wrapper.text()).toContain('agent-01')
    expect(wrapper.text()).toContain('room-01')
  })

  it('copies the decision id and the trigger message id', async () => {
    const wrapper = mount(ThinkingDetailPanel, { props: baseProps })
    const decisionButton = wrapper.findAll('button[title="复制 决策 ID"]')
    const triggerButton = wrapper.findAll('button[title="复制 触发消息 ID"]')
    expect(decisionButton).toHaveLength(1)
    expect(triggerButton).toHaveLength(1)
    await decisionButton[0]!.trigger('click')
    await triggerButton[0]!.trigger('click')
    expect(writeText).toHaveBeenCalledWith('dec-01')
    expect(writeText).toHaveBeenCalledWith('trigger-01')
  })
})
