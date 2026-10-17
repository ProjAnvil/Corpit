<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { FolderSearch, Search } from 'lucide-vue-next'
import type { SkillLibraryItem, SkillSource } from '@/types'
import LibrarySkillCard from './LibrarySkillCard.vue'

const props = defineProps<{
  skills: SkillLibraryItem[]
  installedNames: string[]
  pendingNames: string[]
  draggingName: string | null
  loading?: boolean
  error?: string
}>()

const emit = defineEmits<{
  attach: [name: string]
  delete: [skill: SkillLibraryItem]
  'drag-start': [name: string]
  'drag-end': []
  'scan-request': []
  'retry': []
}>()

const { t } = useI18n()
const search = ref('')

const sourceOrder: SkillSource[] = ['bundled', 'claude', 'workspace']

const filtered = computed(() => {
  const q = search.value.trim().toLowerCase()
  if (!q) return props.skills
  return props.skills.filter(
    (s) => s.name.toLowerCase().includes(q) || s.description.toLowerCase().includes(q),
  )
})

const groups = computed(() =>
  sourceOrder
    .map((source) => ({
      source,
      items: filtered.value.filter((s) => s.source === source),
    }))
    .filter((g) => g.items.length > 0),
)

const isInstalled = (name: string) => props.installedNames.includes(name)
const isPending = (name: string) => props.pendingNames.includes(name)
</script>

<template>
  <div class="flex flex-col h-full" data-testid="skill-library-panel">
    <div class="px-4 pt-4 pb-2 shrink-0">
      <div class="text-xs font-semibold uppercase tracking-widest text-base-content/40 mb-2">
        {{ t('skills.assembly.libraryTitle') }}
      </div>
      <label class="input input-bordered input-sm flex items-center gap-2 w-full bg-base-200">
        <Search class="w-3.5 h-3.5 text-base-content/30 shrink-0" />
        <input
          v-model="search"
          type="text"
          class="grow text-xs bg-transparent outline-none"
          :placeholder="t('skills.assembly.librarySearchPlaceholder')"
          data-testid="skill-library-search"
        />
      </label>
    </div>

    <div class="flex-1 overflow-y-auto px-4 pb-4 space-y-4">
      <!-- Loading skeleton -->
      <div v-if="loading" class="space-y-2" aria-busy="true">
        <div v-for="i in 6" :key="i" class="skeleton h-14 rounded-xl bg-base-200" />
      </div>

      <!-- Error -->
      <div v-else-if="error" class="text-center py-8 space-y-2">
        <p class="text-xs text-error">{{ error }}</p>
        <button class="btn btn-ghost btn-xs" @click="emit('retry')">
          {{ t('skills.error.retry') }}
        </button>
      </div>

      <!-- Empty library -->
      <div v-else-if="skills.length === 0" class="text-center py-10 space-y-2">
        <FolderSearch class="w-8 h-8 text-base-content/15 mx-auto" />
        <p class="text-sm text-base-content/40">{{ t('skills.assembly.emptyLibraryTitle') }}</p>
        <p class="text-xs text-base-content/25">{{ t('skills.assembly.emptyLibraryHint') }}</p>
        <button class="btn btn-ghost btn-xs text-secondary" @click="emit('scan-request')">
          {{ t('skills.assembly.emptyLibraryAction') }}
        </button>
      </div>

      <!-- No search hit -->
      <div v-else-if="filtered.length === 0" class="text-center py-8 space-y-1">
        <p class="text-sm text-base-content/40">{{ t('skills.assembly.searchNoResult') }}</p>
        <button class="btn btn-ghost btn-xs" @click="search = ''">
          {{ t('skills.assembly.searchClear') }}
        </button>
      </div>

      <template v-else>
        <section v-for="g in groups" :key="g.source" class="space-y-2">
          <div class="text-[10px] font-semibold uppercase tracking-widest text-base-content/30 sticky top-0 bg-base-100 py-1">
            {{ t(`skills.source.${g.source}`) }}
            <span class="text-base-content/20 ml-1">{{ g.items.length }}</span>
          </div>
          <LibrarySkillCard
            v-for="sk in g.items"
            :key="`${sk.name}::${sk.source}`"
            :skill="sk"
            :installed="isInstalled(sk.name)"
            :pending="isPending(sk.name)"
            :dragging="draggingName === sk.name"
            @attach="emit('attach', $event)"
            @delete="emit('delete', $event)"
            @drag-start="emit('drag-start', $event)"
            @drag-end="emit('drag-end')"
          />
        </section>
      </template>
    </div>
  </div>
</template>
