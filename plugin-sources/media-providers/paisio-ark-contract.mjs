import fs from 'node:fs';

export const paisioArkEvidencePath = 'evidence/paisio-ark-20261206.json';
const evidence = JSON.parse(fs.readFileSync(new URL(paisioArkEvidencePath, import.meta.url), 'utf8'));
export const paisioArkVersion = '2.1.7';

export function paisioArkContract(digest) {
  const {sources, paths, createSchema, querySchema, models, referenceLimits, useRules, estimate} = evidence;
  const properties = createSchema.properties;
  const id = 'interface:' + digest('paisio_media:POST:' + paths.create).slice(0, 16);
  const modes = ['text_video', 'image_video', 'frames', 'video_ref', 'audio_ref', 'mixed_ref'];
  const references = ['image_video', 'video_ref', 'audio_ref', 'mixed_ref'];
  const mediaURL = {type: 'string', pattern: '^(https://|asset://asset-)'};
  const source = sources.create;
  function parameter(vendorField, capabilities, description, schema, required = false) {
    const {default: documentedDefault, ...shape} = schema;
    return {
      ...shape, required, description, source,
      definition: {
        ...shape, ...(documentedDefault === undefined ? {} : {documentedDefault}),
        'x-channel-parameter': {vendorFields: [vendorField], capabilities, requiredIn: [], status: 'documented'},
      },
    };
  }
  const parameters = {
    model: parameter('model', ['base'], '方舟模型 ID，由网关填写', {type: 'string', enum: properties.model.enum}, true),
    prompt: parameter('content[].text', ['base'], '视频提示词', {type: 'string', minLength: 1}, true),
    seconds: parameter('duration', ['base'], '视频时长（秒）', properties.duration),
    resolution: parameter('resolution', ['base'], '输出分辨率', properties.resolution),
    aspect_ratio: parameter('ratio', ['base'], '画面比例，2.5 系列的首帧和首尾帧使用 adaptive', properties.ratio),
    seed: parameter('seed', ['base'], '随机种子', properties.seed),
    generate_audio: parameter('generate_audio', ['base'], '生成音频', properties.generate_audio),
    output_format: parameter('output_format', ['base'], '成片格式', properties.output_format),
    return_last_frame: parameter('return_last_frame', ['base'], '额外输出成片尾帧', properties.return_last_frame),
    watermark: parameter('watermark', ['base'], '水印兼容字段，Paisio 忽略传入值', properties.watermark),
    omni_reference_task_type: parameter('omni_reference_task_type', references, '全模态参考类型', properties.omni_reference_task_type),
    start_image_url: parameter('content[].image_url.url', ['first_frame', 'frames'], '首帧图片，传尾帧时必填', mediaURL),
    end_image_url: parameter('content[].image_url.url', ['frames'], '尾帧图片，须同时传首帧', mediaURL),
    images: parameter('content[].image_url.url', references, '参考图片', {type: 'array', items: mediaURL, maxItems: referenceLimits.images}),
    videos: parameter('content[].video_url.url', ['video_ref', 'mixed_ref'], '参考视频', {type: 'array', items: mediaURL, maxItems: referenceLimits.videos}),
    audios: parameter('content[].audio_url.url', ['audio_ref', 'mixed_ref'], '参考音频，须搭配参考图片或视频', {type: 'array', items: mediaURL, maxItems: referenceLimits.audios}),
  };
  const mapping = Object.fromEntries(Object.keys(parameters).map(field => [field, field]));
  Object.assign(mapping, {duration: 'seconds', duration_seconds: 'seconds', ratio: 'aspect_ratio', first_frame: 'start_image_url', last_frame: 'end_image_url'});
  const contract = {
    id, title: 'Paisio Seedance 方舟创建视频任务', method: 'POST', path: paths.create, kind: 'video',
    status: 'documented-interface-not-account-verification', source,
    parameters, mapping,
    // The host merges enabled capabilities by model. Keep the first-frame
    // requirement conditional on a supplied tail frame in the wire codec.
    modes: Object.fromEntries(modes.map(mode => [mode, {required: []}])),
    capabilities: {firstFrame: true, lastFrame: true, multipleReferences: true},
    pending: [
      '使用 Paisio 渠道密钥拉取型号后确认方舟接口适用性，账户专属售价仍按管理员配置',
      '首帧、首尾帧和多模态参考不可混用，普通参考按 9 图、3 视频、3 音频限制校验',
      'asset:// 仅支持当前账号和型号下可用的同类型素材，素材归属与状态由上游确认',
      '用量缺失时保留预扣，可用成片仍可下载；暂缺用量不按零结算',
    ],
  };
  const rules = {};
  for (const [model, limits] of Object.entries(models)) {
    const selected = structuredClone(parameters);
    for (const [key, shape] of [
      ['seconds', {maximum: limits.maxSeconds}], ['resolution', {enum: limits.resolutions}],
      ...(!limits.tailFrame ? [['return_last_frame', {enum: [false]}]] : []),
    ]) {
      Object.assign(selected[key], shape);
      Object.assign(selected[key].definition, shape);
    }
    if (!limits.outputFormats) delete selected.output_format;
    rules[model] = {
      ...contract,
      parameters: selected,
      mapping: Object.fromEntries(Object.entries(mapping).filter(([, field]) => Object.hasOwn(selected, field))),
    };
  }
  const fullContract = {...contract, modelRules: rules};
  const codec = {kind: 'video', paisioArk: true, submit: paths.create, query: paths.query.replace('{id}', '')};
  const providerModels = Object.fromEntries(Object.keys(models).map(model => [model, {...codec}]));
  const documents = [
    {
      id, title: contract.title, method: 'POST', path: paths.create,
      schema: createSchema, description: '方舟 JSON 协议，提示词和素材角色使用 content 数组', source,
    },
    {
      id: 'paisio-ark-query', title: 'Paisio Seedance 方舟查单', method: 'GET', path: paths.query,
      schema: querySchema, description: '使用原始任务 ID 查询，从 content 获取成片和可选尾帧', source: sources.query,
    },
  ];
  return {
    id, providerModels, interface: {...fullContract, codec: {...codec, wire: {}}},
    catalog: {interfaces: {[id]: fullContract}, documents, warnings: []},
    runtime: {id, models, referenceLimits, useRules, estimate, defaults: {
      duration: properties.duration.default,
      resolution: properties.resolution.default,
      ratio: properties.ratio.default,
    }},
  };
}
