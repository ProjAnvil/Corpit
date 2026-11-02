import { describe, it, expect } from 'vitest'
import { mount } from '@vue/test-utils'
import MentionDropdown from '../MentionDropdown.vue'
import type { Agent } from '@/types'

function makeAgent(overrides: Partial<Agent> = {}): Agent {
  return {
    id: overrides.id ?? 'a1',
    name: overrides.name ?? 'Alice',
    role: overrides.role ?? 'engineer',
    level: '',
    dept_id: '',
    provider: '',
    model: '',
    status: 'idle',
    created_at: '',
    ...overrides,
  }
}

describe('MentionDropdown', () => {
  const agents = [
    makeAgent({ id: 'a1', name: 'Alice', role: 'engineer' }),
    makeAgent({ id: 'a2', name: 'Bob', role: 'ceo' }),
    makeAgent({ id: 'a3', name: 'Charlie', role: 'designer' }),
  ]

  it('is hidden when visible is false', () => {
    const wrapper = mount(MentionDropdown, {
      props: { agents, query: '', visible: false },
    })
    expect(wrapper.find('[ref="listRef"]').exists()).toBe(false)
    expect(wrapper.html()).not.toContain('Alice')
  })

  it('shows all agents when visible with empty query', () => {
    const wrapper = mount(MentionDropdown, {
      props: { agents, query: '', visible: true },
    })
    expect(wrapper.text()).toContain('Alice')
    expect(wrapper.text()).toContain('Bob')
    expect(wrapper.text()).toContain('Charlie')
  })

  it('filters agents by name', () => {
    const wrapper = mount(MentionDropdown, {
      props: { agents, query: 'ali', visible: true },
    })
    expect(wrapper.text()).toContain('Alice')
    expect(wrapper.text()).not.toContain('Bob')
    expect(wrapper.text()).not.toContain('Charlie')
  })

  it('filters agents by role', () => {
    const wrapper = mount(MentionDropdown, {
      props: { agents, query: 'ceo', visible: true },
    })
    expect(wrapper.text()).not.toContain('Alice')
    expect(wrapper.text()).toContain('Bob')
  })

  it('is case-insensitive', () => {
    const wrapper = mount(MentionDropdown, {
      props: { agents, query: 'ALICE', visible: true },
    })
    expect(wrapper.text()).toContain('Alice')
  })

  it('hides when no agents match', () => {
    const wrapper = mount(MentionDropdown, {
      props: { agents, query: 'zzz-no-match', visible: true },
    })
    // Should not render the dropdown at all since filtered.length === 0
    expect(wrapper.text()).not.toContain('Alice')
  })

  it('emits "select" on click', async () => {
    const wrapper = mount(MentionDropdown, {
      props: { agents, query: '', visible: true },
    })
    const items = wrapper.findAll('[data-active]')
    expect(items.length).toBe(3)
    await items[1]!.trigger('mousedown')
    const selectEvents = wrapper.emitted('select')
    expect(selectEvents).toBeTruthy()
    expect(selectEvents![0]![0]).toEqual(agents[1])
  })

  it('highlights first item by default', () => {
    const wrapper = mount(MentionDropdown, {
      props: { agents, query: '', visible: true },
    })
    const items = wrapper.findAll('[data-active]')
    expect(items[0]!.attributes('data-active')).toBe('true')
    expect(items[1]!.attributes('data-active')).toBe('false')
  })

  describe('keyboard navigation', () => {
    it('moveDown cycles through items', async () => {
      const wrapper = mount(MentionDropdown, {
        props: { agents, query: '', visible: true },
      })
      const vm = wrapper.vm as any

      expect(wrapper.findAll('[data-active]')[0]!.attributes('data-active')).toBe('true')

      vm.moveDown()
      await wrapper.vm.$nextTick()
      expect(wrapper.findAll('[data-active]')[1]!.attributes('data-active')).toBe('true')

      vm.moveDown()
      await wrapper.vm.$nextTick()
      expect(wrapper.findAll('[data-active]')[2]!.attributes('data-active')).toBe('true')

      // Wrap around
      vm.moveDown()
      await wrapper.vm.$nextTick()
      expect(wrapper.findAll('[data-active]')[0]!.attributes('data-active')).toBe('true')
    })

    it('moveUp cycles through items in reverse', async () => {
      const wrapper = mount(MentionDropdown, {
        props: { agents, query: '', visible: true },
      })
      const vm = wrapper.vm as any

      // From first, moveUp should wrap to last
      vm.moveUp()
      await wrapper.vm.$nextTick()
      expect(wrapper.findAll('[data-active]')[2]!.attributes('data-active')).toBe('true')
    })

    it('confirm emits select with active agent', () => {
      const wrapper = mount(MentionDropdown, {
        props: { agents, query: '', visible: true },
      })
      const vm = wrapper.vm as any

      vm.confirm()
      const selectEvents = wrapper.emitted('select')
      expect(selectEvents).toBeTruthy()
      expect(selectEvents![0]![0]).toEqual(agents[0])
    })

    it('moveDown/moveUp are no-ops with empty filtered list', () => {
      const wrapper = mount(MentionDropdown, {
        props: { agents, query: 'zzz-no-match', visible: true },
      })
      const vm = wrapper.vm as any
      // Should not throw
      vm.moveDown()
      vm.moveUp()
    })

    it('confirm is no-op with empty filtered list', () => {
      const wrapper = mount(MentionDropdown, {
        props: { agents, query: 'zzz-no-match', visible: true },
      })
      const vm = wrapper.vm as any
      vm.confirm()
      expect(wrapper.emitted('select')).toBeUndefined()
    })
  })

  it('resets activeIndex when query changes', async () => {
    const wrapper = mount(MentionDropdown, {
      props: { agents, query: '', visible: true },
    })
    const vm = wrapper.vm as any
    vm.moveDown() // activeIndex = 1

    await wrapper.setProps({ query: 'a' })
    await wrapper.vm.$nextTick()
    // activeIndex should have reset back to 0
    const items = wrapper.findAll('[data-active]')
    if (items.length > 0) {
      expect(items[0]!.attributes('data-active')).toBe('true')
    }
  })

  describe('pinyin matching', () => {
    const pinyinAgents = [
      makeAgent({ id: 'a1', name: '设计师小王', role: 'designer' }),
      makeAgent({ id: 'a2', name: 'Alice', role: 'engineer' }),
    ]

    it('filters by full pinyin (sheji matches the designer agent)', () => {
      const wrapper = mount(MentionDropdown, {
        props: { agents: pinyinAgents, query: 'sheji', visible: true },
      })
      expect(wrapper.text()).toContain('设计师小王')
      expect(wrapper.text()).not.toContain('Alice')
    })

    it('filters by initials (jsxw matches the designer agent)', () => {
      const wrapper = mount(MentionDropdown, {
        props: { agents: pinyinAgents, query: 'jsxw', visible: true },
      })
      expect(wrapper.text()).toContain('设计师小王')
      expect(wrapper.text()).not.toContain('Alice')
    })

    it('still matches a raw Chinese name substring', () => {
      const wrapper = mount(MentionDropdown, {
        props: { agents: pinyinAgents, query: '小王', visible: true },
      })
      expect(wrapper.text()).toContain('设计师小王')
      expect(wrapper.text()).not.toContain('Alice')
    })

    it('role matching is preserved', () => {
      const wrapper = mount(MentionDropdown, {
        props: { agents: pinyinAgents, query: 'engineer', visible: true },
      })
      expect(wrapper.text()).not.toContain('设计师小王')
      expect(wrapper.text()).toContain('Alice')
    })
  })
})
