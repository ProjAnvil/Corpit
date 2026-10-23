import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { setActivePinia, createPinia } from 'pinia'
import CreateCorpDialog from '../CreateCorpDialog.vue'
import type { CorpTemplate } from '@/types'

// Whole-module mock — but keep the real implementations available so a test can
// drive `request()` itself (see the 400-envelope case below).
vi.mock('@/api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/client')>()
  // Anything this test does not stub explicitly becomes a vi.fn() instead
  // of the real client: a missed stub then fails loudly rather than
  // firing a real request that the store may swallow.
  const auto = Object.fromEntries(Object.keys(actual).map((k) => [k, vi.fn()]))
  return {
    ...auto,

    listCorpTemplates: vi.fn(),
    createCorp: vi.fn(),

  }
})

import { listCorpTemplates, createCorp } from '@/api/client'

/** The five templates GET /corp-templates actually serves (internal/templates/corps). */
const TEMPLATES: CorpTemplate[] = [
  {
    id: 'it-studio',
    name: '软件工作室',
    mission: '以 AI 驱动的精英团队，高效交付卓越的软件产品',
    summary: '适合软件产品、微 SaaS 与外包交付。交付物是代码、测试与设计稿。',
    departments: 3,
    roles: 16,
    team: 4,
    default: true,
  },
  {
    id: 'game-studio',
    name: '独立游戏工作室',
    mission: '用一支小而精的团队，做出让人记住的独立游戏',
    summary: '适合独立游戏与小游戏研发。交付物是可运行的构建、美术资源与测试报告。',
    departments: 4,
    roles: 12,
    team: 5,
    default: false,
  },
  {
    id: 'content-studio',
    name: '内容工作室',
    mission: '持续产出能留住观众的内容 IP',
    summary: '适合自媒体、短剧、漫画与虚拟偶像运营。交付物是脚本、分镜、成片与发布排期。',
    departments: 4,
    roles: 10,
    team: 5,
    default: false,
  },
  {
    id: 'research-lab',
    name: '研究与咨询机构',
    mission: '用可复核的证据，回答客户不敢下判断的问题',
    summary: '适合行业研究、市场分析与尽职调查。交付物是研究报告、数据附录与结论摘要。',
    departments: 4,
    roles: 9,
    team: 5,
    default: false,
  },
  {
    id: 'growth-agency',
    name: '品牌与增长营销',
    mission: '用可归因的增长动作，把小预算花出大声量',
    summary: '适合品牌咨询、内容营销与投放代运营。交付物是品牌方案、素材包与投放复盘。',
    departments: 4,
    roles: 9,
    team: 5,
    default: false,
  },
]

const NEW_CORP = { id: 'corp-new', name: '星尘科技', mission: '', status: 'running', created_at: '' }

/** The template picker card for a given template name. */
function cardFor(wrapper: ReturnType<typeof mount>, name: string) {
  const card = wrapper.findAll('.cursor-pointer').find((c) => c.text().includes(name))
  expect(card).toBeTruthy()
  return card!
}

function createButton(wrapper: ReturnType<typeof mount>) {
  const btn = wrapper.findAll('button').find((b) => b.text().includes('创建公司'))
  expect(btn).toBeTruthy()
  return btn!
}

async function mountDialog() {
  const wrapper = mount(CreateCorpDialog)
  await flushPromises()
  return wrapper
}

describe('CreateCorpDialog', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    vi.mocked(listCorpTemplates).mockResolvedValue({ templates: TEMPLATES })
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    // The 400 test swaps in the real implementation — drop it again.
    vi.mocked(createCorp).mockReset()
  })

  it('lists all five templates with name and summary', async () => {
    const wrapper = await mountDialog()

    const cards = wrapper.findAll('.cursor-pointer')
    expect(cards).toHaveLength(5)

    for (const t of TEMPLATES) {
      const card = cardFor(wrapper, t.name)
      expect(card.text()).toContain(t.summary)
      expect(card.text()).toContain(`${t.departments} 个部门`)
    }
  })

  it('preselects the default template and fills its mission', async () => {
    const wrapper = await mountDialog()

    expect(cardFor(wrapper, '软件工作室').classes().some((c) => c.includes('border-primary'))).toBe(true)
    expect(cardFor(wrapper, '软件工作室').text()).toContain('默认')
    expect(cardFor(wrapper, '独立游戏工作室').classes().some((c) => c.includes('border-primary'))).toBe(false)

    const mission = wrapper.find('textarea')
    expect((mission.element as HTMLTextAreaElement).value).toBe(TEMPLATES[0]!.mission)
  })

  it('shows a validation error and does not call createCorp when the name is empty', async () => {
    const wrapper = await mountDialog()

    await createButton(wrapper).trigger('click')

    expect(wrapper.text()).toContain('请输入公司名称')
    expect(createCorp).not.toHaveBeenCalled()
  })

  it('creates the corp with the selected template_id', async () => {
    vi.mocked(createCorp).mockResolvedValue(NEW_CORP)
    const wrapper = await mountDialog()

    await wrapper.find('input[type="text"]').setValue('星尘游戏')
    await cardFor(wrapper, '独立游戏工作室').trigger('click')
    expect((wrapper.find('textarea').element as HTMLTextAreaElement).value).toBe(
      '用一支小而精的团队，做出让人记住的独立游戏',
    )

    await createButton(wrapper).trigger('click')

    await vi.waitFor(() => {
      expect(createCorp).toHaveBeenCalledTimes(1)
    })
    expect(createCorp).toHaveBeenCalledWith({
      name: '星尘游戏',
      mission: '用一支小而精的团队，做出让人记住的独立游戏',
      template_id: 'game-studio',
    })
  })

  it('shows the backend error when creation fails', async () => {
    vi.mocked(createCorp).mockRejectedValue(new Error('unknown template_id: nope'))
    const wrapper = await mountDialog()

    await wrapper.find('input[type="text"]').setValue('星尘科技')
    await createButton(wrapper).trigger('click')

    await vi.waitFor(() => {
      expect(wrapper.text()).toContain('unknown template_id: nope')
    })
    expect(wrapper.emitted('created')).toBeFalsy()
  })

  it('emits created with the new corp id and then closes', async () => {
    vi.mocked(createCorp).mockResolvedValue(NEW_CORP)
    const wrapper = await mountDialog()

    await wrapper.find('input[type="text"]').setValue('星尘科技')
    await createButton(wrapper).trigger('click')

    await vi.waitFor(() => {
      expect(wrapper.emitted('created')).toBeTruthy()
    })
    expect(wrapper.emitted('created')![0]![0]).toBe('corp-new')
    expect(wrapper.emitted('close')).toBeTruthy()
  })

  it('emits close when cancel is clicked', async () => {
    const wrapper = await mountDialog()

    const cancelBtn = wrapper.findAll('button').find((b) => b.text() === '取消')
    expect(cancelBtn).toBeTruthy()
    await cancelBtn!.trigger('click')

    expect(wrapper.emitted('close')).toBeTruthy()
  })

  it('keeps a hand-edited mission when the selected card is clicked again', async () => {
    const wrapper = await mountDialog()

    await wrapper.find('textarea').setValue('我们自己写的使命')
    await cardFor(wrapper, '软件工作室').trigger('click')

    expect((wrapper.find('textarea').element as HTMLTextAreaElement).value).toBe('我们自己写的使命')
  })

  it('exposes template cards as focusable radios (keyboard + screen reader)', async () => {
    const wrapper = await mountDialog()

    const selected = cardFor(wrapper, '软件工作室')
    const other = cardFor(wrapper, '独立游戏工作室')

    for (const card of [selected, other]) {
      expect((card.element as HTMLElement).tagName).toBe('BUTTON')
      expect(card.attributes('role')).toBe('radio')
      expect((card.element as HTMLElement).tabIndex).toBe(0)
    }
    expect(selected.attributes('aria-checked')).toBe('true')
    expect(other.attributes('aria-checked')).toBe('false')
    expect(wrapper.find('[role="radiogroup"]').exists()).toBe(true)
  })

  it('closes on Escape', async () => {
    const wrapper = await mountDialog()

    await wrapper.find('dialog').trigger('keydown', { key: 'Escape' })

    expect(wrapper.emitted('close')).toBeTruthy()
  })

  it('blocks creation and explains why when the template list fails to load', async () => {
    vi.mocked(listCorpTemplates).mockRejectedValue(new Error('HTTP 500'))
    const wrapper = await mountDialog()

    expect(wrapper.text()).toContain('模板列表加载失败')
    expect(wrapper.text()).toContain('HTTP 500')
    expect(createButton(wrapper).attributes('disabled')).toBeDefined()
  })

  it('surfaces the backend message from a real 400 error envelope', async () => {
    // Drive the unmocked client (`request()` unwraps {error:{message}}) instead
    // of throwing a hand-made Error, so the envelope path is covered end to end.
    const actual = await vi.importActual<typeof import('@/api/client')>('@/api/client')
    vi.mocked(createCorp).mockImplementation(actual.createCorp)
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue({
        ok: false,
        status: 400,
        json: () => Promise.resolve({ error: { message: 'unknown template_id: nope' } }),
      }),
    )

    const wrapper = await mountDialog()
    await wrapper.find('input[type="text"]').setValue('星尘科技')
    await createButton(wrapper).trigger('click')

    await vi.waitFor(() => {
      expect(wrapper.text()).toContain('unknown template_id: nope')
    })
    expect(wrapper.emitted('created')).toBeFalsy()
  })
})
