import { describe, expect, it } from 'vitest'
import { createRequestEpoch } from './requestEpoch'

describe('request epochs', () => {
  it('invalidates pending replies on a newer request, cancellation, or cleanup', () => {
    const requests = createRequestEpoch()
    const first = requests.advance()
    expect(requests.isCurrent(first)).toBe(true)
    const next = requests.advance()
    expect(requests.isCurrent(first)).toBe(false)
    expect(requests.isCurrent(next)).toBe(true)
    requests.advance()
    expect(requests.isCurrent(first)).toBe(false)
    expect(requests.isCurrent(next)).toBe(false)
  })

  it('keeps stores and prompt/cancellation lifecycles independent', () => {
    const prompt = createRequestEpoch(), cancellation = createRequestEpoch(), otherStore = createRequestEpoch()
    const p = prompt.advance(), c = cancellation.advance(), other = otherStore.advance()
    cancellation.advance()
    expect(cancellation.isCurrent(c)).toBe(false)
    expect(prompt.isCurrent(p)).toBe(true)
    expect(otherStore.isCurrent(other)).toBe(true)
    prompt.advance()
    expect(otherStore.isCurrent(other)).toBe(true)
  })
})
