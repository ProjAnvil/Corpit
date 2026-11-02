<script setup lang="ts">
import { Plus, Users, ListTodo, ArrowRight } from 'lucide-vue-next'

/**
 * DashboardCtaBar — primary action strip (DSN_29 §4.4).
 *
 * Three CTAs with explicit visual hierarchy:
 *   - Create group chat (btn-primary): opens CreateRoomDialog (managed by parent).
 *   - View team (btn-outline): → /agents
 *   - View tasks (btn-ghost):   → /tasks
 *
 * The "create" action emits an event rather than owning the dialog, so the
 * parent DashboardView can mount <CreateRoomDialog/> once and reuse the
 * existing @created → router.push('/chat/:id') flow.
 */
const emit = defineEmits<{
  create: []
  navigate: [path: string]
}>()
</script>

<template>
  <section class="flex flex-wrap items-center gap-2">
    <button
      class="btn btn-primary btn-sm gap-1"
      data-testid="cta-create"
      @click="emit('create')"
    >
      <Plus class="w-4 h-4" />
      创建群聊
    </button>
    <button
      class="btn btn-outline btn-sm gap-1"
      data-testid="cta-team"
      @click="emit('navigate', '/agents')"
    >
      <Users class="w-4 h-4" />
      查看团队
      <ArrowRight class="w-3 h-3" />
    </button>
    <button
      class="btn btn-ghost btn-sm gap-1"
      data-testid="cta-tasks"
      @click="emit('navigate', '/tasks')"
    >
      <ListTodo class="w-4 h-4" />
      查看任务
      <ArrowRight class="w-3 h-3" />
    </button>
  </section>
</template>
