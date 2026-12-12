import { describe, it, expect, beforeEach } from 'vitest'
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import type { Agent } from '@/types'
import { useRoomsStore } from '@/stores/rooms'
import { useCorpStore } from '@/stores/corp'
import MembersPanel from '../MembersPanel.vue'

function agent(id: string, providerProfile: string, status = 'idle'): Agent {
  return {
    id,
    name: id,
    role: 'Engineer',
    level: 'IC',
    dept_id: '',
    provider: 'langchain',
    model: 'deepseek-v4-flash',
    status,
    provider_profile: providerProfile,
    created_at: '2026-01-01T00:00:00Z',
  }
}

describe('MembersPanel status dot', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  it('shows a yellow dot for an agent with no bound model service', () => {
    const rooms = useRoomsStore()
    const corp = useCorpStore()
    rooms.members = [{ agent_id: 'unbound', joined_at: '' }]
    corp.agents = [agent('unbound', '')]

    const dots = mount(MembersPanel).findAll('[data-testid="status-dot"]')
    expect(dots).toHaveLength(1)
    expect(dots[0]!.classes()).toContain('bg-warning')
    expect(dots[0]!.classes()).not.toContain('bg-success')
  })

  it('shows a green dot for a bound idle agent', () => {
    const rooms = useRoomsStore()
    const corp = useCorpStore()
    rooms.members = [{ agent_id: 'bound', joined_at: '' }]
    corp.agents = [agent('bound', 'deepseek')]

    const dots = mount(MembersPanel).findAll('[data-testid="status-dot"]')
    expect(dots[0]!.classes()).toContain('bg-success')
  })

  it('keeps the runtime pulse for a bound thinking agent', () => {
    const rooms = useRoomsStore()
    const corp = useCorpStore()
    rooms.members = [{ agent_id: 'bound', joined_at: '' }]
    corp.agents = [agent('bound', 'deepseek', 'thinking')]

    const dots = mount(MembersPanel).findAll('[data-testid="status-dot"]')
    expect(dots[0]!.classes()).toContain('animate-pulse')
  })
})
