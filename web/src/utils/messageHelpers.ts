import type { Message, TaskMessageMeta, DecisionMessageMeta, ArtifactMessageMeta } from '@/types'

/** Safely parse the JSON metadata from a message. Returns null on failure. */
export function parseMessageMeta(msg: Message): Record<string, unknown> | null {
  if (!msg.metadata) return null
  try {
    return JSON.parse(msg.metadata)
  } catch {
    return null
  }
}

/** Parse task metadata from a message. Returns null if not a task message or invalid. */
export function parseTaskMeta(msg: Message): TaskMessageMeta | null {
  if (msg.type !== 'task') return null
  const meta = parseMessageMeta(msg)
  if (!meta || !meta.task_id) return null
  return meta as unknown as TaskMessageMeta
}

/** Parse decision metadata from a message. Returns null if not a decision message or invalid. */
export function parseDecisionMeta(msg: Message): DecisionMessageMeta | null {
  if (msg.type !== 'decision') return null
  const meta = parseMessageMeta(msg)
  if (!meta || !meta.decision_id) return null
  return meta as unknown as DecisionMessageMeta
}

/** Parse artifact metadata from a message. Returns null if not an artifact message or invalid. */
export function parseArtifactMeta(msg: Message): ArtifactMessageMeta | null {
  if (msg.type !== 'artifact') return null
  const meta = parseMessageMeta(msg)
  if (!meta || !meta.artifact_id) return null
  return meta as unknown as ArtifactMessageMeta
}

/** Metadata carried by a human-review request posted into a task room. */
export interface ReviewRequestMeta {
  task_id: string
  action: 'review_requested'
}

/**
 * Parse a review-request marker from message metadata.
 *
 * ReviewWaker writes these as `type: "system"` messages, so the type-gated
 * parseTaskMeta helper cannot see them. Detection relies on the metadata's
 * action + task_id instead of the message type.
 */
export function parseReviewRequestMeta(msg: Message): ReviewRequestMeta | null {
  const meta = parseMessageMeta(msg)
  if (!meta || meta.action !== 'review_requested') return null
  if (typeof meta.task_id !== 'string' || !meta.task_id) return null
  return { task_id: meta.task_id, action: 'review_requested' }
}

/** Label map for task action translations. */
const TASK_ACTION_LABELS: Record<string, string> = {
  created: '创建任务',
  assigned: '分配任务',
  progress: '进度更新',
  completed: '完成任务',
  status_changed: '状态变更',
  review_requested: '待审核',
}

/** Label map for decision action translations. */
const DECISION_ACTION_LABELS: Record<string, string> = {
  proposed: '提议',
  approved: '通过',
  rejected: '否决',
}

/** Get a human-readable label for a task action. */
export function taskActionLabel(action: string): string {
  return TASK_ACTION_LABELS[action] || action
}

/** Get a human-readable label for a decision action. */
export function decisionActionLabel(action: string): string {
  return DECISION_ACTION_LABELS[action] || action
}
