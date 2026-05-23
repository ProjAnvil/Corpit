import type { Component } from 'vue'
import {
  Briefcase, Monitor, Landmark, Palette,
  Cog, BarChart3, FolderOpen, Bot, User, Settings,
} from 'lucide-vue-next'

/**
 * A palette of visually distinct colors for agent avatars.
 * Each entry: [bgClass, textClass] using DaisyUI / Tailwind.
 */
const AGENT_COLORS = [
  'bg-primary/20 text-primary',
  'bg-secondary/20 text-secondary',
  'bg-accent/20 text-accent',
  'bg-success/20 text-success',
  'bg-warning/20 text-warning',
  'bg-info/20 text-info',
  'bg-error/20 text-error',
  'bg-rose-500/20 text-rose-500',
  'bg-violet-500/20 text-violet-500',
  'bg-cyan-500/20 text-cyan-500',
  'bg-amber-500/20 text-amber-500',
  'bg-emerald-500/20 text-emerald-500',
  'bg-fuchsia-500/20 text-fuchsia-500',
  'bg-teal-500/20 text-teal-500',
  'bg-orange-500/20 text-orange-500',
  'bg-sky-500/20 text-sky-500',
]

/** Simple hash to turn a string into a stable index. */
function hashStr(s: string): number {
  let h = 0
  for (let i = 0; i < s.length; i++) {
    h = Math.imul(31, h) + s.charCodeAt(i) | 0
  }
  return Math.abs(h)
}

/** Return a stable colour class for the given agent ID. */
export function agentColor(agentId: string): string {
  if (agentId === 'user') return 'bg-primary/20 text-primary'
  if (agentId === 'system') return 'bg-base-300 text-base-content/50'
  return AGENT_COLORS[hashStr(agentId) % AGENT_COLORS.length]!
}

/** Return the icon component for a role string. */
export function roleIcon(role: string): Component {
  const map: Record<string, Component> = {
    ceo: Briefcase,
    cto: Monitor,
    architect: Landmark,
    designer: Palette,
    engineer: Cog,
    'product manager': BarChart3,
    manager: FolderOpen,
  }
  return map[role.toLowerCase()] ?? Bot
}

/** Icon for a sender (user, system, or agent looked up via getAgent). */
export function senderIcon(
  senderId: string,
  getAgent: (id: string) => { role: string } | undefined,
): Component {
  if (senderId === 'user') return User
  if (senderId === 'system') return Settings
  const agent = getAgent(senderId)
  return agent ? roleIcon(agent.role) : Bot
}
