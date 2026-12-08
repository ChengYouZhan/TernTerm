// splitThinking: split a model reply into its reasoning ("thinking") and its
// answer. Plain script (no imports/exports): sdk.ts inlines it into the
// plugin iframe, and thinking.test.mjs loads it under node.
//
// Local models show their reasoning in three ways:
//   1. <think>...</think> inline (and the LLM client turns reasoning_content
//      into this form too);
//   2. only "</think>": the chat template already put "<think>" in the
//      prompt (Qwen3 and others), so the reply starts inside the thinking;
//   3. an untagged header like "Thinking Process:" that is still streaming,
//      before the "</think>" of case 2 has arrived.
// For case 3 the caller passes {streaming: true}. Once the reply is complete
// and no end tag came, the text is shown as the answer, so a server that
// strips the tags can never hide an answer.
// eslint-disable-next-line no-unused-vars
function splitThinking(s, opts) {
  const THINK_HEADER = /^(?:thinking process|thought process|thinking|reasoning|思考過程|思考过程|思考)\s*[:：]/i
  const streaming = !!(opts && opts.streaming)
  const parts = []
  let thinkingOpen = false
  let body = String(s || '')

  const close = body.indexOf('</think>')
  const open = body.indexOf('<think>')
  if (close >= 0 && (open < 0 || open > close)) {
    const t = body.slice(0, close).trim()
    if (t) parts.push(t)
    body = body.slice(close + '</think>'.length)
  }

  body = body.replace(/<think>([\s\S]*?)(<\/think>|$)/g, (_, inner, end) => {
    if (!end) thinkingOpen = true
    const t = inner.trim()
    if (t) parts.push(t)
    return ''
  }).trim()

  if (streaming && !parts.length && THINK_HEADER.test(body)) {
    parts.push(body)
    body = ''
    thinkingOpen = true
  }
  return {thinking: parts.join('\n\n'), body, thinkingOpen}
}
