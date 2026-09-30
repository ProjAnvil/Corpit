import { ref, type Ref } from 'vue'
import { updateAgentSettings } from '@/api/client'
import { useToastStore } from '@/stores/toast'

/**
 * MCP assembly operations with optimistic updates (DSN_40 appendix §3).
 * Unlike skills (per-item endpoints), MCP assembly round-trips the whole
 * mcp_services list through PUT /agents/:id/settings — every mutation sends
 * the full group and rolls back to a snapshot on failure. allow_all_mcp is
 * a separate boolean toggle with its own snapshot rollback.
 */
export function useMcpAssembly(
  agent: Ref<{ id: string; name: string } | null>,
  mcpServices: Ref<string[]>,
  allowAll: Ref<boolean>,
  t: (key: string, params?: Record<string, unknown>) => string,
) {
  const pendingIds = ref<string[]>([])
  const allowAllPending = ref(false)
  const toast = useToastStore()

  function push(message: string, type: 'info' | 'success' | 'error') {
    toast.push(message, type)
  }

  async function persist(nextServices: string[], nextAllowAll: boolean): Promise<boolean> {
    const target = agent.value
    if (!target) return false
    try {
      await updateAgentSettings(target.id, {
        mcp_services: nextServices,
        allow_all_mcp: nextAllowAll,
      })
      return true
    } catch (e) {
      push(t('skills.toast.attachFailed', { reason: (e as Error).message }), 'error')
      return false
    }
  }

  /** Assemble a service onto the selected agent (optimistic, group snapshot rollback). */
  async function attachService(name: string): Promise<void> {
    const target = agent.value
    if (!target) return
    if (mcpServices.value.includes(name)) {
      push(t('mcp.toast.duplicate', { agent: target.name, service: name }), 'info')
      return
    }
    const snapshot = [...mcpServices.value]
    const next = [...snapshot, name]
    mcpServices.value = next
    pendingIds.value = [...pendingIds.value, name]
    try {
      if (await persist(next, allowAll.value)) {
        push(t('mcp.toast.attached', { agent: target.name, service: name }), 'success')
      } else {
        mcpServices.value = snapshot
      }
    } finally {
      pendingIds.value = pendingIds.value.filter((n) => n !== name)
    }
  }

  /** Detach a service (optimistic, group snapshot rollback). */
  async function detachService(name: string): Promise<void> {
    const target = agent.value
    if (!target) return
    const snapshot = [...mcpServices.value]
    if (!snapshot.includes(name)) return
    const next = snapshot.filter((n) => n !== name)
    mcpServices.value = next
    if (!(await persist(next, allowAll.value))) {
      mcpServices.value = snapshot
      return
    }
    push(t('mcp.toast.detached', { agent: target.name, service: name }), 'success')
  }

  /** Toggle the allow-all switch (optimistic, boolean snapshot rollback). */
  async function setAllowAll(v: boolean): Promise<void> {
    const target = agent.value
    if (!target || allowAllPending.value) return
    const snapshot = allowAll.value
    allowAll.value = v
    allowAllPending.value = true
    try {
      if (await persist([...mcpServices.value], v)) {
        if (v) {
          push(t('mcp.toast.allowAllOn', { agent: target.name }), 'success')
        } else if (mcpServices.value.length > 0) {
          push(t('mcp.toast.allowAllOff', { agent: target.name, n: mcpServices.value.length }), 'success')
        } else {
          push(t('mcp.toast.allowAllOffEmpty', { agent: target.name }), 'success')
        }
      } else {
        allowAll.value = snapshot
      }
    } finally {
      allowAllPending.value = false
    }
  }

  return { pendingIds, allowAllPending, attachService, detachService, setAllowAll }
}
