import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const { get, post, remove, loadFirst, wsHandlers, onMessage } = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  remove: vi.fn(),
  loadFirst: vi.fn(),
  wsHandlers: new Map<string, Array<(payload: unknown, env: any) => void>>(),
  onMessage: vi.fn((type: string, handler: (payload: unknown, env: any) => void) => {
    const handlers = wsHandlers.get(type) ?? []
    handlers.push(handler)
    wsHandlers.set(type, handlers)
    return vi.fn()
  }),
}))

vi.mock('@/api/client', () => ({ default: { get, post, delete: remove } }))
vi.mock('@/api/ws', () => ({ ws: { onMessage } }))
vi.mock('@/i18n', () => ({ useAirlockI18n: () => ({ t: (id: string) => id }) }))
vi.mock('@/stores/conversationFeed', () => ({
  useConversationFeedStore: () => ({ loadFirst }),
}))

import { useChatStore } from './chat'

describe('ADK pilot cancellation races', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    get.mockReset()
    post.mockReset()
    remove.mockReset()
    remove.mockResolvedValue({})
    wsHandlers.clear()
  })

  function emit(type: string, payload: unknown) {
    for (const handler of wsHandlers.get(type) ?? []) {
      handler(payload, { topicId: 'agent-1', conversationId: 'conv-1' })
    }
  }

  async function loadedChat() {
    get
      .mockResolvedValueOnce({
        data: { conversations: [{ id: 'conv-1', agentId: 'agent-1', source: 'web' }] },
      })
      .mockResolvedValueOnce({
        data: {
          conversation: { id: 'conv-1', agentId: 'agent-1', source: 'web' },
          messages: [],
        },
      })
    const chat = useChatStore()
    await chat.loadConversation('agent-1', 'conv-1')
    chat.initListeners()
    return chat
  }

  // Focused integration: real store, HTTP admission/DELETE and WS ordering.
  // Detect stale cancellation/admission writes; expected 1s/max10s.
  it('does not rebind a cancelled admission POST over the next reply or accept late original events', async () => {
    const chat = await loadedChat()
    let oldResponse!: (value: any) => void
    post.mockReturnValueOnce(new Promise(resolve => { oldResponse = resolve }))
    const first = chat.sendMessage('agent-1', 'first')
    emit('run.started', { runId: 'cancelled-run' })
    await chat.cancelRun()
    expect(remove).toHaveBeenCalledExactlyOnceWith('/api/v1/runs/cancelled-run')
    post.mockResolvedValueOnce({ data: { runId: 'next-run', conversationId: 'conv-1' } })
    await chat.sendMessage('agent-1', 'next')
    emit('run.started', { runId: 'next-run' })
    emit('run.text_delta', { runId: 'next-run', text: 'new reply' })
    oldResponse({ data: { runId: 'cancelled-run', conversationId: 'conv-1' } }); await first
    for (const type of ['run.started', 'run.text_delta', 'run.complete', 'run.error']) emit(type, { runId: 'cancelled-run', text: 'late old text', error: 'late error' })
    expect(chat.currentRunId).toBe('next-run'); expect(chat.streamingText).toBe('new reply')
    emit('run.complete', { runId: 'next-run' })
    expect(chat.messages.some(m => m.content === 'new reply')).toBe(true)
    expect(chat.messages.some(m => m.content.includes('late'))).toBe(false)
  })

  it('ignores a cancelled POST rejection without clearing the next run or restoring old input', async () => {
    const chat = await loadedChat()
    let rejectPost!: (reason: Error) => void
    post.mockReturnValueOnce(new Promise((_resolve, reject) => { rejectPost = reject }))
    const first = chat.sendMessage('agent-1', 'cancelled input')
    emit('run.started', { runId: 'cancelled-run' })
    await chat.cancelRun()
    post.mockResolvedValueOnce({ data: { runId: 'next-run', conversationId: 'conv-1' } })
    await chat.sendMessage('agent-1', 'next input')
    rejectPost(new Error('late original failure'))
    await expect(first).resolves.toBeUndefined()
    expect(chat.currentRunId).toBe('next-run')
    expect(chat.sending).toBe(true)
    chat.cleanup()
  })

  it('keeps the new cancellation pending when the previous DELETE settles late', async () => {
    const chat = await loadedChat()
    let oldDelete!: () => void, nextDelete!: () => void
    remove.mockReturnValueOnce(new Promise<void>(resolve => { oldDelete = resolve }))
    emit('run.started', { runId: 'first-run' })
    const firstCancel = chat.cancelRun()
    post.mockResolvedValueOnce({ data: { runId: 'next-run', conversationId: 'conv-1' } })
    await chat.sendMessage('agent-1', 'next')
    expect(chat.cancelling).toBe(false)
    remove.mockReturnValueOnce(new Promise<void>(resolve => { nextDelete = resolve }))
    const nextCancel = chat.cancelRun()
    expect(remove).toHaveBeenLastCalledWith('/api/v1/runs/next-run')
    expect(chat.cancelling).toBe(true)
    oldDelete(); await firstCancel; expect(chat.cancelling).toBe(true)
    nextDelete(); await nextCancel; expect(chat.cancelling).toBe(false)
  })

})
