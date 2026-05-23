<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { listExternalSkills, scanExternalSkills } from '@/api/client'
import type { ExternalSkill } from '@/types'
import { FolderSearch, RefreshCw, Check, Puzzle } from 'lucide-vue-next'

const externalSkills = ref<ExternalSkill[]>([])
const loading = ref(false)
const scanning = ref(false)
const error = ref('')
const customPath = ref('')
const scanSuccess = ref(false)

async function loadSkills() {
  loading.value = true
  error.value = ''
  try {
    const res = await listExternalSkills()
    externalSkills.value = res.skills ?? []
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    loading.value = false
  }
}

async function handleScan() {
  scanning.value = true
  error.value = ''
  scanSuccess.value = false
  try {
    const res = await scanExternalSkills(customPath.value.trim() || undefined)
    externalSkills.value = res.skills ?? []
    scanSuccess.value = true
    setTimeout(() => (scanSuccess.value = false), 2000)
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    scanning.value = false
  }
}

onMounted(loadSkills)
</script>

<template>
  <div class="flex flex-col gap-6">
    <div>
      <h2 class="text-lg font-bold">技能</h2>
      <p class="text-sm text-base-content/50 mt-1">扫描并管理 Agent 可用的外部技能</p>
    </div>

    <!-- Scan controls -->
    <section>
      <h3 class="text-xs font-semibold uppercase tracking-wider text-base-content/40 mb-3">技能目录</h3>
      <div class="bg-base-200 rounded-xl p-4 flex flex-col gap-3">
        <div class="text-xs text-base-content/50">
          扫描 Claude Code 等工具的 skill 文件夹，发现可用技能
        </div>
        <div class="flex items-center gap-2">
          <input
            v-model="customPath"
            type="text"
            class="input input-bordered input-sm flex-1 text-xs"
            placeholder="~/.claude/skills（留空使用默认路径）"
          />
          <button
            class="btn btn-sm btn-primary gap-1.5"
            :disabled="scanning"
            @click="handleScan"
          >
            <RefreshCw v-if="!scanning" class="w-3.5 h-3.5" />
            <span v-if="scanning" class="loading loading-spinner loading-xs"></span>
            扫描
          </button>
        </div>
        <div v-if="scanSuccess" class="flex items-center gap-1.5 text-success text-xs">
          <Check class="w-3.5 h-3.5" />
          扫描完成，发现 {{ externalSkills.length }} 个技能
        </div>
        <div v-if="error" class="text-error text-xs">{{ error }}</div>
      </div>
    </section>

    <!-- Skills list -->
    <section>
      <h3 class="text-xs font-semibold uppercase tracking-wider text-base-content/40 mb-3">
        已发现技能
        <span v-if="externalSkills.length" class="text-base-content/20 ml-1">{{ externalSkills.length }}</span>
      </h3>
      <div v-if="loading" class="flex justify-center py-8">
        <span class="loading loading-spinner loading-md text-primary"></span>
      </div>
      <div v-else-if="externalSkills.length > 0" class="flex flex-col gap-2">
        <div
          v-for="sk in externalSkills"
          :key="sk.name"
          class="bg-base-200 rounded-xl p-4 flex items-start gap-3"
        >
          <div class="w-9 h-9 rounded-lg bg-secondary/15 text-secondary flex items-center justify-center flex-shrink-0 mt-0.5">
            <Puzzle class="w-4.5 h-4.5" />
          </div>
          <div class="flex-1 min-w-0">
            <div class="text-sm font-medium">{{ sk.name }}</div>
            <div class="text-xs text-base-content/40 mt-0.5">{{ sk.description || '无描述' }}</div>
          </div>
          <span class="badge badge-sm badge-outline flex-shrink-0">{{ sk.source }}</span>
        </div>
      </div>
      <div v-else class="bg-base-200 rounded-xl p-6 text-center">
        <FolderSearch class="w-8 h-8 text-base-content/15 mx-auto mb-2" />
        <p class="text-sm text-base-content/30">暂无已扫描的技能</p>
        <p class="text-xs text-base-content/20 mt-1">点击上方「扫描」按钮开始发现技能</p>
      </div>
    </section>
  </div>
</template>
