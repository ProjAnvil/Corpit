<script setup lang="ts">
/**
 * Read-only skill list for the agent detail pages (DSN_39 appendix D5).
 * Editing is converged into the skills center assembly bench; this view shows
 * what is assembled (pinned defaults included) and links there with the agent
 * preselected.
 */
import { onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Lock, Puzzle, Wrench } from 'lucide-vue-next'
import { listAgentSkills } from '@/api/client'
import type { AgentSkillAttachment } from '@/types'

const props = defineProps<{ agentId: string }>()

const { t } = useI18n()

const skills = ref<AgentSkillAttachment[]>([])
const loading = ref(false)
const error = ref('')

async function load() {
  loading.value = true
  error.value = ''
  try {
    const res = await listAgentSkills(props.agentId)
    skills.value = res.skills ?? []
  } catch {
    error.value = t('skills.error.loadInstalled')
    skills.value = []
  } finally {
    loading.value = false
  }
}

onMounted(load)
watch(() => props.agentId, load)
</script>

<template>
  <div class="space-y-4" data-testid="agent-skills-readonly">
    <div class="flex items-center justify-between gap-2">
      <div class="flex items-center gap-2">
        <Puzzle class="w-5 h-5 text-secondary" />
        <h3 class="font-semibold">{{ t('skills.assembly.libraryTitle') }}</h3>
      </div>
      <router-link
        :to="`/settings/skills?agent=${encodeURIComponent(agentId)}`"
        class="btn btn-ghost btn-xs text-secondary gap-1"
        data-testid="goto-assembly-bench"
      >
        <Wrench class="w-3.5 h-3.5" />
        {{ t('skills.agentsTab.gotoBench') }}
      </router-link>
    </div>

    <div class="text-xs text-base-content/40 flex items-center gap-1">
      <Lock class="w-3 h-3" />
      {{ t('skills.agentsTab.hint') }}
    </div>

    <div v-if="loading" class="flex justify-center py-6" aria-busy="true">
      <span class="loading loading-spinner loading-md text-secondary"></span>
    </div>

    <div v-else-if="error" class="text-center py-4 space-y-2">
      <p class="text-xs text-error">{{ error }}</p>
      <button class="btn btn-ghost btn-xs" @click="load">{{ t('skills.error.retry') }}</button>
    </div>

    <div v-else-if="skills.length === 0" class="text-xs text-base-content/30 py-2">
      {{ t('skills.agentsTab.empty') }}
    </div>

    <div v-else class="flex flex-col gap-2">
      <div
        v-for="sk in skills"
        :key="sk.name"
        class="bg-base-200 rounded-xl p-3 flex items-start gap-2.5"
      >
        <div class="flex-1 min-w-0">
          <div class="text-sm font-medium truncate flex items-center gap-1.5">
            {{ sk.name }}
            <span v-if="sk.pinned" class="badge badge-sm badge-primary badge-outline shrink-0">
              {{ t('skills.assembly.defaultBadge') }}
            </span>
          </div>
          <div class="text-[11px] text-base-content/40 mt-0.5 flex items-center gap-2">
            <span
              class="badge badge-sm badge-outline shrink-0"
              :class="sk.source === 'bundled'
                ? 'text-secondary' : sk.source === 'claude' ? 'text-info' : 'text-accent'"
            >{{ t(`skills.source.${sk.source}`) }}</span>
            <span class="truncate">{{ sk.description || '—' }}</span>
          </div>
        </div>
        <span
          v-if="sk.pinned"
          class="text-base-content/25 shrink-0 mt-1"
          :title="t('skills.assembly.pinnedTooltip')"
        >
          <Lock class="w-3.5 h-3.5" />
        </span>
      </div>
    </div>
  </div>
</template>
