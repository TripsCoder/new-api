const own = (value, key) => Object.prototype.hasOwnProperty.call(value, key)
const object = (value) => value !== null && typeof value === 'object' && !Array.isArray(value)
const referenceURL = /^https?:\/\/[^\s/@?#\\]+(?:[/?][^\s#\\]*)?$/i
const contentURL = /^https:\/\/[^\s/@?#\\]+(?:[/?][^\s#\\]*)?$/i

function canonicalInput(value) {
  if (!object(value)) throw new Error('创建视频的请求体必须为 JSON 对象')
  const input = { ...value }
  const frameRoles = ['first_frame', 'last_frame', 'start_frame', 'end_frame']
  if ([...frameRoles, 'start_image_url', 'end_image_url', 'first_last_frame'].some((name) => input[name])) {
    throw new Error('见微灵矩未声明指定首帧或尾帧')
  }
  if (input.files !== undefined && (!Array.isArray(input.files) || input.files.length)) {
    throw new Error('首版请通过参考图、参考视频或参考音频字段提供公网 URL')
  }
  // Normalize the host's input names before applying its saved field policies.
  for (const [canonical, aliases] of [
    ['seconds', ['duration', 'duration_seconds']],
    ['aspect_ratio', ['ratio']],
    ['images', ['input_reference', 'reference_image_urls', 'reference_images', 'image', 'image_url', 'image_urls']],
    ['videos', ['reference_video', 'reference_video_urls', 'reference_videos', 'video_urls']],
    ['audios', ['reference_audio', 'reference_audio_urls', 'reference_audios', 'audio_urls']],
  ]) {
    for (const alias of aliases) {
      if (!own(input, alias)) continue
      const candidate = input[alias]
      if (!own(input, canonical) || alias === 'ratio') input[canonical] = candidate
      else if (JSON.stringify(input[canonical]) !== JSON.stringify(candidate)) throw new Error(canonical + ' 的别名值冲突')
      delete input[alias]
    }
  }
  for (const field of ['images', 'videos', 'audios']) {
    if (!own(input, field) || input[field] == null) continue
    const values = Array.isArray(input[field]) ? input[field] : [input[field]]
    input[field] = values.map((item) => {
      if (!object(item)) return item
      if (frameRoles.includes(item.role) || frameRoles.includes(item.type)) {
        throw new Error('见微灵矩未声明指定首帧或尾帧')
      }
      return item.url
    })
  }
  return input
}

function effectiveSubmission(ctx) {
  const wrapper = ctx.requestBody
  if (wrapper?.protocolTemplate !== contract.interfaceId || wrapper.operation !== 'video_generate' || !object(wrapper.input)) {
    throw new Error('见微灵矩接口不匹配')
  }
  const model = ctx.upstreamModel || ctx.model
  const reference = protocolReference(ctx)
  if (!own(contract.submit.models, reference)) throw new Error('此型号的见微灵矩视频接口适用性未确认')
  const limits = contract.submit.models[reference]
  const input = wrapper.input
  if (typeof input.prompt !== 'string' || !input.prompt.trim() || Array.from(input.prompt).length > contract.submit.promptMaxCodePoints) {
    throw new Error('prompt 必填，最多 45000 个 Unicode 码点')
  }
  const body = { model, prompt: input.prompt }
  if (own(input, 'seconds')) {
    const seconds = input.seconds
    if (!Number.isInteger(seconds) || seconds < limits.min || seconds > limits.max) {
      throw new Error('seconds 必须是 ' + limits.min + '–' + limits.max + ' 的整数')
    }
    body.seconds = seconds
  }
  if (own(input, 'aspect_ratio')) {
    if (!contract.submit.ratios.includes(input.aspect_ratio)) throw new Error('画面比例不在见微灵矩支持范围内')
    body.ratio = input.aspect_ratio
  } else if (own(input, 'size')) {
    if (typeof input.size !== 'string' || !/^[1-9][0-9]*[xX][1-9][0-9]*$/.test(input.size)) throw new Error('size 应为像素宽x高')
    body.size = input.size.toLowerCase()
  }
  if (own(input, 'resolution')) {
    if (!limits.resolutions.includes(input.resolution)) throw new Error('当前型号的分辨率须为 ' + limits.resolutions.join('、'))
    body.resolution = input.resolution
  }
  const billingMode = own(input, 'billing_mode') ? input.billing_mode : contract.billingDefault
  if (!contract.submit.billingModes.includes(billingMode)) throw new Error('billing_mode 无效')
  // The supplier requires an explicit per_video mode for per-video-only offers.
  body.billing_mode = billingMode
  if (own(input, 'max_cost')) {
    if (!Number.isFinite(input.max_cost) || input.max_cost < contract.submit.maxCost.minimum) throw new Error('max_cost 必须是非负数字')
    body.max_cost = input.max_cost
  }
  if (own(input, 'face_privacy')) {
    if (typeof input.face_privacy !== 'boolean') throw new Error('face_privacy 必须是布尔值')
    body.face_privacy = input.face_privacy
  }
  const files = []
  for (const field of ['images', 'videos', 'audios']) {
    if (!own(input, field)) continue
    const references = input[field]
    if (!Array.isArray(references)) throw new Error(field + ' 必须是 URL 数组')
    if (references.length > (limits[field] || 0)) throw new Error(field + ' 超出此型号的参考素材限制')
    for (const url of references) {
      if (typeof url !== 'string' || !referenceURL.test(url)) throw new Error(field + ' 仅支持公开 HTTP(S) URL')
      files.push({ url })
    }
  }
  if (files.length > (limits.total || 0)) throw new Error('参考素材合计超出此型号的限制')
  if (limits.audioNeedsVisual && input.audios?.length && !input.images?.length && !input.videos?.length) {
    throw new Error('此型号的参考音频须搭配至少一张参考图或一段参考视频')
  }
  if (files.length) body.files = files
  return { body, seconds: body.seconds ?? limits.defaultSeconds, resolution: body.resolution ?? limits.resolutions[0], billingMode }
}

function apiRequest(ctx, path) {
  const base = String(ctx.baseUrl || meta.baseUrl).replace(/\/+$/, '').replace(/\/v1$/, '')
  const key = ctx.authHeader || ctx.apiKey || ''
  if (!key.trim() || /[\r\n]/.test(key)) throw new Error('见微灵矩渠道 API 密钥未配置')
  const authorization = /^Bearer /i.test(key) ? key : 'Bearer ' + key
  return { url: base + path, method: 'GET', headers: { Authorization: authorization, Accept: 'application/json' } }
}

export function buildSubmitRequest(ctx) {
  ctx = prepareSubmission(ctx);
  const submission = effectiveSubmission(ctx)
  const key = ctx.publicTaskId
  if (typeof key !== 'string' || !/^[A-Za-z0-9_-]{8,128}$/.test(key)) throw new Error('网关没有提供有效的任务幂等键')
  // The gateway's offline check has no provider authorization or fetcher.
  if (ctx.authHeader) {
    const catalog = utils.fetch(apiRequest(ctx, contract.discovery.path))
    if (catalog.status !== 200 || !Array.isArray(catalog.body?.data)) throw new Error('无法读取见微灵矩账号的型号目录')
    const selected = catalog.body.data.find((row) => row?.id === submission.body.model)
    if (!selected) throw new Error('见微灵矩当前密钥未开放该型号')
    validateAccountOffer(selected, submission, ctx.requestBody.input)
  }
  const request = apiRequest(ctx, contract.submit.path)
  request.method = 'POST'
  request.headers['Content-Type'] = 'application/json'
  request.headers['Idempotency-Key'] = key
  request.body = submission.body
  return request
}

function validateAccountOffer(selected, { body, seconds, resolution, billingMode }, input) {
  const durations = selected[contract.discovery.durationField]
  if ((durations !== undefined && (!Array.isArray(durations) || !durations.includes(seconds))) ||
      (Number.isInteger(selected.min_seconds) && seconds < selected.min_seconds) ||
      (Number.isInteger(selected.max_seconds) && seconds > selected.max_seconds)) {
    throw new Error('seconds 不在见微灵矩当前密钥允许的时长内')
  }
  if (body.seconds === undefined && Number.isInteger(selected.default_seconds) && selected.default_seconds !== seconds) {
    throw new Error('见微灵矩当前密钥的默认时长已变化，请显式提供 seconds')
  }
  if (Array.isArray(selected.resolutions) && !selected.resolutions.includes(resolution)) {
    throw new Error('resolution 不在见微灵矩当前密钥允许的档位内')
  }
  if (body.resolution === undefined && typeof selected.resolution === 'string' && selected.resolution !== resolution) {
    throw new Error('见微灵矩当前密钥的默认分辨率已变化，请显式提供 resolution')
  }
  const rates = object(selected.prices) ? selected.prices[resolution] : selected.price
  if (object(selected.prices) || object(rates) || billingMode === 'per_second') {
    if (!object(rates) || !Number.isFinite(rates[billingMode]) || rates[billingMode] < 0) {
      throw new Error('见微灵矩当前密钥未开放该分辨率的 ' + billingMode + ' 计费方式')
    }
  }
  const limits = selected.reference_limits
  if (!object(limits)) return
  const counts = {
    images: input.images?.length ?? 0,
    videos: input.videos?.length ?? 0,
    audios: input.audios?.length ?? 0,
    total_media: body.files?.length ?? 0,
  }
  if (Object.entries(counts).some(([kind, count]) => Number.isInteger(limits[kind]) && count > limits[kind])) {
    throw new Error('参考素材超出见微灵矩当前密钥允许的数量')
  }
  if (limits.audio_only === false && counts.audios && !counts.images && !counts.videos) {
    throw new Error('见微灵矩当前密钥要求参考音频搭配图或视频')
  }
}

function taskID(id) {
  if (typeof id !== 'string' || !/^[A-Za-z0-9_-]{1,256}$/.test(id)) throw new Error('见微灵矩没有返回有效任务 ID')
  return id
}

export function buildQueryRequest(ctx) {
  return apiRequest(ctx, contract.task.path.replace('{id}', taskID(ctx.taskId)))
}

function resultURL(body) {
  for (const field of [contract.task.contentField, contract.task.downloadField]) {
    const url = body?.[field]
    if (typeof url === 'string' && contentURL.test(url)) return url
  }
  return ''
}

function failureReason(ctx, body) {
  const code = typeof body?.error_code === 'string' && /^[A-Z0-9_]{1,96}$/.test(body.error_code) ? body.error_code + ' ' : ''
  let message = typeof body?.error_message === 'string' ? body.error_message : '见微灵矩视频任务失败或已取消'
  if (ctx.apiKey) message = message.split(ctx.apiKey).join('[redacted]')
  return (code + message.replace(/https?:\/\/\S+|Bearer\s+\S+|\bsk-[A-Za-z0-9_-]+/gi, '[redacted]')).slice(0, 1024)
}

export function parseTaskResult(ctx, body) {
  if (!object(body) || body.id !== ctx.taskId) return { status: 'UNKNOWN', reason: '上游响应缺少匹配的任务 ID' }
  switch (body.status) {
    case 'processing':
      return { status: 'IN_PROGRESS' }
    case 'completed': {
      const url = resultURL(body)
      if (!url) return { status: 'UNKNOWN', reason: '已完成任务缺少有效成片地址' }
      return { status: 'SUCCESS', progress: '100%', url }
    }
    case 'failed':
    case 'cancelled':
      return { status: 'FAILURE', progress: '100%', reason: failureReason(ctx, body) }
    default:
      return { status: 'UNKNOWN', reason: '无法识别见微灵矩任务状态' }
  }
}

export function parseSubmitResponse(ctx, response) {
  ctx = prepareSubmission(ctx);
  const body = response.body
  const id = taskID(body?.id)
  const result = parseTaskResult({ ...ctx, taskId: id }, body)
  const submission = effectiveSubmission(ctx)
  const receipt = { taskId: id, taskData: body, state: { billingMode: submission.billingMode } }
  if (result.status === 'SUCCESS' || result.status === 'FAILURE') receipt.immediate = result
  return receipt
}

export function extractUsage(ctx) {
  ctx = prepareSubmission(ctx);
  if (ctx.usagePurpose === 'billing_ratios') throw new Error('请先配置见微灵矩视频计费表达式')
  const { seconds, resolution, billingMode } = effectiveSubmission(ctx)
  return { seconds, request_count: 1, resolution, billing_mode: billingMode }
}

export function extractUsageOnComplete(ctx, result, taskData) {
  if (result?.status !== 'SUCCESS' || ctx.state?.billingMode === 'per_video') return {}
  const seconds = taskData?.seconds
  // Only the completion duration is usage. Monetary deductions and requested_seconds are not.
  return Number.isInteger(seconds) && seconds > 0 && seconds <= 3600 ? { seconds } : {}
}

export function listArtifacts(task) {
  return task.status === 'SUCCESS' && resultURL(task.data) ? [{ key: 'video', type: 'video', mimeType: 'video/mp4' }] : []
}

export function buildContentRequest(ctx) {
  if (ctx.artifactKey !== 'video') throw new Error('未知见微灵矩视频产物')
  let url = resultURL(ctx.data)
  if (ctx.authHeader && ctx.upstreamTaskId) {
    // Refresh the signed link for a later retrieval; the supplier retains the video for three hours.
    const found = utils.fetch(buildQueryRequest({ ...ctx, taskId: ctx.upstreamTaskId }))
    if (found.status === 200 && found.body?.id === ctx.upstreamTaskId && found.body.status === 'completed') {
      url = resultURL(found.body) || url
    }
  }
  if (!url) throw new Error('见微灵矩成片地址不可用')
  return { url, method: ctx.clientRequest?.method === 'HEAD' ? 'HEAD' : 'GET', credentialless: true }
}

export const protocols = {
  openai_video: {
    decodeRequest(ctx) {
      if (ctx.body?.kind !== 'json') throw new Error('见微灵矩首版创建视频使用 JSON')
      return {
        kind: 'submit', model: ctx.model, action: 'video_generate',
        requestBody: { operation: 'video_generate', input: canonicalInput(ctx.body.value), uploads: [] },
      }
    },
    render(_ctx, task) {
      if (task.status === 'FAILURE') return { error: { code: 'video_generation_failed', message: task.fail_reason || '上游视频任务失败' } }
      return task.status === 'SUCCESS' ? { url: resultURL(task.data) } : {}
    },
  },
}

function selectInterface() { return contract.interfaceId; }
