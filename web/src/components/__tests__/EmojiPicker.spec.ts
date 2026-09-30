import { describe, it, expect } from 'vitest'
import { mount } from '@vue/test-utils'
import EmojiPicker from '../EmojiPicker.vue'

describe('EmojiPicker', () => {
  it('renders the component', () => {
    const wrapper = mount(EmojiPicker)
    expect(wrapper.find('.bg-base-100').exists()).toBe(true)
  })

  it('displays emoji grid', () => {
    const wrapper = mount(EmojiPicker)
    const buttons = wrapper.findAll('.grid button')
    expect(buttons.length).toBeGreaterThan(0)
  })

  it('emits "select" when an emoji is clicked', async () => {
    const wrapper = mount(EmojiPicker)
    const firstEmoji = wrapper.find('.grid button')
    await firstEmoji.trigger('click')
    expect(wrapper.emitted('select')).toBeTruthy()
    expect(wrapper.emitted('select')![0]).toBeTruthy()
  })

  it('switches categories when category button is clicked', async () => {
    const wrapper = mount(EmojiPicker)
    // Get initial emoji list
    const initialEmojis = wrapper.findAll('.grid button').map((b) => b.text())

    // Click on second category tab
    const categoryButtons = wrapper.findAll('.border-b button')
    expect(categoryButtons.length).toBeGreaterThan(1)
    await categoryButtons[1]!.trigger('click')

    // Emojis should change
    const newEmojis = wrapper.findAll('.grid button').map((b) => b.text())
    // The sets should differ (different category)
    expect(newEmojis).not.toEqual(initialEmojis)
  })

  it('shows all emojis when searching', async () => {
    const wrapper = mount(EmojiPicker)
    const searchInput = wrapper.find('input[type="text"]')
    await searchInput.setValue('test')

    // When searching, all categories are flattened
    const buttons = wrapper.findAll('.grid button')
    expect(buttons.length).toBeGreaterThan(20) // Should show many emojis
  })

  it('highlights active category', async () => {
    const wrapper = mount(EmojiPicker)
    const categoryButtons = wrapper.findAll('.border-b button')
    expect(categoryButtons.length).toBeGreaterThan(1)

    // First category should be active by default
    expect(categoryButtons[0]!.classes()).toContain('text-primary')

    // Click second category
    await categoryButtons[1]!.trigger('click')
    expect(categoryButtons[1]!.classes()).toContain('text-primary')
    expect(categoryButtons[0]!.classes()).not.toContain('text-primary')
  })

  it('clears search when switching category', async () => {
    const wrapper = mount(EmojiPicker)
    const searchInput = wrapper.find('input[type="text"]')
    await searchInput.setValue('test')

    const categoryButtons = wrapper.findAll('.border-b button')
    await categoryButtons[2]!.trigger('click')

    expect((searchInput.element as HTMLInputElement).value).toBe('')
  })
})
