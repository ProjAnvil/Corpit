import { ref } from 'vue'
import { defineStore } from 'pinia'
import type { Corp, Agent, Department } from '@/types'
import {
  getCorp,
  listAgents,
  listDepartments,
  pauseCorp,
  resumeCorp,
  createCorp as createCorpApi,
  switchCorp as switchCorpApi,
} from '@/api/client'

export const useCorpStore = defineStore('corp', () => {
  const corp = ref<Corp | null>(null)
  const agents = ref<Agent[]>([])
  const departments = ref<Department[]>([])
  const loading = ref(false)
  const error = ref<string | null>(null)

  async function fetchCorp() {
    try {
      corp.value = await getCorp()
    } catch (e) {
      error.value = (e as Error).message
    }
  }

  /**
   * `rethrow` is for callers that must not render a half-refreshed state
   * (switchCorp): a failure there means `agents` still holds the previous
   * corp's people, which is worse than an unresolved promise.
   */
  async function fetchAgents(rethrow = false) {
    try {
      const res = await listAgents(undefined, 200)
      agents.value = res.items ?? []
    } catch (e) {
      error.value = (e as Error).message
      if (rethrow) throw e
    }
  }

  async function fetchDepartments(rethrow = false) {
    try {
      const res = await listDepartments()
      departments.value = res.departments
    } catch (e) {
      error.value = (e as Error).message
      if (rethrow) throw e
    }
  }

  async function loadAll() {
    loading.value = true
    error.value = null
    await Promise.all([fetchCorp(), fetchAgents(), fetchDepartments()])
    loading.value = false
  }

  async function pause() {
    await pauseCorp()
    if (corp.value) corp.value.status = 'paused'
  }

  async function resume() {
    await resumeCorp()
    if (corp.value) corp.value.status = 'running'
  }

  /**
   * Create a company from a template. Throws on failure so the dialog can
   * surface the backend message; `corp.value` is left untouched (the caller
   * decides whether to switch into the new corp).
   */
  async function createCorp(
    name: string,
    mission: string,
    templateId?: string,
  ): Promise<Corp> {
    try {
      return await createCorpApi({ name, mission, template_id: templateId })
    } catch (e) {
      error.value = (e as Error).message
      throw e
    }
  }

  /**
   * Switch the active corp, then refresh the org tree (agents + departments)
   * so the UI reflects the new company rather than the previous one.
   *
   * Resolves only when both the switch *and* the org refresh succeed: the
   * switch itself is already committed server-side, so on a refresh failure we
   * drop the stale org tree (otherwise the new corp would be rendered with the
   * old corp's people) and rethrow — the caller has to tell the user the
   * corp exists but the switch is incomplete, never "success".
   */
  async function switchCorp(corpId: string): Promise<Corp> {
    let next: Corp
    try {
      next = await switchCorpApi(corpId)
      corp.value = next
    } catch (e) {
      error.value = (e as Error).message
      throw e
    }
    try {
      await Promise.all([fetchAgents(true), fetchDepartments(true)])
    } catch (e) {
      agents.value = []
      departments.value = []
      throw e
    }
    return next
  }

  function getAgent(id: string): Agent | undefined {
    return agents.value.find((a) => a.id === id)
  }

  function agentName(id: string): string {
    if (id === 'user' || id === 'system') return id
    return getAgent(id)?.name ?? id.slice(0, 8)
  }

  return {
    corp,
    agents,
    departments,
    loading,
    error,
    fetchCorp,
    fetchAgents,
    fetchDepartments,
    loadAll,
    createCorp,
    switchCorp,
    pause,
    resume,
    getAgent,
    agentName,
  }
})
