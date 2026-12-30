// The channel editor stores an explicit reference to a declared wire contract.
// Never use public request fields, name prefixes or a "closest" model.
function protocolReference(ctx) {
  const model = ctx.upstreamModel || ctx.model
  const options = meta.channelConfig.properties.taskProtocolModel.additionalProperties.enum
  const choices = ctx.config?.taskProtocolModel
  const selected = choices && Object.prototype.hasOwnProperty.call(choices, model)
    ? choices[model] : undefined
  if (meta.models.includes(model)) {
    if (selected !== undefined && selected !== model) throw new Error('Declared model has a fixed protocol')
    return model
  }
  const reference = selected ?? (options.length === 1 ? options[0] : undefined)
  if (!reference || !options.includes(reference) || !meta.models.includes(reference)) {
    throw new Error('Select a compatible protocol for this model in channel settings')
  }
  return reference
}
