import type { AgentEdgesResponse, EdgeType, GraphStats, SocialGraphResponse } from '@/types'

const BASE = '/api/v1'

async function request<T>(path: string): Promise<T> {
  const res = await fetch(`${BASE}${path}`, {
    headers: { 'Content-Type': 'application/json' },
  })
  if (!res.ok) {
    const body = await res.json().catch(() => ({}))
    throw new Error(body?.error?.message ?? `HTTP ${res.status}`)
  }
  return res.json()
}

export interface SocialGraphParams {
  types?: EdgeType[]
  min_weight?: number
  since?: string
}

export function getSocialGraph(params: SocialGraphParams = {}): Promise<SocialGraphResponse> {
  const qs = new URLSearchParams()
  if (params.types?.length) qs.set('types', params.types.join(','))
  if (params.min_weight && params.min_weight > 0) qs.set('min_weight', String(params.min_weight))
  if (params.since) qs.set('since', params.since)
  const query = qs.toString()
  return request<SocialGraphResponse>(`/social-graph${query ? `?${query}` : ''}`)
}

export function getAgentEdges(agentId: string): Promise<AgentEdgesResponse> {
  return request<AgentEdgesResponse>(`/social-graph/agents/${encodeURIComponent(agentId)}/edges`)
}

export function getSocialGraphStats(): Promise<GraphStats> {
  return request<GraphStats>('/social-graph/stats')
}