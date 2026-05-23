<script setup lang="ts">
import { ref, watch } from 'vue'
import { EDGE_TYPES, type RelationshipFilters } from '@/composables/useRelationshipGraph'
import type { EdgeType } from '@/types'
import { edgeTypeLabel } from '@/utils/relationshipGraphLabels'

const props = defineProps<{ filters: RelationshipFilters }>()
const emit = defineEmits<{ 'filter-change': [filters: RelationshipFilters] }>()

const selectedTypes = ref<EdgeType[]>([...props.filters.types])
const minWeight = ref(props.filters.minWeight)
const sinceDays = ref(props.filters.sinceDays)

function toggleType(type: EdgeType) {
  if (selectedTypes.value.includes(type)) {
    selectedTypes.value = selectedTypes.value.filter((item) => item !== type)
  } else {
    selectedTypes.value = [...selectedTypes.value, type]
  }
}

function emitFilters() {
  emit('filter-change', {
    types: selectedTypes.value,
    minWeight: minWeight.value,
    sinceDays: sinceDays.value,
  })
}

watch(() => props.filters, (next) => {
  selectedTypes.value = [...next.types]
  minWeight.value = next.minWeight
  sinceDays.value = next.sinceDays
}, { deep: true })
</script>

<template>
  <section class="w-72 rounded-lg border border-base-300 bg-base-100/95 shadow-lg backdrop-blur p-4">
    <div class="flex items-center justify-between mb-3">
      <h2 class="text-sm font-semibold">过滤</h2>
      <button class="btn btn-xs btn-primary" @click="emitFilters">应用</button>
    </div>

    <div class="space-y-2">
      <label
        v-for="type in EDGE_TYPES"
        :key="type"
        class="flex items-center justify-between gap-3 rounded-md px-2 py-1.5 hover:bg-base-200 cursor-pointer"
      >
        <span class="text-xs font-medium">{{ edgeTypeLabel(type) }}</span>
        <input
          type="checkbox"
          class="checkbox checkbox-xs checkbox-primary"
          :checked="selectedTypes.includes(type)"
          @change="toggleType(type)"
        />
      </label>
    </div>

    <div class="divider my-3"></div>

    <label class="block text-xs font-medium mb-2">最小权重 {{ minWeight.toFixed(1) }}</label>
    <input v-model.number="minWeight" type="range" min="0" max="5" step="0.1" class="range range-xs range-primary" />

    <label class="block text-xs font-medium mt-4 mb-2">
      时间范围 {{ sinceDays === 0 ? '全部' : `最近 ${sinceDays} 天` }}
    </label>
    <input v-model.number="sinceDays" type="range" min="0" max="90" step="1" class="range range-xs range-secondary" />
  </section>
</template>