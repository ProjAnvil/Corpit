<script setup lang="ts">
import { onMounted, ref, computed } from 'vue'
import { ShieldCheck, ShieldAlert, KeyRound, Loader2, CheckCircle2 } from 'lucide-vue-next'
import { getEncryptionStatus, generateEncryptionKey } from '@/api/client'
import type { EncryptionStatus } from '@/types'

const status = ref<EncryptionStatus | null>(null)
const loading = ref(true)
const actionLoading = ref(false)
const errorMsg = ref('')
const successMsg = ref('')

async function load() {
  loading.value = true
  errorMsg.value = ''
  try {
    status.value = await getEncryptionStatus()
  } catch (err: unknown) {
    errorMsg.value = err instanceof Error ? err.message : '加载加密状态失败'
  } finally {
    loading.value = false
  }
}

onMounted(load)

const initialized = computed(() => status.value?.initialized ?? false)
const encryptedCount = computed(() => status.value?.encrypted_count ?? 0)

// Rotation is allowed only when no provider config stores an encrypted key.
const rotationBlocked = computed(
  () => initialized.value && (status.value?.has_encrypted_data ?? false),
)

async function doGenerate() {
  actionLoading.value = true
  errorMsg.value = ''
  successMsg.value = ''
  try {
    await generateEncryptionKey()
    successMsg.value = initialized.value ? '加密密钥已重新生成' : '加密密钥已生成'
    await load()
    setTimeout(() => (successMsg.value = ''), 3000)
  } catch (err: unknown) {
    errorMsg.value = err instanceof Error ? err.message : '生成密钥失败'
  } finally {
    actionLoading.value = false
  }
}
</script>

<template>
  <div class="flex flex-col gap-6">
    <div>
      <h2 class="text-lg font-bold">安全设置</h2>
      <p class="text-sm text-base-content/50 mt-1">
        管理 API Key 加密密钥，用于安全存储各模型供应商的凭证
      </p>
    </div>

    <div v-if="loading" class="flex justify-center py-8">
      <Loader2 class="w-6 h-6 animate-spin text-base-content/30" />
    </div>

    <template v-else>
      <!-- Not initialized: warning + generate -->
      <section
        v-if="!initialized"
        class="border border-warning/40 bg-warning/5 rounded-xl p-5"
      >
        <div class="flex items-start gap-4">
          <div class="w-10 h-10 rounded-lg bg-warning/15 text-warning flex items-center justify-center shrink-0">
            <ShieldAlert class="w-5 h-5" />
          </div>
          <div class="flex-1">
            <div class="text-sm font-semibold">加密未初始化</div>
            <p class="text-xs text-base-content/60 mt-1 leading-relaxed">
              生成一对加密密钥后，即可在「模型服务」中配置 AI 供应商的 API Key。
              在此之前，任何需要保存 API Key 的操作都会失败。
            </p>

            <div v-if="errorMsg" class="text-xs text-error mt-3">{{ errorMsg }}</div>

            <button
              class="btn btn-warning btn-sm gap-1.5 mt-4"
              :disabled="actionLoading"
              @click="doGenerate"
            >
              <Loader2 v-if="actionLoading" class="w-4 h-4 animate-spin" />
              <KeyRound v-else class="w-4 h-4" />
              生成加密密钥
            </button>
          </div>
        </div>
      </section>

      <!-- Initialized: ready status -->
      <section
        v-else
        class="border border-success/30 bg-success/5 rounded-xl p-5"
      >
        <div class="flex items-start gap-4">
          <div class="w-10 h-10 rounded-lg bg-success/15 text-success flex items-center justify-center shrink-0">
            <ShieldCheck class="w-5 h-5" />
          </div>
          <div class="flex-1">
            <div class="text-sm font-semibold flex items-center gap-2">
              已就绪
              <CheckCircle2 class="w-4 h-4 text-success" />
            </div>
            <p class="text-xs text-base-content/60 mt-1">
              当前共有
              <span class="font-mono font-semibold">{{ encryptedCount }}</span>
              条已加密的 provider 密钥。
            </p>

            <div class="flex items-center gap-2 mt-4 flex-wrap">
              <!-- Rotation blocked: disabled with tooltip -->
              <div
                v-if="rotationBlocked"
                class="tooltip"
                :data-tip="`已有 ${encryptedCount} 条加密密钥，重新生成会导致它们全部失效。请先删除相关 provider 配置。`"
              >
                <button class="btn btn-ghost btn-sm gap-1.5" disabled>
                  <KeyRound class="w-4 h-4" />
                  重新生成密钥
                </button>
              </div>

              <!-- Rotation allowed -->
              <button
                v-else
                class="btn btn-ghost btn-sm gap-1.5"
                :disabled="actionLoading"
                @click="doGenerate"
              >
                <Loader2 v-if="actionLoading" class="w-4 h-4 animate-spin" />
                <KeyRound v-else class="w-4 h-4" />
                重新生成密钥
              </button>
            </div>

            <div v-if="errorMsg" class="text-xs text-error mt-3">{{ errorMsg }}</div>
            <div v-if="successMsg" class="text-xs text-success mt-3">{{ successMsg }}</div>
          </div>
        </div>
      </section>
    </template>
  </div>
</template>
