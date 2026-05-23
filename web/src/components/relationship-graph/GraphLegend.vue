<script setup lang="ts">
import type { EdgeType } from '@/types'
import { departmentLabel, edgeTypeLabel } from '@/utils/relationshipGraphLabels'

const edgeRows: Array<{ type: EdgeType; color: string; lineStyle: 'solid' | 'dashed' | 'dotted' }> = [
  { type: 'INVITED', color: '#10b981', lineStyle: 'solid' },
  { type: 'INVITED_BY', color: '#14b8a6', lineStyle: 'solid' },
  { type: 'MENTIONED', color: '#3b82f6', lineStyle: 'dashed' },
  { type: 'REPLIED_TO', color: '#06b6d4', lineStyle: 'solid' },
  { type: 'CO_DISCUSSED', color: '#8b5cf6', lineStyle: 'solid' },
  { type: 'REACTED', color: '#f59e0b', lineStyle: 'dotted' },
  { type: 'IGNORED', color: '#ef4444', lineStyle: 'dashed' },
]

const deptRows = [
  { department: 'engineering', color: '#570df8' },
  { department: 'product', color: '#f000b8' },
  { department: 'operations', color: '#1d99f3' },
  { department: 'executive', color: '#f5a623' },
  { department: 'unassigned', color: '#94a3b8' },
]
</script>

<template>
  <section class="rounded-lg border border-base-300 bg-base-100/95 shadow-lg backdrop-blur p-3 text-xs">
    <h2 class="font-semibold mb-2">图例</h2>
    <div class="grid grid-cols-2 gap-x-4 gap-y-1">
      <div v-for="row in edgeRows" :key="row.type" class="flex items-center gap-2">
        <span class="w-7 h-0 border-t-2" :style="{ borderColor: row.color, borderStyle: row.lineStyle }"></span>
        <span>{{ edgeTypeLabel(row.type) }}</span>
      </div>
    </div>
    <div class="divider my-2"></div>
    <div class="grid grid-cols-2 gap-x-4 gap-y-1">
      <div v-for="row in deptRows" :key="row.department" class="flex items-center gap-2">
        <span class="w-2.5 h-2.5 rounded-full" :style="{ backgroundColor: row.color }"></span>
        <span>{{ departmentLabel(row.department) }}</span>
      </div>
    </div>
  </section>
</template>