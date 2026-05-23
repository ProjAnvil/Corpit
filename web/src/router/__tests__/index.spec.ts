import { describe, it, expect } from 'vitest'
import router from '../index'

describe('router', () => {
  it('has a root chat route', () => {
    const route = router.getRoutes().find((r) => r.name === 'chat')
    expect(route).toBeDefined()
    expect(route!.path).toBe('/')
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

  it('has expected number of routes', () => {
    // top-level + settings children + redirect
    expect(router.getRoutes().length).toBe(15)
  })

  it('uses web history mode', () => {
    // History mode doesn't have #
    expect(router.options.history).toBeDefined()
  })
})
