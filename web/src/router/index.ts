import { createRouter, createWebHistory } from 'vue-router'

const router = createRouter({
  history: createWebHistory(import.meta.env.BASE_URL),
  routes: [
    {
      path: '/',
      redirect: '/dashboard',
    },
    {
      path: '/dashboard',
      name: 'dashboard',
      component: () => import('@/views/DashboardView.vue'),
    },
    {
      path: '/chat',
      name: 'chat',
      component: () => import('@/views/ChatView.vue'),
    },
    {
      path: '/chat/:id',
      name: 'chat-room',
      component: () => import('@/views/ChatView.vue'),
    },
    {
      path: '/agents',
      name: 'agents',
      component: () => import('@/views/AgentsView.vue'),
    },
    {
      path: '/agents/:id',
      name: 'agent-detail',
      component: () => import('@/views/AgentsView.vue'),
    },
    {
      path: '/tasks',
      name: 'tasks',
      component: () => import('@/views/TasksView.vue'),
    },
    {
      path: '/relationships',
      name: 'relationships',
      component: () => import('@/views/RelationshipGraphView.vue'),
    },
    {
      path: '/thinking',
      name: 'thinking',
      component: () => import('@/views/ThinkingView.vue'),
    },
    {
      path: '/audit',
      name: 'audit',
      component: () => import('@/views/AuditLogView.vue'),
    },
    {
      path: '/monitor',
      name: 'monitor',
      component: () => import('@/views/PerfMonitorView.vue'),
    },
    {
      path: '/settings',
      component: () => import('@/views/SettingsView.vue'),
      children: [
        {
          path: '',
          redirect: '/settings/org',
        },
        {
          path: 'org',
          name: 'settings-org',
          component: () => import('@/views/settings/OrgOverview.vue'),
        },
        {
          path: 'providers',
          name: 'settings-providers',
          component: () => import('@/views/settings/ProvidersSettings.vue'),
        },
        {
          path: 'memory',
          name: 'settings-memory',
          component: () => import('@/views/settings/MemorySettings.vue'),
        },
        {
          path: 'decision',
          name: 'settings-decision',
          component: () => import('@/views/settings/DecisionSettings.vue'),
        },
        {
          path: 'security',
          name: 'settings-security',
          component: () => import('@/views/settings/SecuritySettings.vue'),
        },
        {
          path: 'permissions',
          name: 'settings-permissions',
          component: () => import('@/views/settings/PermissionBoundarySettings.vue'),
        },
        {
          path: 'skills',
          name: 'settings-skills',
          component: () => import('@/views/settings/SkillsSettings.vue'),
          // DSN_40: the skills center grew into the assembly center; keep the
          // legacy path and expose the new name as an alias.
          alias: '/settings/assembly',
        },
        {
          path: 'python-bridge',
          name: 'settings-python-bridge',
          component: () => import('@/views/settings/PythonBridgeSettings.vue'),
        },
        {
          path: 'ai',
          name: 'settings-ai',
          component: () => import('@/views/settings/AISettings.vue'),
        },
        {
          path: 'appearance',
          name: 'settings-appearance',
          component: () => import('@/views/settings/AppearanceSettings.vue'),
        },
        {
          path: 'language',
          name: 'settings-language',
          component: () => import('@/views/settings/LanguageSettings.vue'),
        },
      ],
    },
  ],
})

export default router
