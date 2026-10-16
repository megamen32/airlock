import { describe, expect, it } from 'vitest'
import type { AgentMessageInfo } from '@/gen/airlock/v1/types_pb'
import type { AirlockI18nComposable } from '@/i18n'
import { enrichMessages } from './messageGroup'
const t = ((id: string) => id) as AirlockI18nComposable['t']
describe('ADK pilot reasoning projection', () => {
  it('uses typed visible text instead of flattened reasoning content, including reasoning-only rows', () => {
    const parts = JSON.stringify([{ type: 'reasoning', text: 'private analysis' }])
    const messages = [
      { id: 'thought', role: 'assistant', runId: 'r', content: 'private analysis', parts },
      { id: 'answer', role: 'assistant', runId: 'r', content: 'private analysis\nFinal answer', parts: JSON.stringify([{ type: 'reasoning', text: 'private analysis' }, { type: 'text', text: 'Final answer' }]) },
      { id: 'plain', role: 'assistant', content: 'English final answer remains unchanged' },
    ] as AgentMessageInfo[]
    enrichMessages(messages, t)
    expect((messages[0] as any).blocks).toEqual([{ kind: 'text', text: 'Final answer' }])
    expect(messages[0]!.content).toBe('Final answer')
    expect(messages[0]!.parts).toBe(parts)
    expect(messages[2]!.content).toBe('English final answer remains unchanged')
    const onlyThought = [{ id: 'only', role: 'assistant', content: 'private analysis', parts }] as AgentMessageInfo[]
    enrichMessages(onlyThought, t); expect(onlyThought[0]!.content).toBe('')
  })

})
