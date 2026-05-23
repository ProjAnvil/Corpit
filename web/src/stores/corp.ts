import { ref } from 'vue'
import { defineStore } from 'pinia'
import type { Corp, Agent, Department } from '@/types'
import { getCorp, listAgents, listDepartments, pauseCorp, resumeCorp } from '@/api/client'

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

  async function fetchAgents() {
    try {
      const res = await listAgents(undefined, 200)
      agents.value = res.items ?? []
    } catch (e) {
      error.value = (e as Error).message
    }
  }

  async function fetchDepartments() {
    try {
      const res = await listDepartments()
      departments.value = res.departments
    } catch (e) {
      error.value = (e as Error).message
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
    pause,
    resume,
    getAgent,
    agentName,
  }
})
