<script setup lang="ts">
/**
 * Skills Center shell (DSN_39 §7): in-page tabs — Assembly bench (default) and
 * library scan. The shell owns only the tab state; the bench owns data.
 */
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import AssemblyBench from '@/components/skills/AssemblyBench.vue'
import ScanPanel from '@/components/skills/ScanPanel.vue'

const { t } = useI18n()
const route = useRoute()

const activeTab = ref<'assembly' | 'scan'>(
  route.query.tab === 'scan' ? 'scan' : 'assembly',
)
const bench = ref<InstanceType<typeof AssemblyBench> | null>(null)
</script>

<template>
  <div class="flex flex-col h-full min-h-0">
    <div class="shrink-0 pb-4">
      <h2 class="text-lg font-bold">{{ t('skills.assembly.title') }}</h2>
      <p class="text-sm text-base-content/50 mt-1">{{ t('skills.assembly.subtitle') }}</p>
      <div role="tablist" class="tabs tabs-box mt-3 w-fit">
        <button
          role="tab"
          class="tab"
          :class="activeTab === 'assembly' ? 'tab-active' : ''"
          data-testid="tab-assembly"
          @click="activeTab = 'assembly'"
        >{{ t('skills.tabs.assembly') }}</button>
        <button
          role="tab"
          class="tab"
          :class="activeTab === 'scan' ? 'tab-active' : ''"
          data-testid="tab-scan"
          @click="activeTab = 'scan'"
        >{{ t('skills.tabs.scan') }}</button>
      </div>
    </div>

    <div class="flex-1 min-h-0">
      <AssemblyBench
        v-show="activeTab === 'assembly'"
        ref="bench"
        @scan-request="activeTab = 'scan'"
      />
      <div v-if="activeTab === 'scan'" class="overflow-y-auto h-full">
        <ScanPanel @scanned="bench?.refreshLibrary()" />
      </div>
    </div>
  </div>
</template>
