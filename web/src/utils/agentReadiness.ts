/**
 * Single source of truth for agent readiness in the UI.
 *
 * A model service binding (provider_profile) decides whether an agent is
 * ready. Runtime status (idle / thinking / speaking) only refines the color
 * of a ready agent. An empty provider_profile means "unassigned": the engine
 * may still boot the agent through a legacy partner fallback, but the UI must
 * not present it as ready.
 */
export type ReadinessAgent = {
  status: string
  provider_profile?: string
  name?: string
}

export const UNASSIGNED_SERVICE_LABEL = '未分配模型服务'

/** Return true only when a model service is explicitly bound. */
export function isServiceBound(agent: ReadinessAgent): boolean {
  return !!(agent.provider_profile && agent.provider_profile.trim())
}

export const BOOTING_LABEL = '启动中'

/** DaisyUI classes for the small readiness dot on an agent avatar. */
export function statusDotClass(status: string, serviceBound: boolean): string {
  // A booting runtime is yellow even when a service is bound: the engine has
  // not assembled its provider yet, so the agent cannot take a turn.
  if (status === 'booting') return 'bg-warning animate-pulse'
  if (!serviceBound) return 'bg-warning'
  switch (status) {
    case 'idle': return 'bg-success'
    case 'thinking': return 'bg-warning animate-pulse'
    case 'speaking': return 'bg-info animate-pulse'
    default: return 'bg-base-content/20'
  }
}

/** Tooltip for the avatar readiness dot. */
export function dotTitle(name: string, providerProfile?: string, status?: string): string {
  if (status === 'booting') return `${name}: ${BOOTING_LABEL}`
  return providerProfile && providerProfile.trim()
    ? `${name}: ${providerProfile}`
    : `${name}: ${UNASSIGNED_SERVICE_LABEL}`
}

/** DaisyUI badge class for an agent status badge. */
export function statusBadgeClass(status: string, serviceBound: boolean): string {
  if (status === 'booting') return 'badge-warning'
  if (!serviceBound) return 'badge-warning'
  switch (status) {
    case 'idle': return 'badge-success'
    case 'thinking': return 'badge-warning'
    case 'speaking': return 'badge-info'
    case 'offline': return 'badge-ghost'
    default: return 'badge-ghost'
  }
}

/** Label for an agent status badge. */
export function statusBadgeLabel(status: string, serviceBound: boolean): string {
  if (status === 'booting') return BOOTING_LABEL
  if (!serviceBound) return '未分配服务'
  switch (status) {
    case 'idle': return '空闲'
    case 'thinking': return '思考中'
    case 'speaking': return '发言中'
    case 'offline': return '离线'
    default: return status
  }
}

/** Object-shaped helpers for templates that already hold an agent. */
export function agentDotClass(agent: ReadinessAgent): string {
  return statusDotClass(agent.status, isServiceBound(agent))
}

export function agentDotTitle(agent: ReadinessAgent): string {
  return dotTitle(agent.name ?? '', agent.provider_profile, agent.status)
}
