const arkVideo = (() => {
const VIDEO_MODELS = contract.models;
const SEEDANCE_RESOLUTIONS = ["480p","720p","1080p","4k"];
const DEFAULT_VIDEO_PROFILE = { resolutions: SEEDANCE_RESOLUTIONS };
function trimmed(value) {
  return String(value || "").trim();
}
function apiRoot(ctx) {
  return ctx.baseUrl + (ctx.upstream && ctx.upstream.kind === "new_api" ? "/doubao" : "");
}
function rewriteDraftTaskContent(content, originTasks) {
  if (!Array.isArray(content)) return content;
  return content.map(function (item) {
    if (!item || typeof item !== "object" || Array.isArray(item) || item.type !== "draft_task") return item;
    const draft = item.draft_task;
    if (!draft || typeof draft !== "object" || Array.isArray(draft) || !trimmed(draft.id)) return item;
    const publicId = trimmed(draft.id);
    let upstream = "";
    if (Array.isArray(originTasks)) {
      for (const task of originTasks) {
        if (task && task.taskId === publicId) {
          upstream = trimmed(task.upstreamTaskId);
          break;
        }
      }
    }
    if (!upstream) throw new Error("origin task is unavailable");
    return Object.assign({}, item, { draft_task: Object.assign({}, draft, { id: upstream }) });
  });
}
function normalizeResolution(value) {
  const raw = trimmed(value).toLowerCase();
  if (["480p", "720p", "1080p", "4k"].includes(raw)) return raw;
  const parts = raw.replace("*", "x").split("x");
  if (parts.length !== 2) return "720p";
  const max = Math.max(Number(parts[0]), Number(parts[1]));
  if (max >= 3840) return "4k";
  if (max >= 1920) return "1080p";
  if (max >= 1280) return "720p";
  return "480p";
}
function videoProfile(ctx) {
  for (const model of [ctx && ctx.protocolReference, ctx && ctx.upstreamModel, ctx && ctx.model].map(trimmed)) {
    if (Object.prototype.hasOwnProperty.call(VIDEO_MODELS, model)) return VIDEO_MODELS[model];
  }
  return DEFAULT_VIDEO_PROFILE;
}
function videoResolution(ctx) {
  const req = ctx.requestBody || {};
  const metadata = req.metadata || {};
  const profile = videoProfile(ctx);
  const raw = trimmed(metadata.resolution || req.size).toLowerCase();
  const recognized = SEEDANCE_RESOLUTIONS.includes(raw) || raw.replace("*", "x").split("x").length === 2;
  if (!recognized) return profile.resolutions.includes("1080p") ? "1080p" : profile.resolutions[profile.resolutions.length - 1];
  const resolution = normalizeResolution(raw);
  if (!profile.resolutions.includes(resolution))
    throw new Error(trimmed(ctx.upstreamModel || ctx.model) + " resolution must be one of " + profile.resolutions.join(", "));
  return resolution;
}
function resolutionMaxPixels(resolution) {
  if (resolution === "480p") return [854, 480];
  if (resolution === "1080p") return [1920, 1080];
  if (resolution === "4k") return [3840, 2160];
  return [1280, 720];
}
function estimateTokens(seconds, resolution) {
  const dims = resolutionMaxPixels(resolution);
  return (seconds * dims[0] * dims[1] * 24) / 1024;
}
function buildQueryRequest(ctx) {
  return {
    url: apiRoot(ctx) + "/api/v3/contents/generations/tasks/" + ctx.taskId,
    method: "GET",
    headers: { Accept: "application/json", "Content-Type": "application/json", Authorization: "Bearer " + ctx.apiKey },
  };
}
function parseTaskResult(ctx, body) {
  if (body.status === "pending" || body.status === "queued") return { status: "QUEUED", progress: "10%" };
  if (body.status === "processing" || body.status === "running") return { status: "IN_PROGRESS", progress: "50%" };
  if (body.status === "succeeded") {
    const result = { status: "SUCCESS", progress: "100%", url: body.content && body.content.video_url ? body.content.video_url : "" };
    const usage = body.usage || {};
    const completionTokens = Number(usage.completion_tokens || 0);
    const totalTokens = Number(usage.total_tokens || 0);
    if (Number.isFinite(completionTokens) && completionTokens > 0) result.completionTokens = completionTokens;
    if (Number.isFinite(totalTokens) && totalTokens > 0) result.totalTokens = totalTokens;
    return result;
  }
  if (body.status === "failed" || body.status === "expired" || body.status === "cancelled") {
    const reason = body.error && body.error.message ? body.error.message : body.status;
    return { status: "FAILURE", progress: "100%", reason: reason };
  }
  return { status: "UNKNOWN", reason: "unrecognized status: " + String(body.status || "") };
}
function buildSubmitRequest(ctx) {
  const req = ctx.requestBody;
  const metadata = req.metadata || {};
  // Reject output tiers the model does not offer before any quota is reserved.
  videoResolution(ctx);
  const body = Object.assign({ model: req.model || "", content: [] }, metadata);
  const imageContent = [];
  const images = Array.isArray(req.images) ? req.images : [];
  for (const url of images) imageContent.push({ type: "image_url", image_url: { url: url } });
  const metadataContent = Array.isArray(body.content) ? body.content : [];
  body.content = imageContent.concat(metadataContent).filter((item) => item && item.type !== "text");
  const hasReference = body.content.length > 0;
  if (trimmed(req.prompt) || !hasReference) body.content.push({ type: "text", text: req.prompt || "" });
  if (Array.isArray(body.content)) body.content = rewriteDraftTaskContent(body.content, ctx.originTasks);
  // -1 lets the model pick the length; extractUsage reserves the longest one.
  const seconds = Number.parseInt(req.seconds || "", 10);
  if (seconds > 0 || seconds === -1) body.duration = seconds;
  body.model = ctx.upstreamModel || body.model;
  return {
    url: apiRoot(ctx) + "/api/v3/contents/generations/tasks",
    method: "POST",
    headers: { "Content-Type": "application/json", Accept: "application/json", Authorization: "Bearer " + ctx.apiKey },
    body: body,
    action: hasReference ? "image_to_video" : "text_to_video",
    rewriteModel: body.model,
  };
}
return { buildSubmitRequest, buildQueryRequest, parseTaskResult, estimateTokens };
})();
const own = (object, key) => Object.prototype.hasOwnProperty.call(object, key)
const object = (value) => value !== null && typeof value === 'object' && !Array.isArray(value)
const httpsURL = /^https:\/\/[^\s/@?#\\]+(?:[/?][^\s#\\]*)?$/i
const assetURI = /^asset:\/\/ast-[A-Za-z0-9_-]+$/
const frameFields = { first_frame: 'start_image_url', start_frame: 'start_image_url', last_frame: 'end_image_url', end_frame: 'end_image_url' }
const references = [['images', 'image'], ['videos', 'video'], ['audios', 'audio']]

function setCanonical(input, field, value) {
  if (own(input, field) && JSON.stringify(input[field]) !== JSON.stringify(value)) {
    throw new Error(field + ' 的别名值冲突')
  }
  input[field] = value
}

function canonicalInput(value) {
  if (!object(value)) throw new Error('创建视频的请求体必须为 JSON 对象')
  for (const field of ['content', 'draft', 'draft_task']) {
    if (own(value, field)) throw new Error('首版不接收 ' + field + '，请使用提示词和参考素材字段')
  }
  const input = { ...value }
  for (const [field, aliases] of [
    ['seconds', ['duration', 'duration_seconds']],
    ['aspect_ratio', ['ratio']],
    ['start_image_url', ['first_frame']],
    ['end_image_url', ['last_frame']],
    ['images', ['input_reference', 'reference_images', 'reference_image_urls', 'image', 'image_url', 'image_urls']],
    ['videos', ['reference_video', 'reference_videos', 'reference_video_urls', 'video_urls']],
    ['audios', ['reference_audio', 'reference_audios', 'reference_audio_urls', 'audio_urls']],
  ]) {
    for (const alias of aliases) {
      if (!own(input, alias)) continue
      setCanonical(input, field, input[alias])
      delete input[alias]
    }
  }
  // The host uses the canonical field names for capability selection and rules.
  for (const [field, kind] of references) {
    if (!own(input, field)) continue
    const values = Array.isArray(input[field]) ? input[field] : [input[field]]
    input[field] = []
    for (const item of values) {
      if (!object(item)) {
        input[field].push(item)
        continue
      }
      const role = item.role ?? item.type
      if (own(frameFields, role)) {
        const frame = frameFields[role]
        if (kind !== 'image' || own(input, frame)) throw new Error('首帧和尾帧各只能提供一张图片')
        input[frame] = item.url
        continue
      }
      if (item.role !== undefined && item.role !== 'reference_' + kind) throw new Error(field + ' 的素材角色无效')
      input[field].push(item.url)
    }
  }
  for (const field of ['start_image_url', 'end_image_url']) {
    if (object(input[field])) input[field] = input[field].url
  }
  return input
}

function referenceURL(url) {
  if (typeof url !== 'string' || !httpsURL.test(url) && !assetURI.test(url)) {
    throw new Error('参考素材须使用公网 HTTPS URL 或 asset://ast- 素材引用')
  }
  return url
}

function mediaItem(kind, url, role) {
  const type = kind + '_url'
  return { type, [type]: { url: referenceURL(url) }, role }
}

function submission(ctx) {
  const wrapper = ctx.requestBody
  if (wrapper?.protocolTemplate !== contract.interfaceId || wrapper.operation !== 'video_generate' || !object(wrapper.input)) {
    throw new Error('请先确认 NewToken Seedance 官方接口适用于当前型号')
  }
  if (wrapper.uploads?.length || ctx.files?.length) throw new Error('NewToken Seedance 首版仅支持 URL 素材引用')
  const model = ctx.upstreamModel || ctx.model
  const reference = protocolReference(ctx)
  if (!own(contract.models, reference)) throw new Error('此型号的 NewToken Seedance 接口适用性未确认')
  const limits = contract.models[reference]
  const input = wrapper.input
  if (typeof input.prompt !== 'string' || !input.prompt.trim()) throw new Error('prompt 必填')
  if (!limits.resolutions.includes(input.resolution)) {
    throw new Error('resolution 必填，当前型号支持 ' + limits.resolutions.join('、'))
  }
  const content = [{ type: 'text', text: input.prompt }]
  const body = { model, content, resolution: input.resolution }
  // A saved interface can predate the seconds binding. Never silently
  // replace an explicit duration with the provider's implicit four seconds.
  if (wrapper.requestedSeconds && !own(input, 'seconds')) {
    throw new Error('当前线路未传递指定的视频时长，请刷新模型参数后重试')
  }
  if (own(input, 'seconds')) {
    if (!Number.isInteger(input.seconds) || input.seconds < contract.minDuration || input.seconds > limits.maxDuration) {
      throw new Error('seconds 必须是 ' + contract.minDuration + '–' + limits.maxDuration + ' 的整数')
    }
    body.duration = input.seconds
  }
  if (own(input, 'aspect_ratio')) {
    if (!contract.ratios.includes(input.aspect_ratio)) throw new Error('aspect_ratio 不在此接口支持范围')
    body.ratio = input.aspect_ratio
  }
  for (const [field, type] of Object.entries(contract.options)) {
    if (!own(input, field)) continue
    const value = input[field]
    const valid = type === 'array' ? Array.isArray(value)
      : type === 'integer' ? Number.isSafeInteger(value)
        : typeof value === type && (type !== 'string' || Boolean(value.trim()))
    if (!valid) throw new Error(field + ' 的值无效')
    body[field] = value
  }

  let frames = 0
  for (const [field, role] of [['start_image_url', 'first_frame'], ['end_image_url', 'last_frame']]) {
    if (!own(input, field)) continue
    content.push(mediaItem('image', input[field], role))
    frames++
  }
  for (const [field, kind] of references) {
    if (!own(input, field)) continue
    if (!Array.isArray(input[field])) throw new Error(field + ' 必须是 URL 数组')
    for (const url of input[field]) content.push(mediaItem(kind, url, 'reference_' + kind))
  }
  const hasReferenceVideo = Boolean(input.videos?.length)
  if (frames && (frames + (input.images?.length ?? 0) > contract.frameImageLimit || hasReferenceVideo)) {
    throw new Error('使用首尾帧时，图片总数最多 2 张，且不能同时传参考视频')
  }
  if (own(input, 'omni_reference_task_type')) {
    if (!limits.referenceTaskType || !hasReferenceVideo || !contract.referenceTaskTypes.includes(input.omni_reference_task_type)) {
      throw new Error('omni_reference_task_type 仅支持 Seedance 2.5 含参考视频时使用 reference 或 auto')
    }
    body.omni_reference_task_type = input.omni_reference_task_type
  }
  return { body, hasReferenceVideo }
}

function arkContext(ctx) {
  const baseUrl = String(ctx.baseUrl || meta.baseUrl).replace(/\/+$/, '').replace(/\/(?:api\/v3|v1)$/, '')
  const key = ctx.authHeader || ctx.apiKey || ''
  const apiKey = key.replace(/^Bearer /i, '')
  if (!apiKey.trim() || /[\r\n]/.test(key)) throw new Error('NewToken 渠道 API 密钥未配置')
  return { baseUrl, apiKey }
}

export function buildSubmitRequest(ctx) {
  ctx = prepareSubmission(ctx);
  const { body: { model, content, duration, ...metadata } } = submission(ctx)
  const { url, method, headers, body } = arkVideo.buildSubmitRequest({
    ...arkContext(ctx), model, upstreamModel: model, protocolReference: protocolReference(ctx),
    requestBody: { model, seconds: duration, prompt: content[0].text, metadata: { ...metadata, content } },
  })
  // Preserve NewToken's reviewed content order and task action contract.
  return { url, method, headers, body: { ...body, content } }
}

function taskID(id) {
  if (typeof id !== 'string' || !/^[A-Za-z0-9_-]{1,256}$/.test(id)) throw new Error('NewToken 没有返回有效任务 ID')
  return id
}

export function parseSubmitResponse(_ctx, response) {
  return { taskId: taskID(response.body?.id), taskData: response.body }
}

export function buildQueryRequest(ctx) {
  return arkVideo.buildQueryRequest({ ...arkContext(ctx), taskId: taskID(ctx.taskId) })
}

function resultURL(body, field = 'video_url') {
  const url = body?.content?.[field]
  return typeof url === 'string' && httpsURL.test(url) ? url : ''
}

export function parseTaskResult(ctx, body) {
  if (!object(body) || body.id !== ctx.taskId) return { status: 'UNKNOWN', reason: '上游响应缺少匹配的任务 ID' }
  if (!contract.states.includes(body.status)) return { status: 'UNKNOWN', reason: '无法识别 NewToken 任务状态' }
  const result = arkVideo.parseTaskResult(ctx, body)
  switch (body.status) {
    case 'queued':
      return { status: result.status, progress: '0%' }
    case 'processing':
      return { status: result.status }
    case 'succeeded': {
      const url = resultURL(body)
      return url ? { status: result.status, progress: result.progress, url } : { status: 'UNKNOWN', reason: '已完成任务缺少有效成片地址' }
    }
    case 'failed': {
      let reason = typeof body.error?.message === 'string' ? body.error.message : 'NewToken 视频任务失败'
      if (ctx.apiKey) reason = reason.split(ctx.apiKey).join('[redacted]')
      reason = reason.replace(/https?:\/\/\S+|Bearer\s+\S+|\bsk-[A-Za-z0-9_-]+/gi, '[redacted]')
      return { status: result.status, progress: result.progress, reason: reason.slice(0, 1024) }
    }
    default:
      return { status: 'UNKNOWN', reason: '无法识别 NewToken 视频任务状态' }
  }
}

export function extractUsage(ctx) {
  ctx = prepareSubmission(ctx);
  if (ctx.usagePurpose === 'billing_ratios') throw new Error('请先配置 NewToken Seedance Token 计费表达式')
  const { body, hasReferenceVideo } = submission(ctx)
  // Use the host Doubao adaptor's output-only estimate until NewToken reports measured usage.
  const seconds = body.duration ?? contract.defaultDuration
  const tokens = Math.ceil(arkVideo.estimateTokens(seconds, body.resolution))
  return { tokens, resolution: body.resolution, has_reference_video: hasReferenceVideo }
}

export function extractUsageOnComplete(_ctx, result, taskData) {
  const tokens = taskData?.usage?.total_tokens
  return result?.status === 'SUCCESS' && Number.isSafeInteger(tokens) && tokens > 0 ? { tokens } : {}
}

export function listArtifacts(task) {
  if (task.status !== 'SUCCESS' || !resultURL(task.data)) return []
  const artifacts = [{ key: 'video', type: 'video', mimeType: task.data.output_format === 'mov' ? 'video/quicktime' : 'video/mp4' }]
  if (resultURL(task.data, 'last_frame_url')) artifacts.push({ key: 'last_frame', type: 'image' })
  return artifacts
}

export function buildContentRequest(ctx) {
  const field = ctx.artifactKey === 'last_frame' ? 'last_frame_url' : 'video_url'
  if (ctx.artifactKey !== 'video' && ctx.artifactKey !== 'last_frame') throw new Error('未知 NewToken 产物')
  const url = resultURL(ctx.data, field)
  if (!url) throw new Error('NewToken 成片或尾帧地址不可用')
  return { url, method: ctx.clientRequest?.method === 'HEAD' ? 'HEAD' : 'GET', credentialless: true }
}

export const protocols = {
  openai_video: {
    decodeRequest(ctx) {
      if (ctx.body?.kind !== 'json') throw new Error('NewToken Seedance 首版创建视频使用 JSON')
      const input = canonicalInput(ctx.body.value)
      return {
        kind: 'submit', model: ctx.model, action: 'video_generate',
        requestBody: { operation: 'video_generate', input, requestedSeconds: own(input, 'seconds'), uploads: [] },
      }
    },
    render(_ctx, task) {
      if (task.status === 'FAILURE') return { error: { code: 'video_generation_failed', message: task.fail_reason || '上游视频任务失败' } }
      if (task.status !== 'SUCCESS') return {}
      const response = { url: resultURL(task.data) }
      const tokens = extractUsageOnComplete(_ctx, task, task.data).tokens
      if (tokens) response.usage = { total_tokens: tokens }
      return response
    },
  },
}

function selectInterface() { return contract.interfaceId; }
