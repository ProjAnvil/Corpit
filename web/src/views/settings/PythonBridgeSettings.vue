<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import {
  Package,
  Loader2,
  Search,
  AlertTriangle,
  CheckCircle2,
  Plus,
  Trash2,
  Terminal,
  RefreshCw,
} from 'lucide-vue-next'
import {
  listCorps,
  getUvStatus,
  setUvPath,
  detectSystemUv,
  createPythonEnv,
  getPythonEnvStatus,
  listPythonPackages,
  installPythonPackage,
  uninstallPythonPackage,
} from '@/api/client'
import type {
  Corp,
  UvBinaryStatus,
  SystemUvDetection,
  PythonEnvStatus,
  PipPackage,
} from '@/types'

// ---------------------------------------------------------------------------
// §A — Global uv binary status (DSN_32 §11.1 §A)
//
// uv path config is a global asset stored in app_settings; it does NOT change
// when the corp selector switches. See DSN_32 §4.5.2.
// ---------------------------------------------------------------------------

const uvStatus = ref<UvBinaryStatus | null>(null)
const uvStatusLoading = ref(false)
const uvStatusError = ref('')

const explicitPathInput = ref('')
const savingPath = ref(false)
const savePathError = ref('')
const savePathOk = ref(false)

const detectionResult = ref<SystemUvDetection | null>(null)
const detecting = ref(false)
const detectError = ref('')

async function loadUvStatus() {
  uvStatusLoading.value = true
  uvStatusError.value = ''
  try {
    const res = await getUvStatus()
    uvStatus.value = res
    explicitPathInput.value = res.explicit_path || ''
  } catch (err: unknown) {
    uvStatusError.value = err instanceof Error ? err.message : String(err)
  } finally {
    uvStatusLoading.value = false
  }
}

async function handleSavePath() {
  savingPath.value = true
  savePathError.value = ''
  savePathOk.value = false
  try {
    const res = await setUvPath(explicitPathInput.value.trim())
    uvStatus.value = res
    explicitPathInput.value = res.explicit_path || ''
    savePathOk.value = true
    setTimeout(() => (savePathOk.value = false), 2000)
  } catch (err: unknown) {
    savePathError.value = err instanceof Error ? err.message : String(err)
  } finally {
    savingPath.value = false
  }
}

async function handleDetect() {
  detecting.value = true
  detectError.value = ''
  try {
    detectionResult.value = await detectSystemUv()
  } catch (err: unknown) {
    detectError.value = err instanceof Error ? err.message : String(err)
  } finally {
    detecting.value = false
  }
}

// Source badge styling + label for the resolution status display.
const sourceBadgeClass = computed(() => {
  switch (uvStatus.value?.source) {
    case 'explicit':
      return 'badge-primary'
    case 'system':
      return 'badge-success'
    case 'corpit-managed':
      return 'badge-secondary'
    case 'not-found':
      return 'badge-error'
    default:
      return 'badge-ghost'
  }
})

const sourceLabel = computed(() => {
  switch (uvStatus.value?.source) {
    case 'explicit':
      return '用户指定'
    case 'system':
      return '系统检测'
    case 'corpit-managed':
      return 'Corpit 管理'
    case 'not-found':
      return '未找到'
    default:
      return '—'
  }
})

// ---------------------------------------------------------------------------
// §B — Corp picker (DSN_32 §11.1 §B, mirrors MemorySettings pattern)
// ---------------------------------------------------------------------------

const corps = ref<Corp[]>([])
const selectedCorpId = ref<string>('')
const corpsLoading = ref(false)

async function loadCorps() {
  corpsLoading.value = true
  try {
    const res = await listCorps()
    corps.value = res.corps ?? []
    if (corps.value.length > 0 && !selectedCorpId.value) {
      const first = corps.value[0]
      if (first) selectedCorpId.value = first.id
    }
  } catch (err: unknown) {
    console.error('listCorps failed:', err)
  } finally {
    corpsLoading.value = false
  }
}

// ---------------------------------------------------------------------------
// §C — Per-corp persistent env + package management (DSN_32 §11.1 §C)
// ---------------------------------------------------------------------------

const envStatus = ref<PythonEnvStatus | null>(null)
const envLoading = ref(false)
const envError = ref('')

// Computed for template type safety — Vue's template type checker narrows
// `envStatus?.exists` to `never` inside <template v-if> blocks, so we expose
// a boolean computed instead.
const envExists = computed(() => envStatus.value?.exists ?? false)

const creatingEnv = ref(false)
const createEnvError = ref('')

const packages = ref<PipPackage[]>([])
const packagesLoading = ref(false)
const packagesError = ref('')

const searchQuery = ref('')

// Client-side filter — no extra API call (DSN_32 §4.5.4).
const filteredPackages = computed(() => {
  const q = searchQuery.value.trim().toLowerCase()
  if (!q) return packages.value
  return packages.value.filter(
    (p) =>
      p.name.toLowerCase().includes(q) || p.version.toLowerCase().includes(q),
  )
})

const installInput = ref('')
const installing = ref(false)
const installError = ref('')
const installOk = ref(false)

const uninstallingPkg = ref<string>('')
const uninstallError = ref('')

async function loadEnvStatus(corpId: string) {
  if (!corpId) return
  envLoading.value = true
  envError.value = ''
  try {
    envStatus.value = await getPythonEnvStatus(corpId)
  } catch (err: unknown) {
    envError.value = err instanceof Error ? err.message : String(err)
  } finally {
    envLoading.value = false
  }
}

async function loadPackages(corpId: string) {
  if (!corpId || !envExists.value) return
  packagesLoading.value = true
  packagesError.value = ''
  try {
    const res = await listPythonPackages(corpId)
    packages.value = res.packages.toSorted((a: PipPackage, b: PipPackage) => a.name.localeCompare(b.name))
  } catch (err: unknown) {
    packagesError.value = err instanceof Error ? err.message : String(err)
  } finally {
    packagesLoading.value = false
  }
}

async function handleCreateEnv() {
  if (!selectedCorpId.value) return
  creatingEnv.value = true
  createEnvError.value = ''
  try {
    envStatus.value = await createPythonEnv(selectedCorpId.value)
    // After creating, load packages (new env expected to be empty or minimal).
    await loadPackages(selectedCorpId.value)
  } catch (err: unknown) {
    createEnvError.value = err instanceof Error ? err.message : String(err)
  } finally {
    creatingEnv.value = false
  }
}

async function handleInstall() {
  if (!selectedCorpId.value) return
  const pkgs = installInput.value
    .trim()
    .split(/\s+/)
    .filter(Boolean)
  if (pkgs.length === 0) return

  // Supply chain risk warning — DSN_32 §6.5: operator must confirm before
  // installing third-party packages.
  if (
    !confirm(
      '供应链风险警告\n\n安装第三方包存在供应链风险，请仅安装可信来源的包。\n即将安装：' +
        pkgs.join(', '),
    )
  )
    return

  installing.value = true
  installError.value = ''
  installOk.value = false
  try {
    await installPythonPackage(selectedCorpId.value, pkgs)
    installOk.value = true
    installInput.value = ''
    setTimeout(() => (installOk.value = false), 3000)
    // Refresh package list on success (DSN_32 §4.5.4).
    await loadPackages(selectedCorpId.value)
  } catch (err: unknown) {
    installError.value = err instanceof Error ? err.message : String(err)
  } finally {
    installing.value = false
  }
}

async function handleUninstall(pkgName: string) {
  if (!selectedCorpId.value) return
  if (!confirm(`确定卸载 ${pkgName}？`)) return

  uninstallingPkg.value = pkgName
  uninstallError.value = ''
  try {
    await uninstallPythonPackage(selectedCorpId.value, pkgName)
    await loadPackages(selectedCorpId.value)
  } catch (err: unknown) {
    uninstallError.value = err instanceof Error ? err.message : String(err)
  } finally {
    uninstallingPkg.value = ''
  }
}

async function handleRefreshPackages() {
  if (selectedCorpId.value && envStatus.value?.exists) {
    await loadPackages(selectedCorpId.value)
  }
}

// Reset per-corp state and reload when the user switches corp.
async function onCorpChange() {
  envStatus.value = null
  packages.value = []
  searchQuery.value = ''
  packagesError.value = ''
  envError.value = ''
  createEnvError.value = ''
  installError.value = ''
  uninstallError.value = ''
  installInput.value = ''
  if (selectedCorpId.value) {
    await loadEnvStatus(selectedCorpId.value)
    if (envExists.value) {
      await loadPackages(selectedCorpId.value)
    }
  }
}

// ---------------------------------------------------------------------------
// Lifecycle
// ---------------------------------------------------------------------------

onMounted(async () => {
  // Global uv status + corp list can load in parallel.
  await Promise.all([loadUvStatus(), loadCorps()])
  // After corps are loaded and a default corp is selected, load its env state.
  if (selectedCorpId.value) {
    await loadEnvStatus(selectedCorpId.value)
    if (envExists.value) {
      await loadPackages(selectedCorpId.value)
    }
  }
})
</script>

<template>
  <div class="flex flex-col gap-6">
    <!-- Header -->
    <div>
      <h2 class="text-lg font-bold">Python 桥接</h2>
      <p class="text-sm text-base-content/50 mt-1">
        配置 uv 运行时路径，管理 corp 专用持久 Python 环境
      </p>
    </div>

    <!-- §A uv binary path configuration (global) -->
    <section>
      <h3 class="text-xs font-semibold uppercase tracking-wider text-base-content/40 mb-3">
        uv 路径配置
      </h3>
      <div class="bg-base-200 rounded-xl p-4 flex flex-col gap-4">
        <!-- Current resolution status -->
        <div>
          <div class="text-xs text-base-content/50 mb-2">当前解析状态</div>
          <div v-if="uvStatusLoading" class="flex items-center gap-2 text-xs text-base-content/40">
            <Loader2 class="w-3.5 h-3.5 animate-spin" />
            加载中…
          </div>
          <div v-else-if="uvStatus" class="flex flex-col gap-1.5">
            <div class="flex items-center gap-2">
              <span class="badge badge-sm" :class="sourceBadgeClass">{{ sourceLabel }}</span>
              <span v-if="uvStatus.version" class="text-xs font-mono text-base-content/60">
                {{ uvStatus.version }}
              </span>
            </div>
            <div v-if="uvStatus.path" class="text-xs font-mono text-base-content/40 break-all">
              {{ uvStatus.path }}
            </div>
          </div>
          <div v-if="uvStatusError" class="text-xs text-error flex items-center gap-1 mt-1">
            <AlertTriangle class="w-3 h-3" />
            {{ uvStatusError }}
          </div>
        </div>

        <!-- Explicit path input -->
        <label class="form-control w-full">
          <div class="label">
            <span class="label-text text-xs">显式路径</span>
            <span class="label-text-alt text-xs text-base-content/40">
              留空使用自动检测
            </span>
          </div>
          <div class="flex gap-2">
            <input
              v-model="explicitPathInput"
              type="text"
              class="input input-bordered input-sm flex-1 font-mono"
              placeholder="/usr/local/bin/uv"
            />
            <button
              type="button"
              class="btn btn-primary btn-sm gap-1.5"
              :disabled="savingPath"
              @click="handleSavePath"
            >
              <Loader2 v-if="savingPath" class="w-3.5 h-3.5 animate-spin" />
              <Terminal v-else class="w-3.5 h-3.5" />
              保存
            </button>
          </div>
          <div class="label-text-alt text-xs text-base-content/40 mt-1">
            优先级：显式指定 &gt; 系统 PATH 探测 &gt; Corpit 自下载
          </div>
          <div v-if="savePathOk" class="text-xs text-success flex items-center gap-1 mt-1">
            <CheckCircle2 class="w-3.5 h-3.5" />
            路径已保存
          </div>
          <div v-if="savePathError" class="text-xs text-error flex items-center gap-1 mt-1">
            <AlertTriangle class="w-3.5 h-3.5" />
            {{ savePathError }}
          </div>
        </label>

        <!-- System uv detection -->
        <div>
          <div class="flex items-center gap-2 mb-2">
            <button
              type="button"
              class="btn btn-outline btn-sm gap-1.5"
              :disabled="detecting"
              @click="handleDetect"
            >
              <Loader2 v-if="detecting" class="w-3.5 h-3.5 animate-spin" />
              <RefreshCw v-else class="w-3.5 h-3.5" />
              检测系统 uv
            </button>
          </div>
          <div v-if="detectionResult" class="bg-base-100 rounded-lg p-3 flex flex-col gap-1">
            <div v-if="detectionResult.found" class="flex items-center gap-2">
              <CheckCircle2 class="w-4 h-4 text-success" />
              <span class="text-sm">已找到系统 uv</span>
              <span v-if="detectionResult.version" class="text-xs font-mono text-base-content/50">
                {{ detectionResult.version }}
              </span>
            </div>
            <div v-else class="flex items-center gap-2">
              <AlertTriangle class="w-4 h-4 text-warning" />
              <span class="text-sm text-base-content/60">系统 PATH 上未找到 uv</span>
            </div>
            <div v-if="detectionResult.path" class="text-xs font-mono text-base-content/40 break-all">
              {{ detectionResult.path }}
            </div>
          </div>
          <div v-if="detectError" class="text-xs text-error flex items-center gap-1 mt-1">
            <AlertTriangle class="w-3 h-3" />
            {{ detectError }}
          </div>
        </div>
      </div>
    </section>

    <!-- §B Corp picker -->
    <section>
      <h3 class="text-xs font-semibold uppercase tracking-wider text-base-content/40 mb-3">
        目标公司
      </h3>
      <div class="bg-base-200 rounded-xl p-4 flex items-center gap-3">
        <Package class="w-5 h-5 text-base-content/40 shrink-0" />
        <Loader2 v-if="corpsLoading" class="w-4 h-4 animate-spin text-base-content/40" />
        <select
          v-else
          v-model="selectedCorpId"
          class="select select-bordered select-sm flex-1"
          @change="onCorpChange"
        >
          <option value="" disabled>选择公司…</option>
          <option v-for="c in corps" :key="c.id" :value="c.id">{{ c.name }}</option>
        </select>
      </div>
    </section>

    <!-- §C Persistent Python environment + package management (per-corp) -->
    <section v-if="selectedCorpId">
      <h3 class="text-xs font-semibold uppercase tracking-wider text-base-content/40 mb-3">
        持久 Python 环境
      </h3>

      <!-- Env status card -->
      <div class="bg-base-200 rounded-xl p-4 flex flex-col gap-3">
        <div v-if="envLoading" class="flex items-center gap-2 text-xs text-base-content/40">
          <Loader2 class="w-3.5 h-3.5 animate-spin" />
          读取环境状态…
        </div>
        <template v-else>
          <!-- Env exists -->
          <div v-if="envStatus?.exists" class="flex items-center gap-3">
            <CheckCircle2 class="w-5 h-5 text-success shrink-0" />
            <div class="flex-1">
              <div class="text-sm font-medium">环境已创建</div>
              <div v-if="envStatus.path" class="text-xs font-mono text-base-content/40 break-all">
                {{ envStatus.path }}
              </div>
              <div v-if="envStatus.python_version" class="text-xs text-base-content/50 mt-0.5">
                Python {{ envStatus.python_version }}
              </div>
            </div>
          </div>

          <!-- Env not exists -->
          <div v-else class="flex items-center gap-3">
            <AlertTriangle class="w-5 h-5 text-warning shrink-0" />
            <div class="flex-1">
              <div class="text-sm font-medium">环境未创建</div>
              <div class="text-xs text-base-content/50 mt-0.5">
                为此 corp 创建专用持久 Python 环境
              </div>
            </div>
            <button
              type="button"
              class="btn btn-primary btn-sm gap-1.5"
              :disabled="creatingEnv"
              @click="handleCreateEnv"
            >
              <Loader2 v-if="creatingEnv" class="w-3.5 h-3.5 animate-spin" />
              <Plus v-else class="w-3.5 h-3.5" />
              创建环境
            </button>
          </div>
        </template>

        <div v-if="envError" class="text-xs text-error flex items-center gap-1">
          <AlertTriangle class="w-3 h-3" />
          {{ envError }}
        </div>
        <div v-if="createEnvError" class="text-xs text-error flex items-center gap-1">
          <AlertTriangle class="w-3 h-3" />
          {{ createEnvError }}
        </div>
      </div>

      <!-- Package management (only when env exists) -->
      <template v-if="envExists">
        <!-- Package list -->
        <div class="mt-4">
          <div class="flex items-center justify-between mb-3">
            <h4 class="text-xs font-semibold uppercase tracking-wider text-base-content/40">
              已安装包
              <span v-if="packages.length" class="text-base-content/20 ml-1">{{ packages.length }}</span>
            </h4>
            <button
              type="button"
              class="btn btn-ghost btn-xs gap-1"
              :disabled="packagesLoading"
              @click="handleRefreshPackages"
            >
              <Loader2 v-if="packagesLoading" class="w-3 h-3 animate-spin" />
              <RefreshCw v-else class="w-3 h-3" />
              刷新
            </button>
          </div>

          <!-- Search filter -->
          <div class="flex items-center gap-2 mb-3">
            <div class="relative flex-1">
              <Search class="w-3.5 h-3.5 text-base-content/30 absolute left-3 top-1/2 -translate-y-1/2" />
              <input
                v-model="searchQuery"
                type="text"
                class="input input-bordered input-sm w-full pl-9"
                placeholder="搜索包…"
              />
            </div>
          </div>

          <div v-if="packagesLoading" class="flex justify-center py-6">
            <Loader2 class="w-6 h-6 animate-spin text-base-content/30" />
          </div>

          <div v-else-if="filteredPackages.length > 0" class="flex flex-col gap-1.5">
            <div
              v-for="pkg in filteredPackages"
              :key="pkg.name"
              class="bg-base-200 rounded-lg px-4 py-2.5 flex items-center gap-3"
            >
              <Package class="w-4 h-4 text-base-content/40 shrink-0" />
              <div class="flex-1 min-w-0">
                <span class="text-sm font-medium font-mono">{{ pkg.name }}</span>
                <span class="text-xs text-base-content/40 ml-2 font-mono">{{ pkg.version }}</span>
              </div>
              <button
                type="button"
                class="btn btn-ghost btn-xs btn-square text-error"
                :disabled="uninstallingPkg === pkg.name"
                :title="`卸载 ${pkg.name}`"
                @click="handleUninstall(pkg.name)"
              >
                <Loader2 v-if="uninstallingPkg === pkg.name" class="w-3.5 h-3.5 animate-spin" />
                <Trash2 v-else class="w-3.5 h-3.5" />
              </button>
            </div>
          </div>

          <div v-else class="bg-base-200 rounded-xl p-6 text-center">
            <Package class="w-8 h-8 text-base-content/15 mx-auto mb-2" />
            <p class="text-sm text-base-content/30">
              {{ searchQuery ? '没有匹配的包' : '暂无已安装的包' }}
            </p>
          </div>

          <div v-if="packagesError" class="text-xs text-error flex items-center gap-1 mt-2">
            <AlertTriangle class="w-3 h-3" />
            {{ packagesError }}
          </div>
          <div v-if="uninstallError" class="text-xs text-error flex items-center gap-1 mt-2">
            <AlertTriangle class="w-3 h-3" />
            {{ uninstallError }}
          </div>
        </div>

        <!-- Install package (DSN_32 §6.5 supply chain warning) -->
        <div class="mt-4">
          <h4 class="text-xs font-semibold uppercase tracking-wider text-base-content/40 mb-3">
            安装包
          </h4>
          <!-- Persistent supply chain warning banner -->
          <div class="border border-warning/40 bg-warning/5 rounded-lg p-3 flex items-start gap-2 mb-3">
            <AlertTriangle class="w-4 h-4 text-warning shrink-0 mt-0.5" />
            <div class="text-xs text-base-content/60">
              安装第三方包存在供应链风险，请仅安装可信来源的包
            </div>
          </div>
          <div class="flex gap-2">
            <input
              v-model="installInput"
              type="text"
              class="input input-bordered input-sm flex-1 font-mono"
              placeholder="包名（多个用空格分隔，如 httpx numpy）"
              @keyup.enter="handleInstall"
            />
            <button
              type="button"
              class="btn btn-primary btn-sm gap-1.5"
              :disabled="installing || !installInput.trim()"
              @click="handleInstall"
            >
              <Loader2 v-if="installing" class="w-3.5 h-3.5 animate-spin" />
              <Plus v-else class="w-3.5 h-3.5" />
              安装
            </button>
          </div>
          <div v-if="installOk" class="text-xs text-success flex items-center gap-1 mt-2">
            <CheckCircle2 class="w-3.5 h-3.5" />
            安装成功，包列表已刷新
          </div>
          <div v-if="installError" class="text-xs text-error flex items-center gap-1 mt-2">
            <AlertTriangle class="w-3.5 h-3.5" />
            {{ installError }}
          </div>
        </div>
      </template>
    </section>

    <!-- No corp selected hint -->
    <section v-else>
      <div class="bg-base-200 rounded-xl p-6 text-center">
        <Package class="w-8 h-8 text-base-content/15 mx-auto mb-2" />
        <p class="text-sm text-base-content/30">请先选择目标公司</p>
      </div>
    </section>
  </div>
</template>
