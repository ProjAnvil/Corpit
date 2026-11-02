<script setup lang="ts">
import { ref } from 'vue'
import { useCorpStore } from '@/stores/corp'
import { useToastStore } from '@/stores/toast'
import CreateCorpDialog from '@/components/CreateCorpDialog.vue'
import { Building2, Users, FolderTree, Activity, Plus, AlertTriangle } from 'lucide-vue-next'

const corpStore = useCorpStore()
const toastStore = useToastStore()

const showCreateCorp = ref(false)

/**
 * A brand-new corp is not active yet: switch into it, then reload everything
 * (rooms/tasks stay keyed to the old corp until switched) so the overview
 * shows the new org instead of the previous one.
 *
 * The corp is already persisted by the time we get here, so a failed switch
 * must say "created but not switched" — otherwise the user clicks
 * "new company" again and, since the backend has no unique name check, gets a second corp.
 */
async function onCorpCreated(corpId: string, corpName: string) {
  try {
    await corpStore.switchCorp(corpId)
    await corpStore.loadAll()
    toastStore.push('公司已创建并切换', 'success')
  } catch (e) {
    toastStore.push(`公司「${corpName}」已创建，但切换失败：${(e as Error).message}`, 'error')
  }
}
</script>

<template>
  <div class="flex flex-col gap-6">
    <div>
      <h2 class="text-lg font-bold">概览</h2>
      <p class="text-sm text-base-content/50 mt-1">查看公司基本信息与系统运行状态</p>
    </div>

    <!-- Store error: only shown here, an unresolved org state is meaningless
         if the user cannot see why (e.g. switched but org tree failed). -->
    <div v-if="corpStore.error" role="alert" class="alert alert-error">
      <AlertTriangle class="w-4 h-4 shrink-0" />
      <span>{{ corpStore.error }}</span>
    </div>

    <!-- Company Profile -->
    <section>
      <div class="flex items-center justify-between mb-3">
        <h3 class="text-xs font-semibold uppercase tracking-wider text-base-content/40">公司信息</h3>
        <button class="btn btn-sm btn-primary" @click="showCreateCorp = true">
          <Plus class="w-4 h-4" />
          新建公司
        </button>
      </div>
      <div class="bg-base-200 rounded-xl p-5 flex items-center gap-4">
        <div class="avatar placeholder">
          <div class="w-12 rounded-xl bg-primary/20 text-primary flex items-center justify-center">
            <Building2 class="w-6 h-6" />
          </div>
        </div>
        <div>
          <div class="text-base font-semibold">{{ corpStore.corp?.name ?? '—' }}</div>
          <div class="text-sm text-base-content/50 mt-0.5">{{ corpStore.corp?.mission ?? '暂无使命描述' }}</div>
        </div>
      </div>
    </section>

    <!-- System Status -->
    <section>
      <h3 class="text-xs font-semibold uppercase tracking-wider text-base-content/40 mb-3">系统状态</h3>
      <div class="grid grid-cols-1 sm:grid-cols-3 gap-3">
        <div class="bg-base-200 rounded-xl p-4 flex items-center gap-3">
          <div class="w-9 h-9 rounded-lg bg-info/15 text-info flex items-center justify-center">
            <Users class="w-4.5 h-4.5" />
          </div>
          <div>
            <div class="text-xl font-bold font-mono" data-testid="stat-agent-count">{{ corpStore.agents.length }}</div>
            <div class="text-xs text-base-content/40">Agent 数量</div>
          </div>
        </div>
        <div class="bg-base-200 rounded-xl p-4 flex items-center gap-3">
          <div class="w-9 h-9 rounded-lg bg-secondary/15 text-secondary flex items-center justify-center">
            <FolderTree class="w-4.5 h-4.5" />
          </div>
          <div>
            <div class="text-xl font-bold font-mono" data-testid="stat-department-count">{{ corpStore.departments.length }}</div>
            <div class="text-xs text-base-content/40">部门数量</div>
          </div>
        </div>
        <div class="bg-base-200 rounded-xl p-4 flex items-center gap-3">
          <div class="w-9 h-9 rounded-lg flex items-center justify-center"
            :class="corpStore.corp?.status === 'running' ? 'bg-success/15 text-success' : 'bg-warning/15 text-warning'"
          >
            <Activity class="w-4.5 h-4.5" />
          </div>
          <div>
            <span class="badge badge-sm" :class="corpStore.corp?.status === 'running' ? 'badge-success' : 'badge-warning'">
              {{ corpStore.corp?.status ?? '—' }}
            </span>
            <div class="text-xs text-base-content/40 mt-0.5">引擎状态</div>
          </div>
        </div>
      </div>
    </section>

    <CreateCorpDialog
      v-if="showCreateCorp"
      @close="showCreateCorp = false"
      @created="onCorpCreated"
    />
  </div>
</template>
