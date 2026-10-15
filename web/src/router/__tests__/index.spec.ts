import { describe, it, expect } from 'vitest'
import router from '../index'

describe('router', () => {
  it('redirects root to the dashboard', () => {
    const root = router.getRoutes().find((r) => r.path === '/')
    expect(root).toBeDefined()
    expect(root!.redirect).toBe('/dashboard')
  })

  it('has a chat route', () => {
    const route = router.getRoutes().find((r) => r.name === 'chat')
    expect(route).toBeDefined()
    expect(route!.path).toBe('/chat')
  })

  it('has a chat room route with id param', () => {
    const route = router.getRoutes().find((r) => r.name === 'chat-room')
    expect(route).toBeDefined()
    expect(route!.path).toBe('/chat/:id')
  })

  it('has an agents route', () => {
    const route = router.getRoutes().find((r) => r.name === 'agents')
    expect(route).toBeDefined()
    expect(route!.path).toBe('/agents')
  })

  it('has a tasks route', () => {
    const route = router.getRoutes().find((r) => r.name === 'tasks')
    expect(route).toBeDefined()
    expect(route!.path).toBe('/tasks')
  })

  it('has a language settings route', () => {
    const route = router.getRoutes().find((r) => r.name === 'settings-language')
    expect(route).toBeDefined()
    expect(route!.path).toBe('/settings/language')
  })

  it('has a permission boundary settings route', () => {
    const route = router.getRoutes().find((r) => r.name === 'settings-permissions')
    expect(route).toBeDefined()
    expect(route!.path).toBe('/settings/permissions')
  })

  it('has a python-bridge settings route', () => {
    const route = router.getRoutes().find((r) => r.name === 'settings-python-bridge')
    expect(route).toBeDefined()
    expect(route!.path).toBe('/settings/python-bridge')
  })

  it('has a decision settings route (DSN_44)', () => {
    const route = router.getRoutes().find((r) => r.name === 'settings-decision')
    expect(route).toBeDefined()
    expect(route!.path).toBe('/settings/decision')
  })

  it('has expected number of routes', () => {
    // top-level + settings children + redirect. Update this count when
    // adding/removing a route — the assertion guards against accidental
    // route regressions.
    expect(router.getRoutes().length).toBe(25)
  })

  it('uses web history mode', () => {
    // History mode doesn't have #
    expect(router.options.history).toBeDefined()
  })
})
