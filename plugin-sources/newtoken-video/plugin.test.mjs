import assert from 'node:assert/strict'
import test from 'node:test'
import * as plugin from './dist/newtoken_video.plugin.js'

const interfaceId = Object.keys(plugin.meta.parameterInterfaces)[0]
const standard = 'doubao-seedance-2-5-260628'
const taskId = 'ultra720_submitted'
const origin = 'https://fixture.example'
const taskPath = '/api/v3/contents/generations/tasks'
const image = 'https://media.example/image.png'
const video = 'asset://ast-video-fixture'
const audio = 'https://media.example/audio.mp3'

function submitContext(options = {}, model = standard) {
  const intent = plugin.protocols.openai_video.decodeRequest({
    model, body: { kind: 'json', value: { prompt: 'A kite over the ocean', resolution: '720p', ...options } },
  })
  return {
    model, baseUrl: origin + '/', apiKey: 'fixture-key',
    requestBody: { ...intent.requestBody, protocolTemplate: interfaceId },
  }
}

test('the five documented models enforce distinct limits and omit upstream defaults', () => {
  const specs = [
    ['doubao-seedance-2-0-260128', '4k', 15],
    ['doubao-seedance-2-0-fast-260128', '720p', 15],
    ['doubao-seedance-2-0-mini-260615', '720p', 15],
    [standard, '4k', 30],
    ['doubao-seedance-2-5-flash-261115', '720p', 30],
  ]
  assert.deepEqual(new Set(plugin.meta.models), new Set(specs.map(([model]) => model)))
  const rules = plugin.meta.parameterInterfaces[interfaceId].modelRules
  for (const [model, resolution, maximum] of specs) {
    const request = plugin.buildSubmitRequest(submitContext({ resolution }, model))
    assert.equal(request.url, origin + taskPath)
    assert.equal(request.method, 'POST')
    assert.equal(request.headers.Authorization, 'Bearer fixture-key')
    assert.deepEqual(request.body, { model, resolution, content: [{ type: 'text', text: 'A kite over the ocean' }] })
    assert.equal(rules[model].parameters.resolution.required, true)
    assert.equal(rules[model].parameters.seconds?.maximum, maximum)
    assert.throws(() => plugin.buildSubmitRequest(submitContext({ resolution: undefined }, model)), /resolution/)
    if (resolution === '720p') {
      assert.throws(() => plugin.buildSubmitRequest(submitContext({ resolution: '4k' }, model)), /resolution/)
    }
    assert.equal(rules[model].parameters.seconds.minimum, 4)
    assert.equal(plugin.buildSubmitRequest(submitContext({ duration: maximum, resolution }, model)).body.duration, maximum)
    for (const duration of [-1, 3, 4.5, maximum + 1, 3600]) {
      assert.throws(() => plugin.buildSubmitRequest(submitContext({ duration, resolution }, model)), /seconds/)
    }
  }
})

test('Mini transmits the selected seconds and refuses stale channel bindings before charging', () => {
  const mini = 'doubao-seedance-2-0-mini-260615'
  const rule = plugin.meta.parameterInterfaces[interfaceId].modelRules[mini]
  assert.equal(new URL(rule.parameters.seconds.source.url).hostname, 'docs.volcengine.com')
  assert.equal(rule.mapping.seconds, 'seconds')
  for (const key of ['seconds', 'duration', 'duration_seconds']) {
    for (const seconds of [4, 10, 15]) {
      const ctx = submitContext({ [key]: seconds }, mini)
      assert.equal(plugin.buildSubmitRequest(ctx).body.duration, seconds)
      assert.equal(plugin.extractUsage(ctx).tokens, seconds * 21600)
      delete ctx.requestBody.input.seconds
      assert.throws(() => plugin.extractUsage(ctx), /未传递指定的视频时长/)
      assert.throws(() => plugin.buildSubmitRequest(ctx), /未传递指定的视频时长/)
    }
  }
})

test('completed video exposes only the settled token count, not upstream metadata or estimated tokens', () => {
  const render = plugin.protocols.openai_video.render
  const url = 'https://cdn.example/video.mp4'
  const data = { content: { video_url: url }, usage: { total_tokens: 87301, completion_tokens: 87000, internal: 1 } }
  assert.deepEqual(render({}, { status: 'SUCCESS', data }), { url, usage: { total_tokens: 87301 } })
  for (const total_tokens of [null, undefined, 0, -1, 0.25, '87301', Number.MAX_SAFE_INTEGER + 1]) {
    assert.deepEqual(render({}, { status: 'SUCCESS', data: { ...data, usage: { total_tokens } } }), { url })
  }
  assert.deepEqual(render({}, { status: 'IN_PROGRESS', data }), {})
  assert.equal(render({}, { status: 'FAILURE', data }).usage, undefined)
})

test('documented scalars and reference roles survive conversion, including explicit zero and false', () => {
  const ctx = submitContext({
    duration: 8, aspect_ratio: '9:16', seed: 0, generate_audio: false, watermark: false,
    return_last_frame: true, output_format: 'mp4', priority: 0, execution_expires_after: 3600,
    tools: [], safety_identifier: 'fixture-user', reference_image_urls: [image],
    reference_video_urls: [video], reference_audio_urls: [audio], omni_reference_task_type: 'reference',
  })
  assert.deepEqual(plugin.buildSubmitRequest(ctx).body, {
    model: standard, resolution: '720p', duration: 8, ratio: '9:16', seed: 0, generate_audio: false,
    watermark: false, return_last_frame: true, output_format: 'mp4', priority: 0, execution_expires_after: 3600,
    tools: [], safety_identifier: 'fixture-user', omni_reference_task_type: 'reference',
    content: [
      { type: 'text', text: 'A kite over the ocean' },
      { type: 'image_url', image_url: { url: image }, role: 'reference_image' },
      { type: 'video_url', video_url: { url: video }, role: 'reference_video' },
      { type: 'audio_url', audio_url: { url: audio }, role: 'reference_audio' },
    ],
  })
  assert.deepEqual(plugin.extractUsage(ctx), { tokens: 172800, resolution: '720p', has_reference_video: true })
  assert.deepEqual(plugin.extractUsage(submitContext()), { tokens: 86400, resolution: '720p', has_reference_video: false })
})

test('the frame constraint applies to all image roles and rejects simultaneous reference video', () => {
  const ctx = submitContext({ images: [{ role: 'first_frame', url: image }], last_frame: 'asset://ast-tail' })
  assert.deepEqual(plugin.buildSubmitRequest(ctx).body.content.slice(1), [
    { type: 'image_url', image_url: { url: image }, role: 'first_frame' },
    { type: 'image_url', image_url: { url: 'asset://ast-tail' }, role: 'last_frame' },
  ])
  assert.equal(plugin.buildSubmitRequest(submitContext({ last_frame: image })).body.content[1].role, 'last_frame')
  assert.throws(() => plugin.buildSubmitRequest(submitContext({ first_frame: image, last_frame: image, images: [image] })), /2 张/)
  assert.throws(() => plugin.buildSubmitRequest(submitContext({ first_frame: image, videos: [video] })), /不能同时传参考视频/)
  assert.throws(() => submitContext({ first_frame: image, images: [{ role: 'first_frame', url: image }] }), /各只能/)
})

test('unverified operations and invalid references are refused before the supplier call', () => {
  assert.throws(() => submitContext({ draft: true }), /draft/)
  assert.throws(() => submitContext({ content: [] }), /content/)
  assert.throws(() => plugin.buildSubmitRequest(submitContext({ images: ['data:image/png;base64,YQ=='] })), /HTTPS/)
  assert.throws(() => plugin.buildSubmitRequest(submitContext({ videos: [video], omni_reference_task_type: 'edit' })), /omni_reference_task_type/)
  assert.throws(() => plugin.buildSubmitRequest(submitContext({ omni_reference_task_type: 'reference' })), /omni_reference_task_type/)
  assert.throws(() => plugin.buildSubmitRequest(submitContext({ videos: [video], omni_reference_task_type: 'reference' }, 'doubao-seedance-2-0-260128')), /omni_reference_task_type/)
  assert.throws(() => plugin.buildSubmitRequest(submitContext({}, 'new-upstream-id')), /适用性未确认/)
})

test('polling and artifact downloads preserve the receipt ID, token usage and signed URL', () => {
  const ctx = { ...submitContext(), taskId }
  assert.equal(plugin.parseSubmitResponse(ctx, { body: { id: taskId } }).taskId, taskId)
  assert.equal(plugin.buildQueryRequest(ctx).url, origin + taskPath + '/' + taskId)
  for (const [status, expected] of [['queued', 'QUEUED'], ['processing', 'IN_PROGRESS'], ['failed', 'FAILURE']]) {
    assert.equal(plugin.parseTaskResult(ctx, { id: taskId, status }).status, expected)
  }
  const data = {
    id: taskId, status: 'succeeded', 'doubao-id': 'cgt-internal-id',
    content: { video_url: 'https://cdn.example/a.mp4?sig=a%2Bb&expires=2000000000', last_frame_url: 'https://cdn.example/frame.jpg' },
    usage: { total_tokens: 93366, completion_tokens: 93000 }, group_ratio: 1.5,
  }
  const result = plugin.parseTaskResult(ctx, data)
  assert.equal(result.status, 'SUCCESS')
  assert.equal(result.url, data.content.video_url)
  assert.equal(plugin.parseTaskResult(ctx, { ...data, id: data['doubao-id'] }).status, 'UNKNOWN')
  assert.equal(plugin.parseTaskResult(ctx, { ...data, content: {} }).status, 'UNKNOWN')
  assert.deepEqual(plugin.extractUsageOnComplete(ctx, result, data), { tokens: 93366 })
  assert.deepEqual(plugin.extractUsageOnComplete(ctx, result, { usage: { completion_tokens: 93366 } }), {})
  assert.deepEqual(plugin.listArtifacts({ status: 'SUCCESS', data }).map(({ key }) => key), ['video', 'last_frame'])
  assert.deepEqual(plugin.buildContentRequest({ ...ctx, data, artifactKey: 'video' }), {
    url: data.content.video_url, method: 'GET', credentialless: true,
  })
  assert.deepEqual(plugin.buildContentRequest({ ...ctx, data, artifactKey: 'last_frame', clientRequest: { method: 'HEAD' } }), {
    url: data.content.last_frame_url, method: 'HEAD', credentialless: true,
  })
})
