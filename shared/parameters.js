// The decoder owns the envelope. Callers supply fields directly in the body.
// Never accept routing, credential or validation overrides from that body.
function prepareSubmission(ctx) {
  const model = ctx.upstreamModel || ctx.model
  const request = ctx.requestBody
  if (!request || !request.input || typeof request.input !== 'object' || Array.isArray(request.input)) {
    throw new Error('invalid_request: expected an image or video request')
  }
  const input = {}
  for (const [key, value] of Object.entries(request.input)) {
    if (/^(?:__proto__|constructor|prototype|headers?|authorization|api[_-]?key|base[_-]?url|authHeader|protocolTemplate|manualInterfaceFields|unrestrictedValueFields|configurationRevision|channel_id|credential|client_request_id)$/i.test(key)) continue
    input[key] = value
  }
  // Resolve equivalent names before any provider consumes or charges a value.
  if (request.operation === 'video_generate') {
    for (const alias of ['duration', 'duration_seconds']) {
      if (!Object.prototype.hasOwnProperty.call(input, alias)) continue
      if (input.seconds !== undefined && input.seconds !== input[alias]) {
        throw new Error('invalid_request: conflicting seconds and ' + alias)
      }
      input.seconds = input[alias]
      delete input[alias]
    }
    if (typeof input.seconds === 'string' && /^-?\d+$/.test(input.seconds)) input.seconds = Number(input.seconds)
    if (input.seconds !== undefined && (!Number.isFinite(input.seconds) || input.seconds > 3600 ||
        (input.seconds <= 0 && input.seconds !== -1))) throw new Error('invalid_request: seconds out of range')
  }
  // Retain only the decoder's own fields. Each driver builds its outbound
  // payload from documented fields, including model-specific extensions.
  const body = {operation:request.operation, input, uploads:request.uploads || []}
  if (request.contractMode) body.contractMode = request.contractMode
  if (request.requestedSeconds) body.requestedSeconds = true
  const id = selectInterface(model, request.operation)
  if (id) body.protocolTemplate = id
  return {...ctx, requestBody:body}
}
