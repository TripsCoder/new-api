// The negotiated interface is saved in the task state; old Paisio tasks keep
// using their original execution profile and query endpoint.
function paisioArkRequest(ctx, path, body) {
  const base = apiRoot(ctx).replace(/\/api\/v3$/, '');
  if (!/^https:\/\/[^/]+$/.test(base)) fail('Paisio Ark Base URL must be the supplier origin or /api/v3');
  const headers = auth(ctx);
  if (body !== undefined) headers['Content-Type'] = 'application/json';
  return {url: base + path, method: body === undefined ? 'GET' : 'POST', headers, ...(body === undefined ? {} : {body})};
}

function paisioArkMediaURL(value) {
  if (object(value)) value = value.url;
  if (typeof value !== 'string' || /\s|\\/.test(value) ||
      !publicReferenceURL(value) && !/^asset:\/\/asset-[A-Za-z0-9][A-Za-z0-9_-]{0,127}$/.test(value)) {
    fail('Paisio Ark references require a public HTTPS URL or a Paisio asset:// URI');
  }
  return value;
}

function normalizePaisioArk(ctx, p, body) {
  const model = ctx.upstreamModel || ctx.model;
  if (body.protocolTemplate !== PAISIO_ARK.id || !own(PAISIO_ARK.models, model) || body.operation !== 'video_generate') {
    fail('confirm the Paisio Seedance Ark protocol for the exact model first');
  }
  if (body.uploads?.length || ctx.files?.length) fail('Paisio Ark requires URL references');
  const limits = PAISIO_ARK.models[model];
  const input = Object.fromEntries(Object.entries(body.input).filter(([, value]) => value !== null));
  if (!text(input.prompt)) fail('prompt is required');
  for (const field of ['content', 'service_tier', 'draft', 'callback_url']) {
    if (own(input, field)) fail(field + ' is not supported by this Paisio Ark contract');
  }
  const content = [{type: 'text', text: input.prompt}];
  const start = pick(input, ['start_image_url', 'first_frame'], paisioArkMediaURL);
  const end = pick(input, ['end_image_url', 'last_frame'], paisioArkMediaURL);
  if (end && !start) fail('last frame requires a first frame');
  if (start) content.push({type:'image_url', image_url:{url:start}, role:'first_frame'});
  if (end) content.push({type:'image_url', image_url:{url:end}, role:'last_frame'});

  const counts = {};
  for (const [kind, role, aliases] of [
    ['images', 'reference_image', ['images', 'reference_images', 'reference_image_urls', 'image_urls']],
    ['videos', 'reference_video', ['videos', 'reference_videos', 'reference_video_urls', 'video_urls', 'reference_video']],
    ['audios', 'reference_audio', ['audios', 'reference_audios', 'reference_audio_urls', 'audio_urls', 'reference_audio']],
  ]) {
    const values = pick(input, aliases, value => array(value, kind)) || [];
    if (values.length > PAISIO_ARK.referenceLimits[kind]) fail(kind + ' exceeds the Paisio Ark reference limit');
    if (start && values.length) fail('first and last frames cannot be combined with ordinary references');
    const type = role.slice('reference_'.length) + '_url';
    for (const item of values) {
      if (object(item) && item.role !== undefined && item.role !== role) fail('reference role does not match ' + kind);
      content.push({type, [type]: {url: paisioArkMediaURL(item)}, role});
    }
    counts[kind] = values.length;
  }
  if (counts.audios && !counts.images && !counts.videos) fail('reference audio requires an image or a video');

  const outbound = {model, content};
  const scalar = {
    seconds: pick(input, ['seconds', 'duration', 'duration_seconds']),
    aspect_ratio: pick(input, ['aspect_ratio', 'ratio']),
    resolution: input.resolution,
    seed: input.seed,
    generate_audio: input.generate_audio,
    output_format: input.output_format,
    return_last_frame: input.return_last_frame,
    omni_reference_task_type: input.omni_reference_task_type,
    watermark: input.watermark,
  };
  for (const [field, value] of Object.entries(scalar)) {
    if (value === undefined) continue;
    const rule = p.parameterDefinitions?.[field];
    if (!rule) fail(field + ' is not supported by this Paisio model');
    validateDocumentValue(value, rule.definition, field);
    if (field === 'watermark') continue; // Paisio accepts but ignores the compatibility switch.
    outbound[field === 'seconds' ? 'duration' : field === 'aspect_ratio' ? 'ratio' : field] = value;
  }
  if (start && limits.maxSeconds === 30 && outbound.ratio !== undefined && outbound.ratio !== PAISIO_ARK.useRules.series25FrameRatio) {
    fail('Seedance 2.5 first and last frames require ratio adaptive');
  }
  if (own(outbound, 'omni_reference_task_type') && (start || !counts.images && !counts.videos)) {
    fail('omni_reference_task_type requires an ordinary reference image or video');
  }
  return {p, operation: body.operation, outbound, hasReferenceVideo: counts.videos > 0};
}

function paisioArkUsage(ctx, normalized) {
  if (ctx.usagePurpose === 'billing_ratios') fail('configure a token billing expression for this Paisio model');
  const {outbound, hasReferenceVideo} = normalized;
  const defaults = PAISIO_ARK.defaults;
  const resolution = outbound.resolution ?? defaults.resolution;
  const duration = outbound.duration ?? defaults.duration;
  const {pixels, divisor, framesPerSecond} = PAISIO_ARK.estimate;
  const [width, height] = pixels[resolution];
  // Locally reserve with a documented reference budget when real media duration
  // is unknown. This estimate is neither the supplier quote nor actual usage.
  const series = PAISIO_ARK.models[outbound.model].maxSeconds === 30 ? '2.5' : '2.0';
  const referenceSeconds = hasReferenceVideo ? PAISIO_ARK.useRules.referenceBudgetSecondsBySeries[series] : 0;
  const tokens = Math.ceil((duration + referenceSeconds) * width * height * framesPerSecond / divisor);
  return {tokens, resolution, has_reference_video: hasReferenceVideo};
}

function paisioArkResultURL(body, field) {
  const value = body?.content?.[field];
  return safeMediaURL(value) && value.startsWith('https://') ? value : '';
}

function paisioArkStatus(ctx, body) {
  if (!object(body) || body.id !== ctx.taskId || body.model !== (ctx.upstreamModel || ctx.model)) {
    return {status:'UNKNOWN', reason:'Paisio Ark task identity does not match'};
  }
  switch (body.status) {
    case 'queued':
      return {status:'QUEUED', progress:'0%'};
    case 'running':
      return {status:'IN_PROGRESS'};
    case 'succeeded': {
      const url = paisioArkResultURL(body, 'video_url');
      return url ? {status:'SUCCESS', progress:'100%', url} : {status:'UNKNOWN', reason:'missing Paisio Ark video URL'};
    }
    case 'failed':
      return {status:'FAILURE', progress:'100%', reason:failureReason(body)};
    default:
      return {status:'UNKNOWN', reason:'unrecognized Paisio Ark task status'};
  }
}

function paisioArkCompletionUsage(body) {
  if (body?.billing?.status === 'pending_usage' || body?.billing?.usage_conflict === true) return {};
  const tokens = body?.usage?.total_tokens;
  // Absent or contradictory usage must preserve the existing reservation.
  if (!Number.isSafeInteger(tokens) || tokens <= 0 ||
      body.usage.completion_tokens !== undefined && body.usage.completion_tokens !== tokens) return {};
  return {tokens};
}

function paisioArkArtifacts(body) {
  if (!paisioArkResultURL(body, 'video_url')) return [];
  const result = [{key:'video', type:'video', mimeType:body.output_format === 'mov' ? 'video/quicktime' : 'video/mp4'}];
  if (paisioArkResultURL(body, 'last_frame_url')) result.push({key:'last_frame', type:'image', mimeType:'image/jpeg'});
  return result;
}
