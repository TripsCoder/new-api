import { createHash } from 'node:crypto'
import fs from 'node:fs'

const root = new URL('./', import.meta.url)
const read = (name) => fs.readFileSync(new URL(name, root), 'utf8').replace(/\r\n/g, '\n')
const digest = (value) => createHash('sha256').update(value).digest('hex')
const json = (value) => JSON.stringify(value, null, 2) + '\n'
const evidencePath = 'evidence/seedance-20261206.json'
const evidence = JSON.parse(read(evidencePath))
// NewToken's duration table omits Mini. Use the exact Ark model row for
// duration only; the gateway's own resolution and feature limits still apply.
const miniPath = 'evidence/mini-duration-20261207.json'
const mini = JSON.parse(read(miniPath))
if (mini.minimum !== evidence.minDuration) throw new Error('Mini duration minimum changed')
evidence.models[mini.model].maxDuration = mini.maximum
const doubaoPath = '../../plugins/tasks/doubao/plugin.js'
const doubao = read(doubaoPath)
const { url, sha256, readAt, origin, taskPath, discoveryPath, models, ratios, minDuration, referenceTaskTypes } = evidence
const key = 'newtoken_video'
const interfaceId = 'interface:' + digest(`${key}:POST:${taskPath}`).slice(0, 16)
const title = 'NewToken Seedance 官方创建视频'
const source = { url, sha256, readAt, scope: title, status: 'reviewed-document-extract' }
const miniDurationSource = { url: mini.url, readAt: mini.readAt, scope: mini.scope, status: 'reviewed-document-extract' }
const modes = {
  text_video: { required: [] },
  image_video: { required: [], optionalReferences: ['images'] },
  frames: { required: [] },
  video_ref: { required: [], optionalReferences: ['images', 'videos'] },
  audio_ref: { required: [], optionalReferences: ['images', 'audios'] },
  mixed_ref: { required: [], optionalReferences: ['images', 'videos', 'audios'] },
}
const required = ['model', 'prompt', 'resolution']
const resolutions = ['480p', '720p', '1080p', '4k']
const string = { type: 'string', minLength: 1 }
const integer = { type: 'integer' }
const boolean = { type: 'boolean' }
const media = { type: 'string', pattern: '^(https://|asset://ast-)' }
const mediaArray = { type: 'array', items: media }
const options = {
  seed: ['随机种子', integer],
  generate_audio: ['生成音频，由上游型号决定', boolean],
  watermark: ['添加水印，由上游型号决定', boolean],
  return_last_frame: ['返回末帧，由上游型号决定', boolean],
  output_format: ['输出格式，由上游型号决定', string],
  priority: ['任务优先级', integer],
  execution_expires_after: ['任务执行有效期，由上游校验单位及范围', integer],
  tools: ['上游模型工具配置', { type: 'array' }],
  safety_identifier: ['调用方安全标识', string],
}
const warnings = [
  '通过渠道密钥从 /v1/models 拉取型号。实际可用型号和分辨率由密钥分组决定',
  '2.0 Mini 的时长按火山方舟同型号声明为 4–15 秒，旧配置需要刷新参数并保存',
  '2.5 Flash 的分辨率说明与报价表有差异，首版使用明确列出的 480p 和 720p',
  '首版只接入新生成。草稿、续接、视频编辑和素材库管理未接入',
]

function contract(limits) {
  if (!Number.isInteger(limits.maxDuration) || limits.maxDuration < minDuration) throw new Error('Missing reviewed video duration')
  const fields = {
    model: ['model', '接口型号，由网关填写', string],
    prompt: ['content', '视频提示词', string],
    resolution: ['resolution', '输出分辨率，受密钥分组限制', { type: 'string', enum: limits.resolutions }],
    seconds: ['duration', '视频时长（秒），省略时由上游使用默认 4 秒', { ...integer, minimum: minDuration, maximum: limits.maxDuration }],
    aspect_ratio: ['ratio', '画面比例，省略时由上游使用默认 16:9', { type: 'string', enum: ratios }],
    start_image_url: ['content', '首帧图片 URL', media, ['frames']],
    end_image_url: ['content', '尾帧图片 URL', media, ['frames']],
    images: ['content', '参考图片 URL', mediaArray, ['image_video', 'frames', 'video_ref', 'audio_ref', 'mixed_ref']],
    videos: ['content', '参考视频 URL，与首尾帧互斥', mediaArray, ['video_ref', 'mixed_ref']],
    audios: ['content', '参考音频 URL', mediaArray, ['frames', 'audio_ref', 'mixed_ref']],
    ...Object.fromEntries(Object.entries(options).map(([name, [label, schema]]) => [name, [name, label, schema]])),
    ...(limits.referenceTaskType && {
      omni_reference_task_type: ['omni_reference_task_type', '参考视频生成模式，省略时由上游自动判定', { type: 'string', enum: referenceTaskTypes }, ['video_ref', 'mixed_ref']],
    }),
  }
  const parameters = Object.fromEntries(Object.entries(fields).map(([name, [vendorField, description, schema, capabilities = ['base']]]) => [name, {
    ...schema, description,
    source: name === 'seconds' && limits === models[mini.model] ? miniDurationSource : source,
    required: required.includes(name),
    definition: { ...schema, description, 'x-channel-parameter': { vendorFields: [vendorField], capabilities, requiredIn: [], status: 'documented' } },
  }]))
  return {
    id: interfaceId, title, kind: 'video', method: 'POST', path: taskPath,
    status: 'documented-interface-not-account-verification', source, parameters,
    mapping: Object.fromEntries(Object.keys(fields).map((name) => [name, name])),
    modes, capabilities: { firstFrame: true, lastFrame: true, multipleReferences: true },
  }
}

const endpoint = contract({ resolutions, maxDuration: 30, referenceTaskType: true })
endpoint.pending = warnings
endpoint.modelRules = Object.fromEntries(Object.entries(models).map(([model, limits]) => [model, contract(limits)]))
const usageSchema = {
  tokens: { type: 'number', unit: 'token', description: { en: 'Video generation token unit price', zh: '视频生成 Token 单价' } },
  resolution: { enum: resolutions, description: { en: 'Output video resolution', zh: '输出视频分辨率' } },
  has_reference_video: { type: 'boolean', description: { en: 'Includes a reference video', zh: '包含参考视频' } },
}
const meta = {
  apiVersion: 1, key, name: 'NewToken Seedance 视频', version: '2.1.2',
  author: { name: 'TripsCoder' },
  description: { en: 'Generate Seedance videos through NewToken', zh: '通过 NewToken 生成 Seedance 视频' },
  icon: 'text:NT', website: url, baseUrl: origin, auth: 'api_key', models: Object.keys(models),
  fetchMode: 'per_task', protocols: ['openai_video'], channelConfigurationOnly: true,
  modelDiscovery: { path: discoveryPath, format: 'openai', sourceUrl: url, sourceSha256: sha256 },
  parameterInterfaces: { [interfaceId]: endpoint },
  usageSchema,
  usageExamples: [{ label: '720p · 4s', facts: { tokens: 86400, resolution: '720p', has_reference_video: false } }],
  usageProfiles: Object.entries(models).map(([model, limits]) => ({
    models: [model],
    schema: { ...usageSchema, resolution: { ...usageSchema.resolution, enum: limits.resolutions } },
    examples: [{ label: '720p · 4s', facts: { tokens: 86400, resolution: '720p', has_reference_video: false } }],
  })),
}
const catalog = {
  key, name: meta.name, baseURL: origin, docsURL: url, models: {}, interfaces: meta.parameterInterfaces, warnings,
  documents: [
    {
      id: interfaceId, title, method: 'POST', path: taskPath, source,
      description: '创建单条异步视频任务。提示词和带角色的素材映射为 content 条目',
      schema: { type: 'object', required: ['model', 'resolution', 'content'], properties: {
        model: { type: 'string', enum: Object.keys(models) },
        resolution: { type: 'string', enum: resolutions },
        content: { type: 'array', minItems: 1, items: { type: 'object', required: ['type'], properties: {
          type: { enum: ['text', 'image_url', 'video_url', 'audio_url'] },
          text: string, role: { enum: ['first_frame', 'last_frame', 'reference_image', 'reference_video', 'reference_audio'] },
          ...Object.fromEntries(['image_url', 'video_url', 'audio_url'].map((name) => [name, { type: 'object', required: ['url'], properties: { url: media } }])),
        } } },
        duration: { ...integer, minimum: minDuration, maximum: 30 },
        ratio: { type: 'string', enum: ratios },
        omni_reference_task_type: { type: 'string', enum: referenceTaskTypes },
        ...Object.fromEntries(Object.entries(options).map(([name, [, schema]]) => [name, schema])),
      } },
    },
    {
      id: 'newtoken-video-task', title: 'NewToken 查询视频任务', method: 'GET', path: taskPath + '/{id}', source,
      description: '使用提交返回的任务 ID。任务完成后读取视频和可用的实际 Token 用量',
      schema: { type: 'object', properties: {
        id: string, status: { enum: evidence.states },
        content: { type: 'object', properties: { video_url: media, last_frame_url: media } },
        usage: { type: 'object', properties: { total_tokens: integer } },
        error: { type: 'object', properties: { message: string } },
      } },
    },
  ],
}
const filename = key + '.plugin.js'

// The host executes a standalone JS file. Copy only the Ark video driver
// functions at build time, using NewToken's reviewed model profiles at runtime.
function doubaoFunction(name) {
  const found = doubao.match(new RegExp(`^(?:export )?(function ${name}\\([^\\n]*\\) \\{\\n[\\s\\S]*?^\\})$`, 'm'))
  if (!found) throw new Error(`Doubao Ark function changed: ${name}`)
  return found[1]
}
const doubaoSubmit = doubaoFunction('buildSubmitRequest')
const videoBranch = doubaoSubmit.indexOf('\n  const req = ctx.requestBody;\n  const metadata = req.metadata || {};')
if (videoBranch < 0 || !doubaoSubmit.slice(0, videoBranch).includes('if (imageTask(ctx))')) {
  throw new Error('Doubao Ark video submission branch changed')
}
const doubaoArk = [
  'const arkVideo = (() => {',
  'const VIDEO_MODELS = contract.models;',
  `const SEEDANCE_RESOLUTIONS = ${JSON.stringify(resolutions)};`,
  'const DEFAULT_VIDEO_PROFILE = { resolutions: SEEDANCE_RESOLUTIONS };',
  ...['trimmed', 'apiRoot', 'rewriteDraftTaskContent', 'normalizeResolution', 'videoProfile',
    'videoResolution', 'resolutionMaxPixels', 'estimateTokens', 'buildQueryRequest', 'parseTaskResult'].map(doubaoFunction),
  'function buildSubmitRequest(ctx) {' + doubaoSubmit.slice(videoBranch),
  'return { buildSubmitRequest, buildQueryRequest, parseTaskResult, estimateTokens };',
  '})();\n',
].join('\n')
const compiled = '// Generated by build.mjs from the reviewed NewToken Seedance documentation.\n' +
  'export const meta = ' + JSON.stringify(meta, null, 2) + ';\n' +
  'const contract = ' + JSON.stringify({ ...evidence, interfaceId, options: Object.fromEntries(Object.entries(options).map(([name, [, schema]]) => [name, schema.type])) }, null, 2) + ';\n' +
  doubaoArk +
  read('plugin.js')
const artifacts = {
  [`../../pkg/modelconfig/${key}.catalog.json`]: json(catalog),
  'sources.lock.json': json({ configuration: 'common', sources: [{ ...source, evidence: evidencePath, evidenceSha256: digest(read(evidencePath)) },
    { ...mini, evidence: miniPath, evidenceSha256: digest(read(miniPath)) }], discovery: { path: discoveryPath, authenticated: false }, deferred: evidence.deferred }),
  [`dist/${filename}`]: compiled,
  'dist/manifest.json': json({ key, version: meta.version, interface: interfaceId, file: filename, sha256: digest(compiled),
    inputs: Object.fromEntries(['build.mjs', 'plugin.js', evidencePath, miniPath, doubaoPath].map((file) => [file, digest(read(file))])) }),
}
for (const [name, content] of Object.entries(artifacts)) {
  if (process.argv.includes('--check')) {
    if (read(name) !== content) throw new Error(`Stale artifact ${name}`)
  } else {
    const file = new URL(name, root)
    fs.mkdirSync(new URL('.', file), { recursive: true })
    fs.writeFileSync(file, content)
  }
}
