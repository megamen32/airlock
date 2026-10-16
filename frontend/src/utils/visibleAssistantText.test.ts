import { describe, expect, it } from 'vitest'
import { visibleAssistantText } from './visibleAssistantText'

describe('visible assistant text', () => {
  it('projects ordered text without mutating typed history', () => {
    const parts = Object.freeze([
      Object.freeze({ type: 'reasoning', text: 'private' }),
      Object.freeze({ type: 'text', text: 'first' }),
      Object.freeze({ type: 'tool-call' }),
      Object.freeze({ type: 'text', text: ' second' }),
      Object.freeze({ type: 'text', text: 123 }),
    ])
    expect(visibleAssistantText('private first second', parts)).toBe('first second')
    expect(parts[0]!.text).toBe('private')
    expect(visibleAssistantText('private', [{ type: 'reasoning', text: 'private' }])).toBe('')
  })

  it('retains content when no typed reasoning is present', () => {
    for (const parts of [null, [], [{ type: 'text', text: 'typed' }], [{ type: 'tool-call' }]]) {
      expect(visibleAssistantText('original', parts)).toBe('original')
    }
  })
})
