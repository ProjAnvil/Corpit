import type { EdgeType } from '@/types'
import { useSettingsStore, type AppLanguage } from '@/stores/settings'

export const EDGE_TYPE_LABELS: Record<AppLanguage, Record<EdgeType, string>> = {
  'zh-CN': {
    INVITED: '邀请',
    INVITED_BY: '被邀请',
    MENTIONED: '提及',
    REPLIED_TO: '回复',
    CO_DISCUSSED: '共议',
    REACTED: '反应',
    IGNORED: '忽视',
  },
  'en-US': {
    INVITED: 'Invited',
    INVITED_BY: 'Invited By',
    MENTIONED: 'Mentioned',
    REPLIED_TO: 'Replied To',
    CO_DISCUSSED: 'Co-discussed',
    REACTED: 'Reacted',
    IGNORED: 'Ignored',
  },
}

export interface DepartmentLabels extends Record<string, string> {
  unassigned: string
}

export const DEPARTMENT_LABELS: Record<AppLanguage, DepartmentLabels> = {
  'zh-CN': {
    engineering: '工程',
    product: '产品',
    operations: '运营',
    executive: '管理层',
    unassigned: '未分配',
  },
  'en-US': {
    engineering: 'Engineering',
    product: 'Product',
    operations: 'Operations',
    executive: 'Executive',
    unassigned: 'Unassigned',
  },
}

export function edgeTypeLabel(type: EdgeType | string): string {
  const language = useSettingsStore().language
  return EDGE_TYPE_LABELS[language][type as EdgeType] ?? type
}

export function departmentLabel(department?: string): string {
  const language = useSettingsStore().language
  const value = department?.trim()
  if (!value) return DEPARTMENT_LABELS[language].unassigned
  return DEPARTMENT_LABELS[language][value.toLowerCase()] ?? value
}