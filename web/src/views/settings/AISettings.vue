<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useSettingsStore } from '@/stores/settings'
import type { AgentBackend, LangChainPartner } from '@/types'
import { Cpu, Zap, FileText, Bot, Blocks, Cloud, Server } from 'lucide-vue-next'

const settingsStore = useSettingsStore()
const saving = ref(false)
const success = ref('')

onMounted(() => {
  if (!settingsStore.loaded) {
    settingsStore.fetchAISettings()
  }
})

async function toggleStreamOutput(enabled: boolean) {
  saving.value = true
  success.value = ''
  try {
    await settingsStore.setStreamOutput(enabled)
    success.value = '保存成功'
    setTimeout(() => (success.value = ''), 2000)
  } catch {
    // revert visual
  } finally {
    saving.value = false
  }
}

async function selectAgentBackend(backend: AgentBackend) {
  saving.value = true
  success.value = ''
  try {
    await settingsStore.setAgentBackend(backend)
    success.value = '保存成功'
    setTimeout(() => (success.value = ''), 2000)
  } catch {
    // revert visual
  } finally {
    saving.value = false
  }
}

async function selectLangChainPartner(partner: LangChainPartner) {
  saving.value = true
  success.value = ''
  try {
    await settingsStore.setLangChainPartner(partner)
    success.value = '保存成功'
    setTimeout(() => (success.value = ''), 2000)
  } catch {
    // revert visual
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <div class="flex flex-col gap-6">
    <div>
      <h2 class="text-lg font-bold">AI 设置</h2>
      <p class="text-sm text-base-content/50 mt-1">配置 AI 模型的全局行为偏好</p>
    </div>

    <section>
      <h3 class="text-xs font-semibold uppercase tracking-wider text-base-content/40 mb-3">输出模式</h3>

      <div class="flex flex-col gap-2">
        <!-- Streaming option -->
        <label
          class="flex items-start gap-4 p-4 rounded-xl cursor-pointer transition-colors border"
          :class="settingsStore.streamOutput
            ? 'bg-primary/5 border-primary/30'
            : 'bg-base-200 border-base-300 hover:bg-base-300'"
        >
          <input
            type="radio"
            name="output-mode"
            class="radio radio-primary mt-0.5"
            :checked="settingsStore.streamOutput"
            :disabled="saving"
            @change="toggleStreamOutput(true)"
          />
          <div class="flex-1">
            <div class="flex items-center gap-2">
              <Zap class="w-4 h-4 text-primary" />
              <span class="text-sm font-semibold">流式输出</span>
              <span class="badge badge-xs badge-primary">推荐</span>
            </div>
            <p class="text-xs text-base-content/50 mt-1">
              Agent 回复时逐字呈现，体验更流畅自然。适合交互式对话场景。
            </p>
          </div>
        </label>

        <!-- Whole output option -->
        <label
          class="flex items-start gap-4 p-4 rounded-xl cursor-pointer transition-colors border"
          :class="!settingsStore.streamOutput
            ? 'bg-primary/5 border-primary/30'
            : 'bg-base-200 border-base-300 hover:bg-base-300'"
        >
          <input
            type="radio"
            name="output-mode"
            class="radio radio-primary mt-0.5"
            :checked="!settingsStore.streamOutput"
            :disabled="saving"
            @change="toggleStreamOutput(false)"
          />
          <div class="flex-1">
            <div class="flex items-center gap-2">
              <FileText class="w-4 h-4 text-base-content/60" />
              <span class="text-sm font-semibold">整段输出</span>
            </div>
            <p class="text-xs text-base-content/50 mt-1">
              Agent 生成完整回复后一次性展示。消息呈现更完整，适合长文本生成。
            </p>
          </div>
        </label>
      </div>
    </section>

    <section>
      <h3 class="text-xs font-semibold uppercase tracking-wider text-base-content/40 mb-3">代理引擎</h3>

      <div class="flex flex-col gap-2">
        <!-- Claude Agent SDK option -->
        <label
          class="flex items-start gap-4 p-4 rounded-xl cursor-pointer transition-colors border"
          :class="settingsStore.agentBackend === 'claude_sdk'
            ? 'bg-primary/5 border-primary/30'
            : 'bg-base-200 border-base-300 hover:bg-base-300'"
        >
          <input
            type="radio"
            name="agent-backend"
            class="radio radio-primary mt-0.5"
            :checked="settingsStore.agentBackend === 'claude_sdk'"
            :disabled="saving"
            @change="selectAgentBackend('claude_sdk')"
          />
          <div class="flex-1">
            <div class="flex items-center gap-2">
              <Bot class="w-4 h-4 text-primary" />
              <span class="text-sm font-semibold">Claude Agent SDK</span>
              <span class="badge badge-xs badge-primary">默认</span>
            </div>
            <p class="text-xs text-base-content/50 mt-1">
              以子进程方式运行 Claude CLI，具备完整的工具生态、权限分级与沙箱强制能力。
            </p>
          </div>
        </label>

        <!-- LangChain option -->
        <label
          class="flex items-start gap-4 p-4 rounded-xl cursor-pointer transition-colors border"
          :class="settingsStore.agentBackend === 'langchain'
            ? 'bg-primary/5 border-primary/30'
            : 'bg-base-200 border-base-300 hover:bg-base-300'"
        >
          <input
            type="radio"
            name="agent-backend"
            class="radio radio-primary mt-0.5"
            :checked="settingsStore.agentBackend === 'langchain'"
            :disabled="saving"
            @change="selectAgentBackend('langchain')"
          />
          <div class="flex-1">
            <div class="flex items-center gap-2">
              <Blocks class="w-4 h-4 text-base-content/60" />
              <span class="text-sm font-semibold">LangChain</span>
            </div>
            <p class="text-xs text-base-content/50 mt-1">
              进程内运行的 langchain-golang Agent 循环，无需 Claude CLI，支持 Anthropic / OpenAI / Ollama 模型后端。
            </p>
          </div>
        </label>
      </div>

      <!-- LangChain model partner -->
      <div v-if="settingsStore.agentBackend === 'langchain'" class="mt-4">
        <h4 class="text-xs font-semibold uppercase tracking-wider text-base-content/40 mb-3">模型后端</h4>
        <div class="bg-base-200 rounded-xl p-4 flex flex-col gap-2">
          <!-- Anthropic -->
          <label
            class="flex items-center gap-3 p-3 rounded-lg cursor-pointer border"
            :class="settingsStore.langChainPartner === 'anthropic'
              ? 'bg-primary/5 border-primary/30'
              : 'bg-base-100 border-base-300 hover:bg-base-300'"
          >
            <input
              type="radio"
              name="langchain-partner"
              class="radio radio-primary radio-sm"
              :checked="settingsStore.langChainPartner === 'anthropic'"
              :disabled="saving"
              @change="selectLangChainPartner('anthropic')"
            />
            <div class="flex-1">
              <div class="flex items-center gap-2">
                <Cloud class="w-4 h-4 text-primary" />
                <span class="text-sm font-medium">Anthropic</span>
              </div>
              <div class="text-xs text-base-content/50">Claude 系列模型，复用 Anthropic provider 配置</div>
            </div>
          </label>

          <!-- OpenAI -->
          <label
            class="flex items-center gap-3 p-3 rounded-lg cursor-pointer border"
            :class="settingsStore.langChainPartner === 'openai'
              ? 'bg-primary/5 border-primary/30'
              : 'bg-base-100 border-base-300 hover:bg-base-300'"
          >
            <input
              type="radio"
              name="langchain-partner"
              class="radio radio-primary radio-sm"
              :checked="settingsStore.langChainPartner === 'openai'"
              :disabled="saving"
              @change="selectLangChainPartner('openai')"
            />
            <div class="flex-1">
              <div class="flex items-center gap-2">
                <Cpu class="w-4 h-4 text-base-content/60" />
                <span class="text-sm font-medium">OpenAI</span>
              </div>
              <div class="text-xs text-base-content/50">GPT 系列模型，复用 OpenAI provider 配置的 API Key</div>
            </div>
          </label>

          <!-- Ollama -->
          <label
            class="flex items-center gap-3 p-3 rounded-lg cursor-pointer border"
            :class="settingsStore.langChainPartner === 'ollama'
              ? 'bg-primary/5 border-primary/30'
              : 'bg-base-100 border-base-300 hover:bg-base-300'"
          >
            <input
              type="radio"
              name="langchain-partner"
              class="radio radio-primary radio-sm"
              :checked="settingsStore.langChainPartner === 'ollama'"
              :disabled="saving"
              @change="selectLangChainPartner('ollama')"
            />
            <div class="flex-1">
              <div class="flex items-center gap-2">
                <Server class="w-4 h-4 text-base-content/60" />
                <span class="text-sm font-medium">Ollama</span>
              </div>
              <div class="text-xs text-base-content/50">本地模型服务，无需 API Key</div>
            </div>
          </label>
        </div>
      </div>

      <p class="text-xs text-base-content/40 mt-3">
        单个 Agent 可在其自身设置中覆盖此处选择的引擎。
      </p>

      <div v-if="success" class="mt-3 text-sm text-success">{{ success }}</div>
    </section>
  </div>
</template>
