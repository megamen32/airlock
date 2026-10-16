interface TranscriptPart {
  type?: string
  text?: unknown
}

// Typed reasoning remains in durable parts. Only its visible text projection
// replaces flattened content; ordinary untyped answers retain their fallback.
export function visibleAssistantText(content: string, parts: readonly TranscriptPart[] | null): string {
  if (!parts?.some(part => part.type === 'reasoning')) return content
  return parts.filter(part => part.type === 'text' && typeof part.text === 'string')
    .map(part => part.text).join('')
}
