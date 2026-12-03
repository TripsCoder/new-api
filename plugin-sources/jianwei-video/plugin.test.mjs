import assert from 'node:assert/strict'
import test from 'node:test'
import * as plugin from './dist/jianwei_video.plugin.js'

const interfaceId = Object.keys(plugin.meta.parameterInterfaces)[0]
function submission(model, input) {
  const intent = plugin.protocols.openai_video.decodeRequest({ model, body: { kind: 'json', value: input } })
  return {
    model, baseUrl: 'https://test.example/v1/', apiKey: 'fixture-key', publicTaskId: 'task_fixture_001',
    requestBody: { ...intent.requestBody, protocolTemplate: interfaceId },
  }
}

test('all five documented models keep distinct limits and omit unset options', () => {
  for (const [model, min, max, defaultSeconds, resolution] of [
    ['fh-magi2', 4, 30, 5, '1080p'],
    ['vm-magi2', 4, 12, 5, '1080p'],
    ['seedance_v2.5', 4, 30, 30, '720p'],
    ['seedance_v2.5_full', 5, 30, 30, '720p'],
    ['seedance_v2.0_fast', 4, 15, 15, '720p'],
  ]) {
    const context = submission(model, { prompt: '测试' })
    const request = plugin.buildSubmitRequest(context)
    assert.equal(request.url, 'https://test.example/v1/videos')
    assert.equal(request.headers['Idempotency-Key'], 'task_fixture_001')
    assert.deepEqual(request, plugin.buildSubmitRequest(context))
    assert.deepEqual(request.body, { model, prompt: '测试', billing_mode: 'per_video' })
    assert.deepEqual(plugin.extractUsage(context), { seconds: defaultSeconds, request_count: 1, resolution, billing_mode: 'per_video' })
    assert.throws(() => plugin.buildSubmitRequest(submission(model, { prompt: '测试', resolution: '480p' })), /分辨率/)
    for (const seconds of [min, max]) {
      assert.equal(plugin.buildSubmitRequest(submission(model, { prompt: '测试', seconds })).body.seconds, seconds)
    }
    for (const seconds of [min - 1, max + 1, 6.5, '6', null]) {
      assert.throws(() => plugin.buildSubmitRequest(submission(model, { prompt: '测试', seconds })), /整数/)
    }
  }
})

test('reference rules and field names are specific to the documented model', () => {
  const audio = 'https://media.example/test.wav'
  const image = 'https://media.example/test.png'
  assert.throws(() => plugin.buildSubmitRequest(submission('vm-magi2', { prompt: '测试', audios: [audio] })), /须搭配/)
  assert.throws(() => plugin.buildSubmitRequest(submission('fh-magi2', { prompt: '测试', audios: [audio] })), /须搭配/)
  assert.throws(() => plugin.buildSubmitRequest(submission('seedance_v2.0_fast', { prompt: '测试', audios: [audio] })), /素材限制/)
  assert.throws(() => plugin.buildSubmitRequest(submission('seedance_v2.5_full', { prompt: '测试', images: Array(30).fill(image), audios: [audio] })), /合计/)
  assert.throws(() => plugin.buildSubmitRequest(submission('seedance_v2.0_fast', { prompt: '测试', images: Array(10).fill(image) })), /素材限制/)
  assert.throws(() => plugin.buildSubmitRequest(submission('seedance_v2.5', { prompt: '测试', images: ['data:image/png;base64,AAAA'] })), /公开 HTTP/)
  assert.throws(() => submission('vm-magi2', { prompt: '测试', first_frame: image }), /首帧/)
  assert.throws(() => plugin.buildSubmitRequest(submission('seedance_v2.5_full', { prompt: '测试', max_cost: -1 })), /非负数字/)
  const request = plugin.buildSubmitRequest(submission('seedance_v2.5_full', {
    prompt: '参考@音频1', reference_audio: audio, ratio: '9:16', size: '1920x1080',
    resolution: '4k', face_privacy: false, max_cost: 0,
  }))
  assert.deepEqual(request.body, {
    model: 'seedance_v2.5_full', prompt: '参考@音频1', ratio: '9:16', resolution: '4k',
    billing_mode: 'per_video', face_privacy: false, max_cost: 0, files: [{ url: audio }],
  })
})

test('completion duration, file link and failure status serve separate purposes', () => {
  const context = { taskId: 'vid_fixture', apiKey: 'fixture-key' }
  const done = { id: context.taskId, status: 'completed', seconds: 8, requested_seconds: 10, actual_cost: 123,
    content_url: 'https://dl1.g7zy.com/v/fixture-signature' }
  const result = plugin.parseTaskResult(context, done)
  assert.equal(result.status, 'SUCCESS')
  assert.deepEqual(plugin.extractUsageOnComplete(context, result, done), { seconds: 8 })
  assert.deepEqual(plugin.extractUsageOnComplete({ ...context, state: { billingMode: 'per_video' } }, result, done), {})
  assert.deepEqual(plugin.extractUsageOnComplete(context, result, { ...done, seconds: 999999999 }), {})
  assert.equal(plugin.parseTaskResult(context, { ...done, content_url: null }).status, 'UNKNOWN')
  const withFallback = { ...done, content_url: null, download_url: 'https://cdn.example/fallback.mp4' }
  assert.deepEqual(plugin.buildContentRequest({ artifactKey: 'video', data: withFallback }), {
    url: withFallback.download_url, method: 'GET', credentialless: true,
  })
  assert.equal(plugin.parseTaskResult(context, { ...done, id: 'vid_wrong' }).status, 'UNKNOWN')
  const cancelled = plugin.parseTaskResult(context, { id: context.taskId, status: 'cancelled',
    error_code: 'VIDEO_CANCELLED', error_message: 'fixture-key https://example.com/token' })
  assert.equal(cancelled.status, 'FAILURE')
  assert.equal(cancelled.reason, 'VIDEO_CANCELLED [redacted] [redacted]')
})
