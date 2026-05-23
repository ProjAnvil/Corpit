import { ref } from 'vue'

// Shared reactive state for sidebar ↔ AgentsView communication
const showCreateModal = ref(false)
const batchDeleteMode = ref(false)
const selectedForDelete = ref<Set<string>>(new Set())

export function useAgentActions() {
  function openCreate() {
    showCreateModal.value = true
  }

  function closeCreate() {
    showCreateModal.value = false
  }

  function enterBatchDelete() {
    batchDeleteMode.value = true
    selectedForDelete.value = new Set()
  }

  function exitBatchDelete() {
    batchDeleteMode.value = false
    selectedForDelete.value = new Set()
  }

  function toggleSelect(agentId: string) {
    const s = new Set(selectedForDelete.value)
    if (s.has(agentId)) {
      s.delete(agentId)
    } else {
      s.add(agentId)
    }
    selectedForDelete.value = s
  }

  return {
    showCreateModal,
    batchDeleteMode,
    selectedForDelete,
    openCreate,
    closeCreate,
    enterBatchDelete,
    exitBatchDelete,
    toggleSelect,
  }
}
