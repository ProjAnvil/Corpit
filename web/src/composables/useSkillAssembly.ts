import { ref, type Ref } from 'vue'
import { attachAgentSkill, detachAgentSkill } from '@/api/client'
import type { AgentSkillAttachment, SkillLibraryItem } from '@/types'
import { useToastStore } from '@/stores/toast'

/**
 * Skill assembly operations with optimistic updates (DSN_39 appendix §5.3).
 *
 * The translator is injected by the caller (components pass
 * `useI18n().t`-compatible function) so this composable stays unit-testable
 * without an i18n context. Toasts are emitted here so components never
 * inline user-facing copy.
 */
export function useSkillAssembly(
  agent: Ref<{ id: string; name: string } | null>,
  installed: Ref<AgentSkillAttachment[]>,
  t: (key: string, params?: Record<string, unknown>) => string,
) {
  const pendingNames = ref<string[]>([])
  const toast = useToastStore()

  function toastPush(message: string, type: 'info' | 'success' | 'error') {
    toast.push(message, type)
  }

  /** Assemble a library skill onto the selected agent (optimistic). */
  async function attach(skill: SkillLibraryItem): Promise<void> {
    const target = agent.value
    if (!target) return
    if (installed.value.some((s) => s.name === skill.name)) {
      toastPush(t('skills.toast.duplicate', { agent: target.name, skill: skill.name }), 'info')
      return
    }
    const optimistic: AgentSkillAttachment = {
      name: skill.name,
      description: skill.description,
      source: skill.source,
      pinned: false,
      origin: 'human',
    }
    installed.value = [...installed.value, optimistic]
    pendingNames.value = [...pendingNames.value, skill.name]
    try {
      const res = await attachAgentSkill(target.id, skill.name)
      installed.value = res.skills ?? []
      toastPush(t('skills.toast.attached', { agent: target.name, skill: skill.name }), 'success')
    } catch (e) {
      installed.value = installed.value.filter((s) => s.name !== skill.name)
      toastPush(t('skills.toast.attachFailed', { reason: (e as Error).message }), 'error')
    } finally {
      pendingNames.value = pendingNames.value.filter((n) => n !== skill.name)
    }
  }

  /** Detach a skill from the selected agent (optimistic, rolls back on failure). */
  async function detach(name: string): Promise<void> {
    const target = agent.value
    if (!target) return
    const snapshot = installed.value
    const hit = snapshot.find((s) => s.name === name)
    if (!hit) return
    installed.value = snapshot.filter((s) => s.name !== name)
    try {
      const res = await detachAgentSkill(target.id, name)
      installed.value = res.skills ?? []
      toastPush(t('skills.toast.detached', { agent: target.name, skill: name }), 'success')
    } catch (e) {
      installed.value = snapshot
      const reason = (e as Error).message
      if (reason.includes('不可拆卸')) {
        toastPush(t('skills.toast.pinnedDenied'), 'error')
      } else {
        toastPush(t('skills.toast.detachFailed', { reason }), 'error')
      }
    }
  }

  return { pendingNames, attach, detach }
}
