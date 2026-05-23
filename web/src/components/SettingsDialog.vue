<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { useThemeStore, type ThemeMode } from '@/stores/theme'
import { useCorpStore } from '@/stores/corp'
import { listExternalSkills, scanExternalSkills } from '@/api/client'
import type { ExternalSkill } from '@/types'
import { X, Sun, Moon, Monitor, Building2, FolderSearch, RefreshCw, Check } from 'lucide-vue-next'

const emit = defineEmits<{ close: [] }>()
const themeStore = useThemeStore()
const corpStore = useCorpStore()

const themeOptions: { value: ThemeMode; label: string; icon: typeof Sun }[] = [
  { value: 'auto', label: '跟随系统', icon: Monitor },
  { value: 'light', label: '亮色', icon: Sun },
  { value: 'dark', label: '暗色', icon: Moon },
]

// External skills state
const externalSkills = ref<ExternalSkill[]>([])
const skillsLoading = ref(false)
const skillsScanning = ref(false)
const skillsError = ref('')
const customPath = ref('')
const scanSuccess = ref(false)

async function loadSkills() {
  skillsLoading.value = true
  skillsError.value = ''
  try {
    const res = await listExternalSkills()
    externalSkills.value = res.skills ?? []
  } catch (e) {
    skillsError.value = (e as Error).message
  } finally {
    skillsLoading.value = false
  }
}

async function handleScan() {
  skillsScanning.value = true
  skillsError.value = ''
  scanSuccess.value = false
  try {
    const res = await scanExternalSkills(customPath.value.trim() || undefined)
    externalSkills.value = res.skills ?? []
    scanSuccess.value = true
    setTimeout(() => (scanSuccess.value = false), 2000)
  } catch (e) {
    skillsError.value = (e as Error).message
  } finally {
    skillsScanning.value = false
  }
}

onMounted(loadSkills)
</script>

<template>
  <dialog class="modal modal-open">
    <div class="modal-box w-[540px] max-w-xl">
      <!-- Header -->
      <div class="flex items-center justify-between mb-6">
        <h3 class="font-bold text-lg">设置</h3>
        <button class="btn btn-sm btn-circle btn-ghost" @click="emit('close')">
          <X class="w-4 h-4" />
        </button>
      </div>

      <!-- Sections -->
      <div class="flex flex-col gap-6">
        <!-- Company info -->
        <section>
          <h4 class="text-xs font-semibold uppercase tracking-wider text-base-content/40 mb-3">公司信息</h4>
          <div class="bg-base-200 rounded-xl p-4 flex items-center gap-3">
            <div class="avatar placeholder">
              <div class="w-10 rounded-lg bg-primary/20 text-primary flex items-center justify-center">
                <Building2 class="w-5 h-5" />
              </div>
            </div>
            <div>
              <div class="font-semibold">{{ corpStore.corp?.name ?? '—' }}</div>
              <div class="text-xs text-base-content/40">{{ corpStore.corp?.mission ?? '' }}</div>
            </div>
          </div>
        </section>

        <!-- UI Settings -->
        <section>
          <h4 class="text-xs font-semibold uppercase tracking-wider text-base-content/40 mb-3">界面</h4>
          <div class="bg-base-200 rounded-xl p-4">
            <div class="flex items-center justify-between">
              <div>
                <div class="text-sm font-medium">主题</div>
                <div class="text-xs text-base-content/40">选择界面外观</div>
              </div>
              <div class="join">
                <button
                  v-for="opt in themeOptions"
                  :key="opt.value"
                  class="join-item btn btn-sm"
                  :class="themeStore.mode === opt.value ? 'btn-primary' : 'btn-ghost'"
                  @click="themeStore.setMode(opt.value)"
                >
                  <component :is="opt.icon" class="w-3.5 h-3.5" />
                  <span class="text-xs">{{ opt.label }}</span>
                </button>
              </div>
            </div>
          </div>
        </section>

        <!-- System info -->
        <section>
          <h4 class="text-xs font-semibold uppercase tracking-wider text-base-content/40 mb-3">系统</h4>
          <div class="bg-base-200 rounded-xl p-4 flex flex-col gap-2">
            <div class="flex items-center justify-between text-sm">
              <span class="text-base-content/50">Agent 数量</span>
              <span class="font-mono">{{ corpStore.agents.length }}</span>
            </div>
            <div class="flex items-center justify-between text-sm">
              <span class="text-base-content/50">部门数量</span>
              <span class="font-mono">{{ corpStore.departments.length }}</span>
            </div>
            <div class="flex items-center justify-between text-sm">
              <span class="text-base-content/50">状态</span>
              <span class="badge badge-sm" :class="corpStore.corp?.status === 'running' ? 'badge-success' : 'badge-warning'">
                {{ corpStore.corp?.status ?? '—' }}
              </span>
            </div>
          </div>
        </section>

        <!-- External Skills -->
        <section>
          <h4 class="text-xs font-semibold uppercase tracking-wider text-base-content/40 mb-3">外部技能</h4>
          <div class="bg-base-200 rounded-xl p-4 flex flex-col gap-3">
            <div>
              <div class="text-sm font-medium mb-1">Skill 目录</div>
              <div class="text-xs text-base-content/40 mb-2">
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
                  class="btn btn-sm btn-primary gap-1"
                  :disabled="skillsScanning"
                  @click="handleScan"
                >
                  <RefreshCw v-if="!skillsScanning" class="w-3.5 h-3.5" />
                  <span v-if="skillsScanning" class="loading loading-spinner loading-xs"></span>
                  扫描
                </button>
              </div>
            </div>

            <div v-if="scanSuccess" class="flex items-center gap-1 text-success text-xs">
              <Check class="w-3.5 h-3.5" />
              扫描完成，发现 {{ externalSkills.length }} 个技能
            </div>
            <div v-if="skillsError" class="text-error text-xs">{{ skillsError }}</div>

            <!-- Skills list -->
            <div v-if="skillsLoading" class="flex justify-center py-3">
              <span class="loading loading-spinner loading-sm text-primary"></span>
            </div>
            <div v-else-if="externalSkills.length > 0" class="flex flex-col gap-1 max-h-[200px] overflow-y-auto">
              <div
                v-for="sk in externalSkills"
                :key="sk.name"
                class="flex items-start gap-2 px-3 py-2 rounded-lg bg-base-100"
              >
                <FolderSearch class="w-4 h-4 text-secondary mt-0.5 flex-shrink-0" />
                <div class="flex-1 min-w-0">
                  <div class="text-xs font-medium truncate">{{ sk.name }}</div>
                  <div class="text-[10px] text-base-content/40 truncate">{{ sk.description || '无描述' }}</div>
                </div>
                <span class="badge badge-xs badge-outline flex-shrink-0">{{ sk.source }}</span>
              </div>
            </div>
            <div v-else class="text-xs text-base-content/20 text-center py-2">
              暂无已扫描的技能，点击"扫描"开始发现
            </div>
          </div>
        </section>
      </div>

      <!-- Footer -->
      <div class="modal-action">
        <button class="btn btn-ghost" @click="emit('close')">关闭</button>
      </div>
    </div>
    <form method="dialog" class="modal-backdrop">
      <button @click="emit('close')">close</button>
    </form>
  </dialog>
</template>
