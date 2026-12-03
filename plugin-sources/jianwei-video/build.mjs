import { createHash } from 'node:crypto'
import fs from 'node:fs'

const root = new URL('./', import.meta.url)
const read = (name) => fs.readFileSync(new URL(name, root), 'utf8').replace(/\r\n/g, '\n')
const digest = (value) => createHash('sha256').update(value).digest('hex')
const json = (value) => JSON.stringify(value, null, 2) + '\n'
const evidencePath = 'evidence/video-20261203.json'
const evidence = JSON.parse(read(evidencePath))
const { submit, task, discovery } = evidence
const key = 'jianwei_video'
const interfaceId = 'interface:' + digest(`${key}:POST:${submit.path}`).slice(0, 16)
const source = {
  url: evidence.url,
  sha256: evidence.publishedAsset.sha256,
  readAt: evidence.readAt,
  scope: evidence.title,
  status: 'reviewed-document-extract',
}
const url = { type: 'string', pattern: '^https?://' }
const modelIDs = Object.keys(submit.models)
const maxCost = { type: 'number', minimum: submit.maxCost.minimum }
const billingDefault = evidence.publicCatalog.observedBillingMode
const warnings = [
  '通过渠道密钥访问 /v1/models 获取实际型号。公开表中的型号仅提供已核对的参数限制',
  '支持公网 URL 参考素材。素材的类型、大小和实际时长由上游下载并校验',
  '公开表所列型号当前仅支持按条，省略计费方式时使用 per_video，并验证密钥可见的档位。采购报价不写入渠道售价',
  '成片在上游保留 3 小时，完成后应立即下载保存',
]

function interfaceContract(limits) {
  const modes = {
    text_video: { required: [] },
    ...(limits.images && { image_video: { required: [], optionalReferences: ['images'] } }),
    ...(limits.videos && { video_ref: { required: [], optionalReferences: ['images', 'videos'] } }),
    ...(limits.audios && { audio_ref: { required: [], optionalReferences: ['images', 'audios'] } }),
    ...(limits.videos && limits.audios && { mixed_ref: { required: [], optionalReferences: ['images', 'videos', 'audios'] } }),
  }
  const fields = {
    model: ['model', '接口型号，由网关填写', { type: 'string' }, ['base']],
    prompt: ['prompt', '视频提示词，最多 45000 个 Unicode 码点', { type: 'string', minLength: 1, maxLength: submit.promptMaxCodePoints }, ['base']],
    seconds: ['seconds', '视频时长（秒），以密钥支持的时长为准', { type: 'integer', minimum: limits.min, maximum: limits.max }, ['base']],
    aspect_ratio: ['ratio', '画面比例', { type: 'string', enum: submit.ratios }, ['base']],
    size: ['size', '兼容像素尺寸，上游据此选择最接近的比例', { type: 'string', pattern: '^[1-9][0-9]*[xX][1-9][0-9]*$' }, ['base']],
    resolution: ['resolution', '输出分辨率，以密钥可用档位为准', { type: 'string', enum: limits.resolutions }, ['base']],
    billing_mode: ['billing_mode', '上游计费方式，取决于密钥分组', { type: 'string', enum: submit.billingModes }, ['base']],
    max_cost: ['max_cost', '单次上游费用上限（人民币），0 表示不限', maxCost, ['base']],
    face_privacy: ['face_privacy', '对参考图片的人脸做局部加噪', { type: 'boolean' }, ['base']],
    ...(limits.images && {
      images: ['files', '参考图片 URL', { type: 'array', items: url, maxItems: limits.images }, ['image_video', 'video_ref', 'audio_ref', 'mixed_ref']],
    }),
    ...(limits.videos && {
      videos: ['files', '参考视频 URL，实际时长由上游校验', { type: 'array', items: url, maxItems: limits.videos }, ['video_ref', 'mixed_ref']],
    }),
    ...(limits.audios && {
      audios: ['files', limits.audioNeedsVisual ? '参考音频 URL，须搭配图或视频' : '参考音频 URL，实际时长由上游校验', { type: 'array', items: url, maxItems: limits.audios }, ['audio_ref', 'mixed_ref']],
    }),
  }
  const parameters = Object.fromEntries(Object.entries(fields).map(([name, [vendorField, description, schema, capabilities]]) => [name, {
    ...schema,
    required: submit.required.includes(name),
    description,
    source,
    definition: {
      ...schema,
      description,
      'x-channel-parameter': {
        vendorFields: [vendorField],
        capabilities: capabilities.filter((capability) => capability === 'base' || Object.hasOwn(modes, capability)),
        requiredIn: [],
        status: 'documented',
      },
    },
  }]))
  return {
    id: interfaceId, title: '见微灵矩创建视频任务', kind: 'video', method: 'POST', path: submit.path,
    status: 'documented-interface-not-account-verification', source, parameters,
    mapping: Object.fromEntries(Object.keys(parameters).map((field) => [field, field])),
    modes,
    capabilities: { firstFrame: false, lastFrame: false, multipleReferences: Boolean(limits.images) },
  }
}

const endpoint = interfaceContract({ min: 4, max: 30, resolutions: submit.resolutions, images: 30, videos: 10, audios: 10 })
endpoint.pending = warnings
endpoint.modelRules = Object.fromEntries(Object.entries(submit.models).map(([model, limits]) => [model, interfaceContract(limits)]))
const meta = {
  apiVersion: 1,
  key,
  name: evidence.provider + '视频',
  version: '2.1.1',
  author: { name: 'TripsCoder' },
  description: { en: 'Video generation through Jianwei', zh: '通过见微灵矩生成视频' },
  icon: 'text:JW',
  website: evidence.url,
  baseUrl: evidence.origin,
  auth: 'api_key',
  models: modelIDs,
  fetchMode: 'per_task',
  protocols: ['openai_video'],
  channelConfigurationOnly: true,
  modelDiscovery: { path: discovery.path, format: 'openai', sourceUrl: source.url, sourceSha256: source.sha256 },
  parameterInterfaces: { [interfaceId]: endpoint },
  usageSchema: {
    seconds: { type: 'number', unit: 'second', description: { en: 'Video generation unit price', zh: '视频生成单价' } },
    request_count: { type: 'number', unit: 'count', description: { en: 'Video generation price per video', zh: '视频生成单条价格' } },
    billing_mode: { enum: submit.billingModes, description: { en: 'Video billing mode', zh: '视频计费方式' } },
    resolution: { enum: submit.resolutions, description: { en: 'Output video resolution', zh: '输出视频分辨率' } },
  },
}

const catalog = {
  key, name: meta.name, baseURL: evidence.origin, docsURL: evidence.url, models: {}, interfaces: meta.parameterInterfaces,
  warnings,
  documents: [
    {
      id: interfaceId, title: endpoint.title, method: 'POST', path: submit.path, source,
      description: 'JSON 创建单条异步视频任务。首版将公网参考素材作为 files URL 项提交',
      schema: {
        type: 'object', required: submit.required,
        properties: {
          model: { type: 'string' }, prompt: { type: 'string', minLength: 1, maxLength: submit.promptMaxCodePoints },
          seconds: { type: 'integer', minimum: 4, maximum: 30 }, ratio: { type: 'string', enum: submit.ratios },
          aspect_ratio: { type: 'string', enum: submit.ratios }, size: { type: 'string' }, face_privacy: { type: 'boolean' },
          resolution: { type: 'string', enum: submit.resolutions },
          billing_mode: { type: 'string', enum: submit.billingModes }, max_cost: maxCost,
          files: { type: 'array', items: { type: 'object', required: ['url'], properties: { url } } },
        },
        'x-required-headers': { 'Idempotency-Key': { type: 'string', minLength: 8, maxLength: 128 } },
      },
    },
    {
      id: 'jianwei-video-task', title: '见微灵矩查询视频任务', method: 'GET', path: task.path, source,
      description: '按上游任务 ID 查询状态。优先通过 content_url 下载，缺失时用 download_url，签名地址无需密钥',
      schema: { type: 'object', properties: {
        id: { type: 'string' }, status: { type: 'string', enum: task.states }, seconds: { type: 'integer' },
        content_url: url, download_url: url, error_code: { type: 'string' }, error_message: { type: 'string' },
      } },
    },
  ],
}

const compiled = '// Generated by build.mjs from the reviewed Jianwei video documentation.\n' +
  'export const meta = ' + JSON.stringify(meta, null, 2) + ';\n' +
  'const contract = ' + JSON.stringify({ interfaceId, submit, task, discovery, billingDefault }, null, 2) + ';\n' + read('plugin.js')
const filename = `${key}.plugin.js`
const artifacts = {
  [`../../pkg/modelconfig/${key}.catalog.json`]: json(catalog),
  'sources.lock.json': json({ configuration: 'common', sources: [{ ...source, evidence: evidencePath, evidenceSha256: digest(read(evidencePath)), publishedAsset: evidence.publishedAsset.url }], publicCatalog: evidence.publicCatalog, discovery: { ...discovery, authenticated: false }, deferred: evidence.deferred }),
  [`dist/${filename}`]: compiled,
  'dist/manifest.json': json({ key, version: meta.version, interface: interfaceId, file: filename, sha256: digest(compiled),
    inputs: Object.fromEntries(['build.mjs', 'plugin.js', evidencePath].map((file) => [file, digest(read(file))])) }),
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
