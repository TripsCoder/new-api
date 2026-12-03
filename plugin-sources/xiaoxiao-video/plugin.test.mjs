import assert from 'node:assert/strict'
import fs from 'node:fs'
import test from 'node:test'
import vm from 'node:vm'

const script = fs.readFileSync(new URL('./dist/xiaoxiao_video.plugin.js', import.meta.url), 'utf8')
const plugin = vm.runInNewContext(script.replace(/^export /gm, '') + '\n;({ buildSubmitRequest, buildQueryRequest, parseSubmitResponse, buildContentRequest, extractUsage, parseTaskResult, listArtifacts })')
const plain = (value) => JSON.parse(JSON.stringify(value))
function context(model, input, options = {}) {
  return { model, baseUrl: 'https://vendor.example/v1', apiKey: 'fixture',
    requestBody: { operation: 'video_generate', input }, ...options }
}

test('all four documented models use one POST endpoint and emit documented fields', () => {
  const img = 'data:image/png;base64,AAAA'
  const video = 'https://media.example/v.mp4'
  const audio = 'https://media.example/a.mp3'
  const input = { prompt: 'Clip', aspect_ratio: '16:9', duration: 8, resolution: '960P',
    generate_audio: false, input_reference: [img, img], reference_video: video,
    reference_audio: audio, start_image_url: img, end_image_url: img }
  const catalog = JSON.parse(fs.readFileSync(new URL('../../pkg/modelconfig/xiaoxiao_video.catalog.json', import.meta.url)))
  const schema = Object.values(catalog.interfaces)[0]
  for (const model of ['h3-video', 'h3-video-flex', 'h3-video-prism', 'h3-video-frames']) {
    const request = plain(plugin.buildSubmitRequest(context(model, input)))
    assert.equal(request.method, 'POST')
    assert.equal(request.url, 'https://vendor.example/v1/videos')
    assert.equal(request.headers.Authorization, 'Bearer fixture')
    assert.deepEqual(request.body, { model, duration: 8, output_count: 1, resolution: '960p',
      prompt: 'Clip', aspect_ratio: '16:9', generate_audio: false, input_reference: [img, img],
      reference_video: video, reference_audio: audio, first_frame: img, last_frame: img })
    assert.deepEqual(Object.keys(schema.modelRules[model].parameters), Object.keys(schema.parameters).filter(name => name !== 'metadata'))
    assert.deepEqual(schema.modelRules[model].parameters.seconds.maximum, model === 'h3-video-frames' ? 15 : 30)
  }
  const onlyTail = plain(plugin.buildSubmitRequest(context('h3-video-frames', { seconds: 15, end_image_url: img })))
  assert.deepEqual(onlyTail.body, { model: 'h3-video-frames', duration: 15, output_count: 1, last_frame: img })
  assert.deepEqual(Object.keys(schema.modelRules['h3-video-frames'].modes), ['frames'])
  for (const field of ['images', 'videos', 'audios']) {
    assert.ok(schema.modelRules['h3-video-frames'].parameters[field].definition['x-channel-parameter'].capabilities.includes('frames'))
  }
})

test('configured real model IDs replay both failed requests without inheriting legacy H3 limits', () => {
  const catalog = JSON.parse(fs.readFileSync(new URL('../../pkg/modelconfig/xiaoxiao_video.catalog.json', import.meta.url)))
  const protocolTemplate = Object.keys(catalog.interfaces)[0]
  const input = { prompt: 'Offline replay', seconds: 4, aspect_ratio: '16:9', generate_audio: true }
  for (const [model, resolution] of [['magi-2', '1080p'], ['H3满血版', '480p']]) {
    const ctx = context(model, { ...input, resolution })
    ctx.requestBody.protocolTemplate = protocolTemplate
    const body = plain(plugin.buildSubmitRequest(ctx).body)
    assert.deepEqual(body, { model, prompt: input.prompt, duration: 4, resolution, output_count: 1, aspect_ratio: '16:9', generate_audio: true })
    assert.deepEqual(plain(plugin.extractUsage(ctx)), { seconds: 4, billable_seconds: 4, resolution })
    ctx.requestBody.input = { prompt: input.prompt, duration: '35.5', resolution: '608p', generate_audio: false }
    assert.deepEqual(plain(plugin.buildSubmitRequest(ctx).body), { model, prompt: input.prompt, duration: 35.5, resolution: '608p', output_count: 1, generate_audio: false })
    assert.deepEqual(plain(plugin.extractUsage(ctx)), { seconds: 35.5, billable_seconds: 35.5, resolution: '608p' })
    assert.equal(catalog.interfaces[protocolTemplate].modelRules[model], undefined)
  }
})

test('new model execution requires a confirmed interface and explicit safe billing facts', () => {
  const catalog = JSON.parse(fs.readFileSync(new URL('../../pkg/modelconfig/xiaoxiao_video.catalog.json', import.meta.url)))
  const protocolTemplate = Object.keys(catalog.interfaces)[0]
  const ctx = context('H3满血版', { prompt: 'Offline', seconds: 4, resolution: '480p' })
  assert.throws(() => plugin.buildSubmitRequest(ctx), /请先确认该型号/)
  ctx.requestBody.protocolTemplate = protocolTemplate
  for (const seconds of [undefined, 0, -1, 3601, NaN, Infinity, 'NaN']) {
    ctx.requestBody.input = { prompt: 'Offline', seconds, resolution: '480p' }
    assert.throws(() => plugin.buildSubmitRequest(ctx), /duration/)
    assert.throws(() => plugin.extractUsage(ctx), /duration/)
  }
  for (const resolution of [undefined, '', 'unpriced-tier']) {
    ctx.requestBody.input = { prompt: 'Offline', seconds: 4, resolution }
    assert.throws(() => plugin.buildSubmitRequest(ctx), /计费 resolution/)
    assert.throws(() => plugin.extractUsage(ctx), /计费 resolution/)
  }
  ctx.requestBody.input = { prompt: 'Offline', seconds: 4, resolution: '480p', n: 2 }
  assert.throws(() => plugin.extractUsage(ctx), /output_count/)
  ctx.requestBody.input.n = 1
  ctx.requestBody.input.metadata = { unsupported: true }
  assert.throws(() => plugin.buildSubmitRequest(ctx), /metadata/)
  assert.throws(() => plugin.buildSubmitRequest(context('unreviewed-model', { prompt: 'Offline', seconds: 4 })), /尚未适配/)
})

test('v1.3 references, polling and content use the documented wire format', () => {
  const catalog = JSON.parse(fs.readFileSync(new URL('../../pkg/modelconfig/xiaoxiao_video.catalog.json', import.meta.url)))
  const ctx = context('H3满血版', { prompt: 'Offline', seconds: 4, resolution: '480p', images: ['https://media.example/ref.png'], start_image_url: 'https://media.example/first.png', end_image_url: 'https://media.example/last.png' })
  ctx.requestBody.protocolTemplate = Object.keys(catalog.interfaces)[0]
  const body = plain(plugin.buildSubmitRequest(ctx).body)
  assert.deepEqual(body.images, ctx.requestBody.input.images)
  assert.equal(body.input_reference, undefined)
  assert.equal(body.first_frame, ctx.requestBody.input.start_image_url)
  assert.equal(body.last_frame, ctx.requestBody.input.end_image_url)
  const submitted = plain(plugin.parseSubmitResponse(ctx, { body: { id: 'fixture', status: 'queued' } }))
  assert.equal(submitted.taskId, 'fixture')
  assert.equal(plugin.buildQueryRequest({ ...ctx, taskId: submitted.taskId }).url, 'https://vendor.example/v1/videos/fixture')
  assert.equal(plugin.parseTaskResult({}, { status: 'processing' }).status, 'IN_PROGRESS')
  for (const shape of [{ url: 'https://media.example/video.mp4' }, { video_url: 'https://media.example/video.mp4' }, { output: ['https://media.example/video.mp4'] }, { data: [{ url: 'https://media.example/video.mp4' }] }, { data: [{ video_url: 'https://media.example/video.mp4' }] }]) {
    const data = { id: submitted.taskId, status: 'succeeded', ...shape }
    const result = plugin.parseTaskResult({ taskId: submitted.taskId }, data)
    assert.equal(result.status, 'SUCCESS')
    const task = { status: 'SUCCESS', data, artifactKey: 'video' }
    assert.deepEqual(plain(plugin.listArtifacts(task)), [{ key: 'video', type: 'video' }])
    assert.deepEqual(plain(plugin.buildContentRequest(task)), { url: 'https://media.example/video.mp4', method: 'GET', credentialless: true })
  }
})

test('bounds count and per-model duration before building or pricing a request', () => {
  const input = { prompt: 'Clip', seconds: 8 }
  for (const n of [0, 2, 1.5, '1']) {
    assert.throws(() => plugin.extractUsage(context('h3-video', { ...input, output_count: n })), /output_count/)
  }
  assert.throws(() => plugin.buildSubmitRequest(context('h3-video-frames', { ...input, seconds: 16 })), /4–15/)
  assert.throws(() => plugin.buildSubmitRequest(context('h3-video-frames', input)), /first_frame 或 last_frame/)
  assert.throws(() => plugin.buildSubmitRequest(context('h3-video', { ...input, duration: 9 })), /参数别名冲突/)
  assert.throws(() => plugin.extractUsage(context('h3-video', { ...input, resolution: '1440p' })), /resolution/)
  assert.deepEqual(plain(plugin.extractUsage(context('h3-video', input))), { seconds: 8, billable_seconds: 8, resolution: '768p' })
  assert.deepEqual(plain(plugin.extractUsage(context('h3-video', { ...input, size: '1280x720' }))), { seconds: 8, billable_seconds: 8, resolution: '720p' })
})

test('a successful poll needs a safe video URL and failures preserve a sanitized reason', () => {
  const ctx = { taskId: 'fixture-task', apiKey: 'fixture-secret' }
  assert.equal(plugin.parseTaskResult(ctx, { status: 'completed' }).status, 'UNKNOWN')
  assert.equal(plugin.parseTaskResult(ctx, { id: 'wrong', status: 'completed', url: 'https://media.example/v.mp4' }).status, 'UNKNOWN')
  assert.equal(plugin.parseTaskResult(ctx, { id: ctx.taskId, status: 'in_progress' }).status, 'IN_PROGRESS')
  const failed = plugin.parseTaskResult(ctx, { status: 'failed', error: { message: 'failed fixture-secret https://media.example/private' } })
  assert.equal(failed.status, 'FAILURE')
  assert.equal(failed.reason, 'failed [redacted] [URL]')
  assert.deepEqual(plain(plugin.listArtifacts({ status: 'SUCCESS', data: { status: 'succeeded', url: 'https://media.example/v.mp4' } })), [{ key: 'video', type: 'video' }])
})
