// @vitest-environment jsdom
import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import PrimeVue from 'primevue/config'
import { createAirlockI18n } from '@/i18n'
import communityDistribution from '@/i18n/distributions/community'

const { get, post, remove, handlers } = vi.hoisted(() => ({
  get: vi.fn(), post: vi.fn(), remove: vi.fn(), handlers: new Map<string, ((payload: any, env: any) => void)[]>(),
}))
vi.mock('@/api/client', () => ({ default: { get, post, delete: remove } }))
vi.mock('@/api/ws', () => ({ ws: { onMessage: (type: string, fn: any) => {
  handlers.set(type, [...(handlers.get(type) ?? []), fn]); return () => handlers.set(type, (handlers.get(type) ?? []).filter(h => h !== fn))
} } }))
vi.mock('vue-router', () => ({ useRoute: () => ({ params: { id: 'agent-1' }, query: { c: 'conv-1' } }), useRouter: () => ({ replace: vi.fn() }) }))
vi.mock('primevue/usetoast', () => ({ useToast: () => ({ add: vi.fn() }) }))
vi.mock('@/stores/agents', () => ({ useAgentsStore: () => ({ agents: [{ id: 'agent-1', name: 'ADK Lab', status: 'active' }] }) }))
vi.mock('@/stores/conversationFeed', () => ({ useConversationFeedStore: () => ({ loadFirst: vi.fn() }) }))
import AgentChatView from './AgentChatView.vue'
import { useChatStore } from '@/stores/chat'

// Focused integration: real mounted view + Pinia store + DOM buttons, mocked
// HTTP/WS transports only. Expected 5s/max50s; source setup budget300/3000s.
describe('AgentChatView active-run controls and transcript', () => {
  let wrapper: VueWrapper | undefined
  let snapshot: Record<string, unknown>
  beforeEach(() => {
    setActivePinia(createPinia()); vi.clearAllMocks(); handlers.clear()
    snapshot = { messages: [] }
    get.mockImplementation((url: string) => Promise.resolve({ data: url.endsWith('/conversations') ? { conversations: [{ id: 'conv-1', source: 'web' }] } : snapshot }))
    remove.mockResolvedValue({})
    class Observer { observe() {} disconnect() {} unobserve() {} }
    vi.stubGlobal('IntersectionObserver', Observer); vi.stubGlobal('ResizeObserver', Observer)
    vi.stubGlobal('requestAnimationFrame', (fn: FrameRequestCallback) => { fn(0); return 1 })
  })
  afterEach(() => { wrapper?.unmount(); wrapper = undefined; vi.unstubAllGlobals() })
  async function open() {
    wrapper = mount(AgentChatView, { global: { plugins: [PrimeVue, createAirlockI18n(communityDistribution, { document, preferredLocales: ['en'] })], stubs: { RouterLink: true, ToolBadge: { template: '<div>tool-result</div>' } } } })
    await flushPromises(); return useChatStore()
  }
  const cancels = () => wrapper!.findAll('button').filter(b => b.text().includes('Cancel'))
  function emit(type: string, payload: any) { for (const h of handlers.get(type) ?? []) h(payload, { topicId: 'agent-1', conversationId: 'conv-1' }) }

  it('cancels an admitted run before output, with no guessed pre-admission ID', async () => {
    const chat = await open()
    let respond!: (value: any) => void
    post.mockReturnValueOnce(new Promise(resolve => { respond = resolve }))
    const send = chat.sendMessage('agent-1', 'long request')
    await flushPromises(); expect(cancels()).toHaveLength(0)
    emit('run.started', { runId: 'run-1' }); await flushPromises()
    expect(chat.streamingBlocks).toHaveLength(0)
    expect(cancels()).toHaveLength(1)
    await cancels()[0]!.trigger('click'); await flushPromises()
    expect(remove).toHaveBeenCalledExactlyOnceWith('/api/v1/runs/run-1')
    expect(chat.sending).toBe(false)
    expect(cancels()).toHaveLength(0)
    await wrapper!.get('textarea').setValue('next request')
    expect(wrapper!.find('button .pi-send').element.closest('button')!.disabled).toBe(false)
    post.mockResolvedValueOnce({ data: { runId: 'run-2', conversationId: 'conv-1' } })
    await wrapper!.find('button .pi-send').trigger('click'); await flushPromises()
    expect(post).toHaveBeenLastCalledWith('/api/v1/agents/agent-1/prompt', { message: 'next request', conversationId: 'conv-1' })
    emit('run.started', { runId: 'run-2' })
    emit('run.text_delta', { runId: 'run-2', text: 'Next answer' })
    respond({ data: { runId: 'run-1', conversationId: 'conv-1' } }); await send
    emit('run.text_delta', { runId: 'run-1', text: 'Late cancelled text' }); await flushPromises()
    expect(chat.currentRunId).toBe('run-2')
    expect(wrapper!.text()).toContain('Next answer')
    expect(wrapper!.text()).not.toContain('Late cancelled text')
  })
  it('shows one cancel with output, hides it for confirmation and disables a pending cancel', async () => {
    snapshot = { messages: [], inFlightRunId: 'run-1' }
    const chat = await open()
    expect(cancels()).toHaveLength(1)
    emit('run.text_delta', { runId: 'run-1', text: 'partial' }); await flushPromises()
    expect(cancels()).toHaveLength(1)
    chat.cancelling = true; await flushPromises()
    expect(cancels()[0]!.attributes('disabled')).toBeDefined()
    chat.cancelling = false
    emit('run.confirmation_required', { runId: 'run-1', toolCallId: '', permission: 'write', patterns: [], code: '{}' }); await flushPromises()
    expect(cancels()).toHaveLength(0)
    expect(wrapper!.text()).toContain('Approve')
  })
  it('restores no-output cancellation after reload and keeps terminal cancellation idle', async () => {
    snapshot = { messages: [], inFlightRunId: 'run-reloaded' }
    await open(); expect(cancels()).toHaveLength(1)
    wrapper!.unmount(); wrapper = undefined
    snapshot = { messages: [{ id: 'cancelled', role: 'assistant', source: 'error', content: 'Cancelled by user', seq: '1' }] }
    const chat = await open(); expect(chat.sending).toBe(false); expect(cancels()).toHaveLength(0)
    expect(wrapper!.text()).toContain('Cancelled by user')
  })
  it('renders final text and tools but never typed reasoning fallback, without changing parts', async () => {
    const thought = JSON.stringify([{ type: 'reasoning', text: 'private thought' }])
    snapshot = { messages: [
      { id: 'thought', role: 'assistant', runId: 'run-1', content: 'private thought', parts: thought, seq: '1' },
      { id: 'call', role: 'assistant', runId: 'run-1', parts: JSON.stringify([{ type: 'tool-call', toolCallId: 'call-1', toolName: 'adk_sum', args: { values: [17,25] } }]), seq: '2' },
      { id: 'result', role: 'tool', runId: 'run-1', parts: JSON.stringify([{ type: 'tool-result', toolCallId: 'call-1', toolName: 'adk_sum', output: { type: 'text', value: '42' } }]), seq: '3' },
      { id: 'answer', role: 'assistant', runId: 'run-1', content: 'Answer 42', parts: JSON.stringify([{ type: 'text', text: 'Answer 42' }]), seq: '4' },
    ] }
    const chat = await open()
    expect(wrapper!.text()).not.toContain('private thought')
    expect(wrapper!.text()).toContain('Answer 42'); expect(wrapper!.text()).toContain('tool-result')
    expect(chat.messages[0]!.parts).toBe(thought)
  })
})
