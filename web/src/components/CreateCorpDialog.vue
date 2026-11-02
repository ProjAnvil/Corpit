<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { useCorpStore } from '@/stores/corp'
import { listCorpTemplates } from '@/api/client'
import { X, Check, AlertTriangle, Loader2 } from 'lucide-vue-next'
import type { CorpTemplate } from '@/types'

const emit = defineEmits<{
  close: []
  /** The corp already exists server-side; the name lets the caller report
   *  "created but not switched" instead of implying it was not created. */
  created: [corpId: string, corpName: string]
}>()

const corpStore = useCorpStore()

const templates = ref<CorpTemplate[]>([])
const templatesLoading = ref(true)
/** Set when GET /corp-templates fails — creating without a template would
 *  be a guess, so creation is blocked instead of silently POSTing an empty corp. */
const templatesError = ref('')

const selectedTemplateId = ref('')
const name = ref('')
const mission = ref('')
const creating = ref(false)
const error = ref('')

onMounted(async () => {
  try {
    const res = await listCorpTemplates()
    templates.value = res.templates ?? []
    const fallback = templates.value.find((t) => t.default)
    selectTemplate(fallback?.id ?? '')
  } catch (e) {
    templatesError.value = (e as Error).message
  } finally {
    templatesLoading.value = false
  }
})

/** Set once the user types in the mission box — their text then wins. */
const missionEdited = ref(false)

function selectTemplate(id: string) {
  selectedTemplateId.value = id
  // Mission follows the template until the user edits it themselves: re-clicking
  // the selected card (or switching templates) must not silently discard their text.
  if (missionEdited.value) return
  mission.value = templates.value.find((t) => t.id === id)?.mission ?? ''
}

async function handleCreate() {
  if (!name.value.trim()) {
    error.value = '请输入公司名称'
    return
  }
  creating.value = true
  error.value = ''
  try {
    const corp = await corpStore.createCorp(
      name.value.trim(),
      mission.value.trim(),
      selectedTemplateId.value || undefined,
    )
    emit('created', corp.id, corp.name)
    emit('close')
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    creating.value = false
  }
}
</script>

<template>
  <dialog class="modal modal-open" @keydown.esc="emit('close')">
    <div class="modal-box w-[560px] max-w-xl">
      <!-- Header -->
      <div class="flex items-center justify-between mb-4">
        <h3 class="font-bold text-lg">新建公司</h3>
        <button class="btn btn-sm btn-circle btn-ghost" aria-label="关闭" @click="emit('close')">
          <X class="w-4 h-4" />
        </button>
      </div>

      <!-- Body -->
      <div class="flex flex-col gap-4">
        <div class="form-control">
          <label class="label">
            <span class="label-text text-xs font-semibold uppercase tracking-wider">选择模板</span>
          </label>

          <div v-if="templatesLoading" class="flex items-center gap-2 text-sm text-base-content/50 px-1 py-3">
            <Loader2 class="w-4 h-4 animate-spin" />
            加载模板…
          </div>

          <div
            v-else-if="templatesError"
            class="flex items-start gap-2 text-sm text-error px-3 py-2 bg-error/10 rounded-lg"
          >
            <AlertTriangle class="w-4 h-4 mt-0.5 flex-shrink-0" />
            <span>模板列表加载失败（{{ templatesError }}），请关闭后重试。</span>
          </div>

          <div v-else class="flex flex-col gap-1.5 max-h-[240px] overflow-y-auto" role="radiogroup" aria-label="选择模板">
            <button
              v-for="t in templates"
              :key="t.id"
              type="button"
              role="radio"
              :aria-checked="selectedTemplateId === t.id"
              class="flex items-start gap-2 px-3 py-2 rounded-lg cursor-pointer transition-colors border text-left w-full"
              :class="selectedTemplateId === t.id
                ? 'bg-primary/10 border-primary'
                : 'border-base-300 hover:bg-base-300'"
              @click="selectTemplate(t.id)"
            >
              <div
                class="w-4.5 h-4.5 rounded-full border flex items-center justify-center flex-shrink-0 mt-0.5"
                :class="selectedTemplateId === t.id
                  ? 'bg-primary border-primary text-primary-content'
                  : 'border-base-300'"
              >
                <Check v-if="selectedTemplateId === t.id" class="w-3 h-3" />
              </div>
              <div class="flex-1 min-w-0">
                <div class="flex items-center gap-1.5">
                  <span class="text-sm font-medium">{{ t.name }}</span>
                  <span v-if="t.default" class="badge badge-xs badge-primary">默认</span>
                </div>
                <div class="text-xs text-base-content/50 mt-0.5">{{ t.summary }}</div>
                <div class="text-xs text-base-content/40 mt-1">
                  {{ t.departments }} 个部门 · {{ t.roles }} 个岗位 · 预置 {{ t.team }} 人
                </div>
              </div>
            </button>
          </div>
        </div>

        <div class="form-control">
          <label class="label">
            <span class="label-text text-xs font-semibold uppercase tracking-wider">公司名称 *</span>
          </label>
          <input
            v-model="name"
            type="text"
            placeholder="例如：星尘科技"
            class="input input-bordered w-full"
          />
        </div>

        <div class="form-control">
          <label class="label">
            <span class="label-text text-xs font-semibold uppercase tracking-wider">公司使命</span>
          </label>
          <textarea
            v-model="mission"
            placeholder="公司存在的理由与长期目标..."
            class="textarea textarea-bordered w-full"
            rows="2"
            @input="missionEdited = true"
          ></textarea>
          <span class="label-text-alt text-base-content/40 mt-1">选择模板时自动填充，手动修改后不再覆盖</span>
        </div>

        <div v-if="error" class="text-error text-sm">{{ error }}</div>
      </div>

      <!-- Footer -->
      <div class="modal-action">
        <button class="btn btn-ghost" @click="emit('close')">取消</button>
        <button
          class="btn btn-primary"
          :disabled="creating || !!templatesError || templatesLoading"
          @click="handleCreate"
        >
          <span v-if="creating" class="loading loading-spinner loading-xs"></span>
          {{ creating ? '创建中...' : '创建公司' }}
        </button>
      </div>
    </div>
    <form method="dialog" class="modal-backdrop">
      <button @click="emit('close')">close</button>
    </form>
  </dialog>
</template>
