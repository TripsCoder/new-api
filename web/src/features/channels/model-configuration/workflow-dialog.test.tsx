import { readFileSync, writeFileSync } from 'node:fs'
import path from 'node:path'

import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  waitFor,
  render,
  screen,
  fireEvent,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import publicCatalog from '../../../channel-workflow-catalog.fixture.json'
import { channelSchema } from '../types'
import { createSharedGroup } from './configuration'
import {
  applyDocumentInterface,
  projectDocumentInterfaces,
} from './document-interfaces'
import { MappingPreview } from './mapping-preview'
import { ModelConfigurationDialog } from './model-configuration-dialog'
import { ModelFieldsEditor } from './model-fields-editor'
import { ParameterFields } from './parameter-fields'
import type { Catalog, Configuration } from './types'
import { ParameterComparison, FunctionChoice } from './workflow-panels'

const mocks = vi.hoisted(() => ({
  get: vi.fn(),
  save: vi.fn(),
  check: vi.fn(),
  fetch: vi.fn(),
  discovered: vi.fn<() => string[]>(),
  tryCall: vi.fn(),
}))
vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (s: string) => s, i18n: { language: 'en' } }),
}))
vi.mock('./api', () => ({
  getModelConfiguration: mocks.get,
  saveModelConfiguration: mocks.save,
  checkModelConfiguration: mocks.check,
  getConfigurationAvailability: vi.fn(),
  tryModelConfiguration: mocks.tryCall,
  getRealConfigurationTask: vi.fn(),
  getRealConfigurationArtifacts: vi.fn(),
  restoreModelConfiguration: vi.fn(),
}))
vi.mock('../hooks/use-channel-model-discovery', () => ({
  useChannelModelDiscovery: () => ({
    status: 'success',
    models: mocks.discovered() ?? ['A', 'B', 'C', 'new'],
    fetch: mocks.fetch,
  }),
}))
const source = { url: 'https://docs.example/models' }
const catalog = {
  key: 'yuxibox_media',
  name: 'fixture',
  docsURL: source.url,
  baseURL: 'https://fixture.invalid',
  documents: [],
  warnings: [],
  models: Object.fromEntries(
    ['A', 'B', 'C'].map((id) => [
      id,
      {
        id,
        kind: 'video',
        status: 'reviewed',
        parameters: {
          prompt: { type: 'string' },
          images: { type: 'array', items: { type: 'string' } },
          videos: { type: 'array', items: { type: 'string' } },
          audios: { type: 'array', items: { type: 'string' } },
          seconds: { type: 'number', default: 5 },
          resolution: { type: 'string', enum: ['720p', '1080p'] },
        },
        mapping: {},
        modes: {
          text_video: { required: [] },
          image_video: { required: [] },
          video_ref: { required: [] },
          audio_ref: { required: [] },
          mixed_ref: { required: [] },
        },
        source,
      },
    ])
  ),
} as Catalog
let baseline: Configuration
const channel = channelSchema.parse({
  id: 9001,
  type: 61,
  key: '',
  status: 1,
  name: 'fixture',
  models: 'A,B,C,old',
  created_time: 0,
  test_time: 0,
  response_time: 0,
  balance_updated_time: 0,
})
function mount(models = 'old', preview = true) {
  return render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <ModelConfigurationDialog
        channel={{ ...channel, models }}
        open
        onOpenChange={vi.fn()}
        preview={preview}
      />
    </QueryClientProvider>
  )
}
async function advanceToParameters(
  enableVideoInputs = false,
  framesOnly = false,
  expectFullDefaults = false
) {
  await screen.findByRole('button', {
    name: 'Next: output type and functions',
  })
  await userEvent.click(
    screen.getByRole('button', { name: 'Next: output type and functions' })
  )
  if (enableVideoInputs) {
    if (framesOnly && expectFullDefaults) {
      expect(
        screen.getByRole('checkbox', { name: /^Text to video/ })
      ).toHaveAttribute('aria-disabled', 'true')
      expect(
        screen.getAllByText('First or last frame required').length
      ).toBeGreaterThan(0)
    }
    const inputs = [
      /^Use first and last frames/,
      /^Use a reference image/,
      /^Use reference video/,
      /^Use reference audio/,
    ]
    if (!framesOnly) inputs.unshift(/^Text to video/)
    if (expectFullDefaults) {
      inputs.push(/^First-frame reference/)
    }
    for (const name of inputs) {
      const control = screen.getByRole('checkbox', { name })
      if (expectFullDefaults) expect(control).toBeChecked()
      if (framesOnly && name !== inputs[0]) {
        expect(control).toHaveAccessibleName(/1 \/ 1/)
      }
      if (control.getAttribute('aria-checked') !== 'true') {
        await userEvent.click(control)
      }
      if (framesOnly && name !== inputs[0]) {
        expect(control).toBeChecked()
        await userEvent.click(control)
        expect(control).not.toBeChecked()
        await userEvent.click(control)
      }
    }
  }
  await userEvent.click(
    screen.getByRole('button', { name: 'Next: documented parameters' })
  )
  await screen.findByText('Parameters for this function')
}
describe('actual channel workflow dialog', () => {
  it('lets an administrator supplement missing video fields and retains them after interface selection and reopening', async () => {
    const template = structuredClone(catalog.models.A)
    template.id = 'interface:manual'
    template.interfaceId = template.id
    delete template.parameters.videos
    delete template.modes.video_ref
    const manualCatalog = {
      ...catalog,
      interfaces: { [template.id]: template },
      models: { A: { ...template, id: 'A' } },
    }
    let current = createSharedGroup(
      {
        format: 'channel-model-configuration/v1',
        revision: 0,
        provider: catalog.key,
        groups: {},
        bindings: {},
      },
      manualCatalog,
      ['A'],
      'g'
    )
    function Fixture() {
      const [draft, setDraft] = useState(current)
      return (
        <FunctionChoice
          draft={draft}
          catalog={
            projectDocumentInterfaces(manualCatalog, ['A'], 'video', draft) ??
            manualCatalog
          }
          selected={['A']}
          groupId='g'
          kind='video'
          onKind={vi.fn()}
          onChange={(next) => {
            current = next
            setDraft(next)
          }}
        />
      )
    }
    const view = render(<Fixture />)
    await userEvent.click(
      screen.getByRole('button', {
        name: 'Supplement missing capability: Use reference video',
      })
    )
    expect(
      screen.getByRole('button', { name: 'Apply supplement to draft' })
    ).toBeDisabled()
    await userEvent.type(
      screen.getByLabelText('Provider field name · videos'),
      'reference_videos'
    )
    await userEvent.type(
      screen.getByLabelText('Manual support evidence'),
      'Provider confirmed URL array'
    )
    await userEvent.click(
      screen.getByRole('button', { name: 'Apply supplement to draft' })
    )
    expect(
      screen.getByRole('checkbox', { name: /^Use reference video/ })
    ).toBeChecked()
    const applied = applyDocumentInterface(
      current,
      manualCatalog,
      ['A'],
      'g',
      template.id
    )
    const reopened = JSON.parse(JSON.stringify(applied)) as Configuration
    expect(
      reopened.bindings.A.video_ref.protocol?.supplement?.video_ref.fields
        .videos.vendor
    ).toBe('reference_videos')
    expect(
      projectDocumentInterfaces(manualCatalog, ['A'], 'video', reopened)?.models
        .A.parameters.videos
    ).toBeDefined()
    view.unmount()
  })
  it('filters legacy generic mappings and media fields when switching the selected capability', () => {
    const mode = {
      enabled: true,
      input: {},
      parameters: {
        prompt: { type: 'string' },
        seconds: { type: 'integer' },
        images: { type: 'array' },
        videos: { type: 'array' },
        audios: { type: 'array' },
      },
      mapping: {
        prompt: 'prompt',
        seconds: 'seconds',
        images: 'images',
        videos: 'videos',
        audios: 'audios',
        seed: '@ignore',
        quality: '@ignore',
        n: '@reject',
      },
      cost: { amount: null, confirmed: false },
    }
    const before = structuredClone(mode)
    const { rerender } = render(
      <MappingPreview mode={mode} capability='text_video' onChange={vi.fn()} />
    )
    expect(
      screen.queryByRole('combobox', { name: '处理方式: seed' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('combobox', { name: '处理方式: quality' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('combobox', { name: '处理方式: images' })
    ).not.toBeInTheDocument()
    rerender(
      <MappingPreview mode={mode} capability='image_video' onChange={vi.fn()} />
    )
    expect(
      screen.getByRole('combobox', { name: '处理方式: images' })
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('combobox', { name: '处理方式: videos' })
    ).not.toBeInTheDocument()
    rerender(
      <MappingPreview mode={mode} capability='mixed_ref' onChange={vi.fn()} />
    )
    expect(
      screen.getByRole('combobox', { name: '处理方式: videos' })
    ).toBeInTheDocument()
    expect(
      screen.getByRole('combobox', { name: '处理方式: audios' })
    ).toBeInTheDocument()
    expect(mode).toEqual(before)
  })

  it('compares different documented duration aliases in one row without changing their stored keys', () => {
    const reference = {
      ...catalog,
      models: {
        ...catalog.models,
        A: {
          ...catalog.models.A,
          parameters: { seconds: { type: 'integer', default: 5 } },
        },
        B: {
          ...catalog.models.B,
          parameters: { duration: { type: 'integer', default: 8 } },
        },
      },
    }
    const document = createSharedGroup(
      {
        format: 'channel-model-configuration/v1',
        provider: catalog.key,
        revision: 0,
        groups: {},
        bindings: {},
      },
      reference,
      ['A', 'B'],
      'g'
    )
    render(
      <ParameterComparison
        draft={document}
        baseline={document}
        models={['A', 'B']}
        modeKey='text_video'
      />
    )
    expect(screen.getAllByText('时长')).toHaveLength(1)
    expect(screen.getByText('当前默认：5')).toBeInTheDocument()
    expect(screen.getByText('当前默认：8')).toBeInTheDocument()
    expect(document.bindings.A.text_video.input).toHaveProperty('seconds', 5)
    expect(document.bindings.B.text_video.input).toHaveProperty('duration', 8)
  })

  it('shows inherited required fields read-only and one editable duration policy including ignore', async () => {
    const initial = {
      enabled: true,
      input: {},
      parameters: {
        prompt: { type: 'string', required: true },
        seconds: { type: 'integer' },
      },
      mapping: {
        prompt: 'prompt',
        seconds: 'seconds',
        duration: 'seconds',
        duration_seconds: 'seconds',
      },
      cost: { amount: null, confirmed: false },
    }
    function Editor() {
      const [mode, setMode] = useState(initial)
      return (
        <>
          <ParameterFields
            mode={mode}
            onChange={(next) => setMode(next as typeof initial)}
          />
          <MappingPreview
            documentedNames={{ seconds: 'duration' }}
            mode={mode}
            onChange={(next) => setMode(next as typeof initial)}
          />
          <output data-testid='policies'>{JSON.stringify(mode.mapping)}</output>
        </>
      )
    }
    render(<Editor />)
    expect(
      within(screen.getByRole('table')).getAllByText('duration')
    ).toHaveLength(2)
    expect(
      within(screen.getByRole('table')).queryByText('seconds')
    ).not.toBeInTheDocument()
    expect(screen.getByTestId('required-parameter-prompt')).toHaveTextContent(
      'Required by the document'
    )
    expect(
      screen.queryByRole('textbox', { name: 'Prompt' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('combobox', { name: '处理方式: prompt' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('combobox', { name: '处理方式: duration' })
    ).not.toBeInTheDocument()
    await userEvent.click(
      screen.getByRole('combobox', { name: '处理方式: seconds' })
    )
    await userEvent.click(screen.getByRole('option', { name: '明确忽略' }))
    expect(
      JSON.parse(screen.getByTestId('policies').textContent ?? '{}')
    ).toMatchObject({
      seconds: '@ignore',
      duration: '@ignore',
      duration_seconds: '@ignore',
      prompt: 'prompt',
    })
  })
  beforeEach(() => {
    mocks.discovered.mockReset()
    baseline = createSharedGroup(
      {
        format: 'channel-model-configuration/v1',
        provider: 'yuxibox_media',
        revision: 1,
        groups: {},
        bindings: {},
      },
      catalog,
      ['A', 'B', 'C'],
      'original'
    )
    mocks.get.mockResolvedValue({
      pluginVersion: '2.0.1',
      configuration: baseline,
      catalog,
      versions: [],
    })
    mocks.save.mockImplementation(async (_id, doc) => ({
      ...doc,
      revision: 2,
    }))
    mocks.tryCall.mockResolvedValue({
      taskId: 'isolated-fake-test',
      status: 'SUBMITTED',
    })
    mocks.check.mockResolvedValue({
      kind: 'input_check',
      actualCall: false,
      request: {},
      message: 'fixture',
    })
  })
  it('previews historical parameters from the new-model entry and applies only to the draft', async () => {
    baseline.groups.original.modes.text_video.parameters = {
      ...baseline.groups.original.modes.text_video.parameters,
      resolution: { type: 'string', enum: ['1080p'] },
    }
    baseline.groups.original.modes.text_video.input.resolution = '1080p'
    const saved = structuredClone(baseline)
    mount('B,C,old', false)
    const panel = await screen.findByRole('region', {
      name: 'Saved parameter configuration',
    })
    expect(within(panel).getByText('A')).toBeInTheDocument()
    await userEvent.click(
      within(panel).getByRole('button', {
        name: 'Preview parameter refresh from documentation',
      })
    )
    expect(within(panel).getByRole('table')).toBeInTheDocument()
    expect(mocks.save).not.toHaveBeenCalled()
    await userEvent.click(
      within(panel).getByRole('button', {
        name: 'Apply refresh to draft',
      })
    )
    expect(baseline).toEqual(saved)
    expect(mocks.save).not.toHaveBeenCalled()
    expect(mocks.check).not.toHaveBeenCalled()
    expect(mocks.tryCall).not.toHaveBeenCalled()
    await userEvent.click(
      within(panel).getByRole('button', {
        name: 'Preview parameter refresh from documentation',
      })
    )
    expect(
      within(panel).getByText('No parameter changes to apply')
    ).toBeInTheDocument()
  })
  it.each([
    ['aotian_video', 'seedance2.0'],
    ['fenglang_video', 'seedance-2.5'],
    ['fenglang_video', 'doubao-seedance-2-5-260628'],
    ['fenglang_video', 'doubao-seedance-2-5-260628-corp'],
    ['apipath_video', 'seedance-2.5-YZ'],
    ['kuaizi_video', 'wan3.0-video'],
    ['kuaizi_video', 'wan3.0-video-prime'],
    ['xiaoxiao_video', 'h3-video'],
    ['xiaoxiao_video', 'h3-video-flex'],
    ['xiaoxiao_video', 'h3-video-prism'],
    ['xiaoxiao_video', 'h3-video-frames'],
    ['xiaoxiao_video', 'H3满血版'],
    ['xiaoxiao_video', 'magi-2'],
    ['monkeyapi_image', 'gpt-image-1'],
    ['monkeyapi_image', 'gpt-image-2.6-flare-超分'],
    ['jianwei_video', 'seedance_v2.5'],
    ['paisio_media', 'doubao-seedance-2-5-260628'],
    ['newtoken_video', 'doubao-seedance-2-5-260628'],
  ])(
    'opens the complete %s/%s configuration workflow with its generated catalog',
    async (provider, model) => {
      const kuaizi = provider === 'kuaizi_video'
      const xiaoxiao = provider === 'xiaoxiao_video'
      const unifiedXiaoxiao = xiaoxiao && ['H3满血版', 'magi-2'].includes(model)
      const monkeyapi = provider === 'monkeyapi_image'
      const jianwei = provider === 'jianwei_video'
      const paisioArk = provider === 'paisio_media'
      const newtoken = provider === 'newtoken_video'
      const arkVideo = paisioArk || newtoken
      const videoDocumentFields = arkVideo
        ? ['resolution', 'output_format', 'return_last_frame']
        : ['resolution', 'max_cost', 'billing_mode', 'face_privacy']
      if (newtoken) {
        videoDocumentFields.push(
          'priority',
          'execution_expires_after',
          'tools',
          'safety_identifier',
          'omni_reference_task_type'
        )
      }
      const monkeyapiUpscale = monkeyapi && model.endsWith('-超分')
      const framesOnly = model === 'h3-video-frames'
      if (xiaoxiao) {
        mocks.discovered.mockReturnValue([
          'h3-video',
          'h3-video-flex',
          'h3-video-prism',
          'h3-video-frames',
          'H3满血版',
          'magi-2',
        ])
      }
      if (monkeyapi) {
        mocks.discovered.mockReturnValue([model, 'dall-e-3'])
      }
      const jianweiModels = [
        'fh-magi2',
        'vm-magi2',
        'seedance_v2.5',
        'seedance_v2.5_full',
        'seedance_v2.0_fast',
      ]
      if (jianwei) mocks.discovered.mockReturnValue(jianweiModels)
      const actual = JSON.parse(
        readFileSync(
          path.resolve(
            '..',
            'pkg/modelconfig',
            `${paisioArk ? 'paisio_ark' : provider}.catalog.json`
          ),
          'utf8'
        )
      ) as Catalog
      if (paisioArk) {
        const legacy = JSON.parse(
          readFileSync(
            path.resolve('..', 'pkg/modelconfig/catalog.json'),
            'utf8'
          )
        ).providers.paisio_media as Catalog
        Object.assign(actual, {
          ...legacy,
          models: {},
          interfaces: { ...legacy.interfaces, ...actual.interfaces },
          documents: [...legacy.documents, ...actual.documents],
          warnings: [...legacy.warnings, ...actual.warnings],
        })
      }
      const arkModels = [
        model,
        'doubao-seedance-2-5-flash-261115',
        'doubao-seedance-2-0-260128',
        'doubao-seedance-2-0-fast-260128',
        'doubao-seedance-2-0-mini-260615',
      ]
      if (arkVideo) mocks.discovered.mockReturnValue(arkModels)
      const versions: Record<string, string> = {
        kuaizi_video: '2.1.2',
        xiaoxiao_video: '2.1.4',
        monkeyapi_image: '2.0.1',
        jianwei_video: '2.1.1',
        paisio_media: '2.1.7',
        newtoken_video: '2.1.0',
      }
      mocks.get.mockResolvedValueOnce({
        pluginVersion: versions[provider] ?? '2.1.0',
        configuration: {
          format: 'channel-model-configuration/v1',
          provider,
          revision: 0,
          groups: {},
          bindings: {},
        },
        catalog: actual,
        versions: [],
      })
      const view = mount(paisioArk ? 'video-pro-720p' : '', false)
      if (jianwei || newtoken) {
        await screen.findByRole('checkbox', { name: model })
        for (const name of newtoken ? arkModels : jianweiModels) {
          expect(screen.getByRole('checkbox', { name })).toBeEnabled()
        }
      }
      if (xiaoxiao || monkeyapi || jianwei || arkVideo) {
        await userEvent.click(
          await screen.findByRole('checkbox', { name: model })
        )
      } else {
        await userEvent.click(
          await screen.findByText('View documented models or enter a model ID')
        )
        await userEvent.type(
          screen.getByPlaceholderText(
            'Enter an exact model ID and press Enter'
          ),
          `${model}{Enter}`
        )
      }
      const captureSave =
        kuaizi ||
        xiaoxiao ||
        monkeyapi ||
        jianwei ||
        arkVideo ||
        provider === 'apipath_video' ||
        model.startsWith('doubao-seedance-')
      if (monkeyapi) {
        await userEvent.click(
          screen.getByRole('button', {
            name: 'Next: output type and functions',
          })
        )
        await userEvent.click(screen.getByRole('button', { name: 'Image' }))
        const imageCapabilities = monkeyapiUpscale
          ? [/^Text to image/]
          : [/^Text to image/, /^Image to image/]
        for (const name of imageCapabilities) {
          const capability = screen.getByRole('checkbox', { name })
          if (capability.getAttribute('aria-checked') !== 'true') {
            await userEvent.click(capability)
          }
          expect(capability).toBeChecked()
        }
        if (monkeyapiUpscale) {
          expect(
            screen.getByRole('checkbox', { name: /^Image to image/ })
          ).not.toBeChecked()
        }
        await userEvent.click(
          screen.getByRole('button', { name: 'Next: documented parameters' })
        )
        await screen.findByText('Parameters for this function')
      } else if (jianwei || arkVideo) {
        await userEvent.click(
          screen.getByRole('button', {
            name: 'Next: output type and functions',
          })
        )
        for (const name of [
          /^Text to video/,
          /^Use a reference image/,
          /^Use reference video/,
          /^Use reference audio/,
        ]) {
          const capability = screen.getByRole('checkbox', { name })
          if (capability.getAttribute('aria-checked') !== 'true') {
            await userEvent.click(capability)
          }
          expect(capability).toBeChecked()
        }
        const frames = screen.getByRole('checkbox', {
          name: /^Use first and last frames/,
        })
        if (arkVideo) {
          if (frames.getAttribute('aria-checked') !== 'true') {
            await userEvent.click(frames)
          }
          const firstFrame = screen.getByRole('checkbox', {
            name: /^First-frame reference/,
          })
          if (firstFrame.getAttribute('aria-checked') !== 'true') {
            await userEvent.click(firstFrame)
          }
          expect(firstFrame).toBeChecked()
          expect(frames).toBeChecked()
        } else {
          expect(frames).not.toBeChecked()
        }
        await userEvent.click(
          screen.getByRole('button', { name: 'Next: documented parameters' })
        )
        if (paisioArk) {
          await userEvent.click(
            screen.getByRole('combobox', {
              name: `${model}: Documented interface`,
            })
          )
          await userEvent.click(
            screen.getByRole('option', {
              name: /Paisio Seedance 方舟创建视频任务/,
            })
          )
        }
        const parameters = within(
          await screen.findByTestId('selected-capability-parameters')
        )
        for (const field of videoDocumentFields) {
          expect(
            parameters.getByText(field, { selector: 'code' })
          ).toBeVisible()
        }
      } else {
        await advanceToParameters(
          kuaizi || xiaoxiao,
          framesOnly,
          xiaoxiao && !unifiedXiaoxiao
        )
      }
      if (xiaoxiao) {
        const parameters = within(
          screen.getByTestId('selected-capability-parameters')
        )
        if (unifiedXiaoxiao) {
          expect(
            parameters.queryByRole('checkbox', { name: /^resolution:/ })
          ).not.toBeInTheDocument()
          await userEvent.type(
            parameters.getByRole('textbox', { name: /^Resolution/ }),
            '720p'
          )
        } else {
          expect(
            parameters.getByRole('checkbox', { name: /^resolution: 768p/ })
          ).toBeChecked()
          await userEvent.click(
            parameters.getByRole('combobox', { name: /^Resolution/ })
          )
          await userEvent.click(screen.getByRole('option', { name: '720p' }))
        }
      }
      if (monkeyapi && !monkeyapiUpscale) {
        const parameters = within(
          screen.getByTestId('selected-capability-parameters')
        )
        await userEvent.click(
          parameters.getByRole('combobox', { name: /quality$/i })
        )
        await userEvent.click(screen.getByRole('option', { name: 'high' }))
      }
      if (captureSave) {
        await userEvent.click(
          screen.getByRole('checkbox', {
            name: 'I checked this interface applies to this model',
          })
        )
      }
      if (kuaizi) {
        const shared = within(
          screen.getByTestId('selected-capability-parameters')
        )
        for (const choice of ['480P', '720P', '1080P']) {
          expect(
            shared.getByRole('checkbox', {
              name: new RegExp(`^resolution: ${choice}`),
            })
          ).toBeChecked()
        }
        await userEvent.click(
          shared.getByRole('checkbox', { name: /^resolution: 480P/ })
        )
        await userEvent.click(
          shared.getByRole('combobox', { name: /^Resolution/ })
        )
        await userEvent.click(screen.getByRole('option', { name: '720P' }))
      }
      await userEvent.click(
        screen.getByText('Advanced: document sources and original records')
      )
      expect(
        screen.getByRole('link', { name: 'Open API documentation' })
      ).toHaveAttribute('href', actual.docsURL)
      for (const document of actual.documents) {
        expect(
          screen.getByText(
            `${document.title} · ${document.method} ${document.path}`
          )
        ).toBeVisible()
      }
      await userEvent.click(
        screen.getByRole('button', { name: 'Next: model prices' })
      )
      if (
        !arkVideo &&
        (kuaizi || xiaoxiao || model.startsWith('doubao-seedance-'))
      ) {
        await userEvent.click(
          screen.getByRole('combobox', { name: `${model}: Billing method` })
        )
        await userEvent.click(
          screen.getByRole('option', {
            name: kuaizi || xiaoxiao ? 'Per second' : 'Per 1M tokens',
          })
        )
        await userEvent.type(
          screen.getByRole('spinbutton', {
            name: `${model}: Billing amount (USD)`,
          }),
          '2'
        )
      }
      await userEvent.click(
        screen.getByRole('button', { name: 'Next: check and save' })
      )
      expect(
        screen.getByRole('button', { name: 'Save and apply to this channel' })
      ).toBeInTheDocument()
      expect(mocks.save).not.toHaveBeenCalled()
      expect(mocks.tryCall).not.toHaveBeenCalled()
      expect(actual.models).toEqual({})
      if (captureSave) {
        await userEvent.click(
          screen.getByRole('button', { name: 'Save and apply to this channel' })
        )
        await waitFor(() => expect(mocks.save).toHaveBeenCalledTimes(1))
        const args = mocks.save.mock.calls[0]
        const document = structuredClone(args[1] as Configuration)
        // Only random group identities are normalized for a stable fixture.
        // Parameters, capabilities, defaults, bindings and API serialization
        // all come from the real populated dialog's Save action.
        const identities = Object.fromEntries(
          Object.keys(document.groups).map((key, index) => [
            key,
            `dialog-${index}`,
          ])
        )
        document.groups = Object.fromEntries(
          Object.entries(document.groups).map(([key, value]) => [
            identities[key],
            value,
          ])
        )
        for (const modes of Object.values(document.bindings)) {
          for (const binding of Object.values(modes)) {
            binding.groupId = identities[binding.groupId]
          }
        }
        const put = vi.spyOn(api, 'put').mockResolvedValue({
          data: { success: true, data: document },
        })
        try {
          const actualApi =
            await vi.importActual<typeof import('./api')>('./api')
          await actualApi.saveModelConfiguration(
            args[0],
            document,
            args[2],
            args[3],
            args[4]
          )
          const serialized = JSON.stringify(put.mock.calls[0][1])
          const payload = JSON.parse(serialized)
          let fixture = 'apipath_video'
          let update = process.env.UPDATE_APIPATH_UI_SAVE_FIXTURE
          if (model.startsWith('doubao-seedance-')) {
            fixture = model.endsWith('-corp')
              ? 'fenglang_corp'
              : 'fenglang_official'
            update = process.env.UPDATE_FENGLANG_UI_SAVE_FIXTURE
          }
          if (kuaizi) {
            fixture = model.endsWith('-prime')
              ? 'kuaizi_prime'
              : 'kuaizi_standard'
            update = process.env.UPDATE_KUAIZI_UI_SAVE_FIXTURE
          }
          if (xiaoxiao) {
            fixture = framesOnly ? 'xiaoxiao_video_frames' : 'xiaoxiao_video'
            if (unifiedXiaoxiao) fixture = 'xiaoxiao_unified_video'
            update = process.env.UPDATE_XIAOXIAO_UI_SAVE_FIXTURE
          }
          if (monkeyapi) {
            fixture = monkeyapiUpscale ? 'monkeyapi_upscale' : 'monkeyapi_image'
            update = process.env.UPDATE_MONKEYAPI_UI_SAVE_FIXTURE
          }
          if (jianwei) {
            fixture = 'jianwei_video'
            update = process.env.UPDATE_JIANWEI_UI_SAVE_FIXTURE
          }
          if (paisioArk) {
            fixture = 'paisio_ark'
            update = process.env.UPDATE_PAISIO_ARK_UI_SAVE_FIXTURE
          }
          if (newtoken) {
            fixture = 'newtoken_video'
            update = process.env.UPDATE_NEWTOKEN_UI_SAVE_FIXTURE
          }
          const target = path.resolve(
            '..',
            `controller/testdata/${fixture}_ui_save.json`
          )
          const sameXiaoxiaoContract =
            xiaoxiao &&
            model !== (unifiedXiaoxiao ? 'H3满血版' : 'h3-video') &&
            !framesOnly
          if (update === '1' && !sameXiaoxiaoContract) {
            writeFileSync(target, `${JSON.stringify(payload, null, 2)}\n`)
          }
          const expected = JSON.parse(readFileSync(target, 'utf8'))
          if (sameXiaoxiaoContract) {
            expected.addModels = [model]
            expected.configuration.bindings = {
              [model]:
                expected.configuration.bindings[
                  unifiedXiaoxiao ? 'H3满血版' : 'h3-video'
                ],
            }
          }
          expect(payload).toEqual(expected)
          expect(payload.addModels).toEqual([model])
          if (monkeyapi) {
            expect(Object.keys(document.bindings[model]).sort()).toEqual(
              monkeyapiUpscale ? ['text_image'] : ['edit_image', 'text_image']
            )
            for (const binding of Object.values(document.bindings[model])) {
              expect(binding.billing).toBeUndefined()
            }
          }
          if (framesOnly) {
            expect(Object.keys(document.bindings[model])).toEqual(['frames'])
            expect(document.bindings[model].frames.capabilities).toMatchObject({
              firstFrame: true,
              lastFrame: true,
              images: true,
              videos: true,
              audios: true,
            })
          }
        } finally {
          put.mockRestore()
        }
        if (xiaoxiao || monkeyapi || jianwei || arkVideo) {
          view.unmount()
          mocks.get.mockResolvedValueOnce({
            pluginVersion: versions[provider],
            configuration: { ...document, revision: 1 },
            catalog: actual,
            versions: [],
          })
          mount(paisioArk ? `video-pro-720p,${model}` : model, false)
          await userEvent.click(
            await screen.findByRole('tab', { name: 'Edit configured models' })
          )
          const existing = screen.getByRole('tabpanel', {
            name: 'Edit configured models',
          })
          await userEvent.click(
            within(existing).getByRole('checkbox', { name: model })
          )
          await userEvent.click(
            screen.getByRole('button', {
              name: 'Next: output type and functions',
            })
          )
          if (monkeyapi) {
            await userEvent.click(screen.getByRole('button', { name: 'Image' }))
          }
          let capabilities = [/^Text to image/]
          if (xiaoxiao || jianwei || arkVideo) {
            capabilities = [
              /^Use a reference image/,
              /^Use reference video/,
              /^Use reference audio/,
            ]
            if (arkVideo) {
              capabilities.push(
                /^First-frame reference/,
                /^Use first and last frames/
              )
            }
          } else if (!monkeyapiUpscale) {
            capabilities.push(/^Image to image/)
          }
          for (const name of capabilities) {
            expect(screen.getByRole('checkbox', { name })).toBeChecked()
          }
          if (jianwei || arkVideo) {
            await userEvent.click(
              screen.getByRole('button', {
                name: 'Next: documented parameters',
              })
            )
            const parameters = within(
              await screen.findByTestId('selected-capability-parameters')
            )
            for (const field of videoDocumentFields) {
              expect(
                parameters.getByText(field, { selector: 'code' })
              ).toBeVisible()
            }
          }
        }
      }
    }
  )
  it('loads interface fields for actual IDs immediately and keeps them available in individual settings', async () => {
    const entry = structuredClone(catalog.models.A)
    entry.id = 'interface:fixture'
    entry.title = 'Document request fields'
    entry.path = '/v1/videos'
    entry.parameters.prompt.required = true
    mocks.get.mockResolvedValueOnce({
      pluginVersion: '2.1.0',
      configuration: {
        format: 'channel-model-configuration/v1',
        provider: catalog.key,
        revision: 0,
        groups: {},
        bindings: {},
      },
      catalog: { ...catalog, models: {}, interfaces: { [entry.id]: entry } },
      versions: [],
    })
    mount()
    await userEvent.click(await screen.findByRole('checkbox', { name: 'new' }))
    await advanceToParameters()
    expect(
      screen.getByRole('combobox', { name: 'new: Documented interface' })
    ).toBeVisible()
    const fields = screen.getByTestId('selected-capability-parameters')
    expect(
      within(fields).getAllByRole('checkbox', {
        name: /^Include parameter: seconds/,
      }).length
    ).toBeGreaterThan(0)
    const row = screen.getByRole('row', { name: /new.*Individual settings/ })
    await userEvent.click(
      within(row).getByRole('button', { name: 'new: Individual settings' })
    )
    const dialog = await screen.findByRole('dialog', {
      name: 'Individual model settings',
    })
    expect(
      within(dialog).getByRole('combobox', {
        name: 'new: Documented interface',
      })
    ).toBeInTheDocument()
    expect(
      within(dialog).getByRole('checkbox', {
        name: /^Include parameter: seconds/,
      })
    ).toBeInTheDocument()
  })
  it('uses one classification with shared search and selection across tabs', async () => {
    mount(channel.models)
    await screen.findByRole('tab', { name: 'Newly discovered models (1)' })
    const addModels = screen.getByRole('tabpanel', { name: 'Add models' })
    expect(within(addModels).getAllByRole('tablist')).toHaveLength(1)
    expect(within(addModels).getAllByRole('tab')).toHaveLength(3)
    const search = screen.getByRole('textbox', { name: 'Search models...' })
    expect(
      screen.getAllByRole('textbox', { name: 'Search models...' })
    ).toHaveLength(1)
    await userEvent.click(screen.getByRole('checkbox', { name: 'new' }))
    await userEvent.click(screen.getByRole('tab', { name: 'Configured (3)' }))
    for (const name of ['A', 'B', 'C']) {
      expect(screen.getByRole('checkbox', { name })).toBeChecked()
    }
    await userEvent.click(screen.getByRole('checkbox', { name: 'A' }))
    await userEvent.type(search, 'new')
    expect(
      screen.queryByRole('checkbox', { name: 'B' })
    ).not.toBeInTheDocument()
    await userEvent.click(
      screen.getByRole('tab', { name: 'Newly discovered models (1)' })
    )
    expect(search).toHaveValue('new')
    expect(screen.getByRole('checkbox', { name: 'new' })).toBeChecked()
    await userEvent.click(screen.getByRole('tab', { name: 'Removed (1)' }))
    expect(
      screen.queryByRole('checkbox', { name: /Keep model: old/ })
    ).not.toBeInTheDocument()
    await userEvent.clear(search)
    expect(
      screen.getByRole('checkbox', { name: /Keep model: old/ })
    ).toBeChecked()
    await userEvent.click(screen.getByRole('tab', { name: 'Configured (3)' }))
    expect(screen.getByRole('checkbox', { name: 'A' })).not.toBeChecked()
    expect(mocks.save).not.toHaveBeenCalled()
  })
  it('shows only selected newly discovered models on the right across all three tabs and search', async () => {
    mount(channel.models)
    await screen.findByRole('tab', { name: 'Newly discovered models (1)' })
    const scope = screen.getByRole('complementary', {
      name: 'Actual affected models',
    })
    expect(
      within(scope).queryByRole('button', { name: 'new: Individual settings' })
    ).not.toBeInTheDocument()
    expect(
      within(scope).queryByRole('button', { name: 'old: Individual settings' })
    ).not.toBeInTheDocument()
    for (const name of ['A', 'B', 'C']) {
      expect(
        within(scope).queryByRole('button', {
          name: `${name}: Individual settings`,
        })
      ).not.toBeInTheDocument()
    }
    await userEvent.click(screen.getByRole('checkbox', { name: 'new' }))
    expect(
      within(scope).getByRole('button', { name: 'new: Individual settings' })
    ).toBeInTheDocument()
    await userEvent.click(screen.getByRole('tab', { name: 'Configured (3)' }))
    await userEvent.click(screen.getByRole('checkbox', { name: 'A' }))
    expect(
      within(scope).queryByRole('button', { name: 'A: Individual settings' })
    ).not.toBeInTheDocument()
    await userEvent.type(
      screen.getByRole('textbox', { name: 'Search models...' }),
      'B'
    )
    expect(
      within(scope).getByRole('button', { name: 'new: Individual settings' })
    ).toBeInTheDocument()
    expect(
      within(scope).queryByRole('button', { name: 'C: Individual settings' })
    ).not.toBeInTheDocument()
    expect(within(scope).getByRole('heading')).toHaveTextContent('Selected · 1')
    expect(
      within(scope).getByText('new', { selector: 'p' })
    ).toBeInTheDocument()
    await userEvent.clear(
      screen.getByRole('textbox', { name: 'Search models...' })
    )
    await userEvent.click(screen.getByRole('tab', { name: 'Removed (1)' }))
    expect(
      screen.getByRole('checkbox', { name: /Keep model: old/ })
    ).toBeChecked()
    expect(
      within(scope).queryByRole('button', { name: 'old: Individual settings' })
    ).not.toBeInTheDocument()
    expect(mocks.save).not.toHaveBeenCalled()
  })
  it('clears the right-hand models when new selections are empty even while configured models remain selected', async () => {
    mount(channel.models)
    const added = await screen.findByRole('checkbox', { name: 'new' })
    await userEvent.click(added)
    await userEvent.click(added)
    await userEvent.click(
      await screen.findByRole('tab', { name: 'Configured (3)' })
    )
    for (const name of ['A', 'B', 'C']) {
      expect(screen.getByRole('checkbox', { name })).toBeChecked()
    }
    const scope = screen.getByRole('complementary', {
      name: 'Actual affected models',
    })
    expect(within(scope).queryAllByRole('button')).toHaveLength(0)
    expect(within(scope).getByRole('heading')).toHaveTextContent('Selected · 0')
  })
  it('removes edited but deselected models from every right-hand summary and action', async () => {
    mount('old')
    await userEvent.click(
      await screen.findByRole('button', { name: 'A: Individual settings' })
    )
    const modal = screen.getByRole('dialog', {
      name: 'Individual model settings',
    })
    await userEvent.type(
      within(modal).getByRole('textbox', { name: /Prompt/ }),
      'pending A edit'
    )
    await userEvent.click(
      within(modal).getByRole('button', { name: 'Apply individual settings' })
    )
    await userEvent.click(
      screen.getByRole('tab', { name: 'Newly discovered models (4)' })
    )
    await userEvent.click(screen.getByRole('checkbox', { name: 'A' }))
    const scope = screen.getByRole('complementary', {
      name: 'Actual affected models',
    })
    expect(
      within(scope).queryByText('A', { exact: true })
    ).not.toBeInTheDocument()
    expect(within(scope).getByText('B, C', { exact: true })).toBeInTheDocument()
    expect(within(scope).getByRole('heading')).toHaveTextContent('Selected · 2')
    expect(
      within(scope).queryByRole('button', { name: 'A: Individual settings' })
    ).not.toBeInTheDocument()
    for (const name of ['B', 'C']) {
      await userEvent.click(screen.getByRole('checkbox', { name }))
    }
    expect(within(scope).getByRole('heading')).toHaveTextContent('Selected · 0')
    expect(within(scope).getByText('No models selected')).toBeInTheDocument()
    expect(within(scope).queryAllByRole('button')).toHaveLength(0)
    expect(
      within(scope).queryByText('A', { exact: true })
    ).not.toBeInTheDocument()
    expect(mocks.save).not.toHaveBeenCalled()
  })
  it('uses only this batch of new selections through functions, parameters, prices, review and saving', async () => {
    baseline.bindings.old = structuredClone(baseline.bindings.C)
    const previous = structuredClone(baseline)
    mount('C,old')
    await userEvent.click(
      await screen.findByRole('tab', { name: 'Removed (1)' })
    )
    await userEvent.click(
      screen.getByRole('checkbox', { name: /Keep model: old/ })
    )
    await advanceToParameters()
    expect(
      screen.getByRole('heading', {
        name: 'Shared settings for selected models · 2',
      })
    ).toBeVisible()
    const parameters = screen.getByTestId('selected-capability-parameters')
    expect(
      within(parameters).queryByText('C', { exact: true })
    ).not.toBeInTheDocument()
    expect(
      within(parameters).queryByText('old', { exact: true })
    ).not.toBeInTheDocument()
    await userEvent.click(
      screen.getByRole('button', { name: 'Next: model prices' })
    )
    await userEvent.click(
      screen.getByText('Advanced: provider cost evidence, units and formulas')
    )
    expect(
      screen.getByRole('spinbutton', { name: 'A: Provider unit cost' })
    ).toBeVisible()
    expect(
      screen.getByRole('spinbutton', { name: 'B: Provider unit cost' })
    ).toBeVisible()
    expect(
      screen.queryByRole('spinbutton', { name: 'C: Provider unit cost' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('spinbutton', { name: 'old: Provider unit cost' })
    ).not.toBeInTheDocument()
    fireEvent.change(
      screen.getByRole('spinbutton', { name: 'A: Provider unit cost' }),
      {
        target: { value: '1.25' },
      }
    )
    await userEvent.click(
      screen.getByRole('button', { name: 'Next: check and save' })
    )
    const review = screen.getByTestId('model-save-review')
    expect(
      within(review).queryByText('C', { exact: true })
    ).not.toBeInTheDocument()
    expect(
      within(review).queryByText('old', { exact: true })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('checkbox', {
        name: 'I reviewed the changes and will save only this channel configuration',
      })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('checkbox', {
        name: 'Also add enabled bound models to this channel routing; keep every existing model',
      })
    ).not.toBeInTheDocument()
    await userEvent.click(
      screen.getByRole('button', { name: 'Save and apply to this channel' })
    )
    await waitFor(() => expect(mocks.save).toHaveBeenCalledTimes(1))
    expect(mocks.save.mock.calls[0][2]).toEqual(['A', 'B'])
    expect(mocks.save.mock.calls[0][3]).toEqual(['old'])
    const saved = mocks.save.mock.calls[0][1] as Configuration
    expect(saved.bindings.C).toEqual(previous.bindings.C)
    expect(saved.bindings.old).toEqual(previous.bindings.old)
    expect(saved.groups.original).toEqual(previous.groups.original)
    expect(saved.bindings.A.text_video.groupId).not.toBe('original')
    expect(saved.bindings.B.text_video.groupId).toBe(
      saved.bindings.A.text_video.groupId
    )
  })
  it('tests only the saved current batch with its enabled modes and preserves JSON per target', async () => {
    baseline.bindings.old = structuredClone(baseline.bindings.C)
    for (const mode of Object.values(baseline.groups.original.modes)) {
      mode.enabled = true
    }
    for (const binding of Object.values(baseline.bindings.A)) {
      binding.enabled = true
    }
    for (const [key, binding] of Object.entries(baseline.bindings.B)) {
      binding.enabled = key === 'video_ref'
    }
    mocks.save.mockImplementation(async (_id, doc: Configuration) => {
      const saved = { ...doc, revision: 2 }
      mocks.get.mockResolvedValue({
        pluginVersion: '2.0.1',
        configuration: saved,
        catalog,
        versions: [],
        channelModels: 'A,B,C,old',
      })
      return saved
    })
    mount('C,old', false)
    await advanceToParameters()
    await userEvent.click(
      screen.getByRole('button', { name: 'Next: model prices' })
    )
    await userEvent.click(
      screen.getByRole('button', { name: 'Next: check and save' })
    )
    await userEvent.click(screen.getByText('Real generation test'))
    const panel = screen.getByText('Real generation test').closest('details')
    if (!panel) throw new Error('Real test panel is missing')
    const run = within(panel).getByRole('button', {
      name: 'Run one real call',
    })
    expect(run).toBeDisabled()
    await userEvent.click(
      screen.getByRole('button', { name: 'Save and apply to this channel' })
    )
    await waitFor(() => expect(mocks.save).toHaveBeenCalledTimes(1))
    const modelSelect = within(panel).getByRole('combobox', {
      name: 'Saved model for this test',
    })
    await userEvent.click(modelSelect)
    expect(screen.getByRole('option', { name: 'A' })).toBeVisible()
    expect(screen.getByRole('option', { name: 'B' })).toBeVisible()
    expect(screen.queryByRole('option', { name: 'C' })).not.toBeInTheDocument()
    expect(
      screen.queryByRole('option', { name: 'old' })
    ).not.toBeInTheDocument()
    await userEvent.click(screen.getByRole('option', { name: 'A' }))
    const modeSelect = within(panel).getByRole('combobox', {
      name: 'Enabled mode for this test',
    })
    await userEvent.click(modeSelect)
    await userEvent.click(
      screen.getByRole('option', { name: 'Use a reference image' })
    )
    const json = within(panel).getByRole('textbox', {
      name: 'Real call input JSON',
    }) as HTMLTextAreaElement
    expect(JSON.parse(json.value)).toHaveProperty('images')
    fireEvent.change(json, {
      target: {
        value: JSON.stringify({
          model: 'A',
          prompt: 'A image draft',
          images: ['https://media.example/image.png'],
        }),
      },
    })
    await userEvent.click(modeSelect)
    await userEvent.click(screen.getByRole('option', { name: 'Text to video' }))
    expect(JSON.parse(json.value)).not.toHaveProperty('images')
    await userEvent.click(modeSelect)
    await userEvent.click(
      screen.getByRole('option', { name: 'Use a reference image' })
    )
    expect(JSON.parse(json.value).prompt).toBe('A image draft')
    await userEvent.click(modelSelect)
    await userEvent.click(screen.getByRole('option', { name: 'B' }))
    expect(JSON.parse(json.value).model).toBe('B')
    expect(modeSelect).toHaveTextContent('Use reference video')
    await userEvent.click(modeSelect)
    expect(
      screen.queryByRole('option', { name: 'Text to video' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('option', { name: 'Use a reference image' })
    ).not.toBeInTheDocument()
    await userEvent.click(
      screen.getByRole('option', { name: 'Use reference video' })
    )
    fireEvent.change(json, {
      target: {
        value: JSON.stringify({
          model: 'B',
          prompt: 'B video',
          videos: ['https://media.example/video.mp4'],
        }),
      },
    })
    fireEvent.change(within(panel).getByRole('spinbutton'), {
      target: { value: '2' },
    })
    await userEvent.click(
      within(panel).getByRole('checkbox', {
        name: 'I accept that the provider account cost may be unknown',
      })
    )
    const charge = within(panel).getByRole('checkbox', {
      name: 'Charge my wallet for one real call on this channel',
    })
    await userEvent.click(charge)
    expect(run).toBeEnabled()
    fireEvent.change(json, {
      target: {
        value: JSON.stringify({
          model: 'B',
          prompt: 'B updated',
          videos: ['https://media.example/video.mp4'],
        }),
      },
    })
    await waitFor(() => expect(charge).not.toBeChecked())
    expect(run).toBeDisabled()
    expect(mocks.tryCall).not.toHaveBeenCalled()
    await userEvent.click(charge)
    await userEvent.click(run)
    await waitFor(() => expect(mocks.tryCall).toHaveBeenCalledTimes(1))
    expect(mocks.tryCall).toHaveBeenCalledWith(
      9001,
      2,
      'B',
      'video_ref',
      expect.objectContaining({
        prompt: 'B updated',
        videos: ['https://media.example/video.mp4'],
      }),
      2,
      true
    )
    await userEvent.click(modelSelect)
    await userEvent.click(screen.getByRole('option', { name: 'A' }))
    expect(charge).not.toBeChecked()
    expect(mocks.tryCall).toHaveBeenCalledTimes(1)
    expect(mocks.check).not.toHaveBeenCalled()
  })
  it('does not start a new-model batch when only configured or missing models are selected', async () => {
    baseline.bindings.old = structuredClone(baseline.bindings.A)
    mount(channel.models)
    await userEvent.click(
      await screen.findByRole('button', {
        name: 'Next: output type and functions',
      })
    )
    expect(
      screen.getByText('Select models to configure together')
    ).toBeVisible()
    expect(
      screen.queryByText('Choose output type, then supported functions')
    ).not.toBeInTheDocument()
    expect(mocks.save).not.toHaveBeenCalled()
  })
  it('reviews and saves explicit removals without starting a new-model parameter batch', async () => {
    baseline.bindings.old = structuredClone(baseline.bindings.A)
    const previous = structuredClone(baseline)
    mount(channel.models)
    await userEvent.click(
      await screen.findByRole('tab', { name: 'Removed (1)' })
    )
    await userEvent.click(
      screen.getByRole('checkbox', { name: /Keep model: old/ })
    )
    await userEvent.click(
      screen.getByRole('button', { name: 'Next: check and save' })
    )
    expect(
      screen.getByRole('heading', { name: 'Review changes before saving' })
    ).toBeVisible()
    expect(
      screen.getByText('Models removed from this channel after saving')
    ).toBeVisible()
    expect(
      screen.queryByText('Parameters for this function')
    ).not.toBeInTheDocument()
    await userEvent.click(
      screen.getByRole('button', { name: 'Save and apply to this channel' })
    )
    await waitFor(() => expect(mocks.save).toHaveBeenCalledTimes(1))
    expect(mocks.save.mock.calls[0][1]).toEqual(previous)
    expect(mocks.save.mock.calls[0][2]).toEqual([])
    expect(mocks.save.mock.calls[0][3]).toEqual(['old'])
  })
  it('allows a selected new model to choose a document preset in individual settings before it has any bindings', async () => {
    mount()
    await userEvent.click(await screen.findByRole('checkbox', { name: 'new' }))
    await userEvent.click(
      screen.getByRole('button', { name: 'new: Individual settings' })
    )
    const modal = screen.getByRole('dialog', {
      name: 'Individual model settings',
    })
    await userEvent.click(
      within(modal).getByRole('combobox', {
        name: 'new: Documented interface',
      })
    )
    await userEvent.click(await screen.findByRole('option', { name: 'A' }))
    expect(within(modal).getByRole('textbox', { name: /Prompt/ })).toBeVisible()
    expect(
      within(modal).getByRole('combobox', { name: /^Resolution/ })
    ).toBeVisible()
    await userEvent.click(within(modal).getByRole('button', { name: 'Cancel' }))
    await userEvent.click(
      screen.getByRole('button', { name: 'new: Individual settings' })
    )
    expect(
      screen.getByRole('dialog', { name: 'Individual model settings' })
    ).not.toHaveTextContent('Document default')
    expect(mocks.save).not.toHaveBeenCalled()
  })
  it('loads visible document presets into empty public and individual parameter forms without auto-confirming unknown models', async () => {
    baseline.groups = {
      pending: {
        name: 'pending',
        modes: {
          text_video: {
            enabled: true,
            input: {},
            parameters: {},
            mapping: {},
            cost: { amount: null, confirmed: false },
          },
        },
      },
    }
    baseline.bindings = {
      new: { text_video: { groupId: 'pending' } },
      'new-two': { text_video: { groupId: 'pending' } },
    }
    mount()
    await advanceToParameters()
    await userEvent.click(
      screen.getByRole('combobox', { name: 'Document parameter preset' })
    )
    await userEvent.click(await screen.findByRole('option', { name: 'A' }))
    const publicParameters = screen.getByTestId(
      'selected-capability-parameters'
    )
    const prompt = within(publicParameters).getByRole('textbox', {
      name: /Prompt/,
    })
    await userEvent.type(prompt, 'current public value')
    expect(
      within(publicParameters).getByRole('combobox', { name: 'Resolution' })
    ).toBeVisible()
    expect(
      screen.getAllByText(
        'Document rules loaded; real availability is not verified'
      )
    ).toHaveLength(1)
    await userEvent.click(
      screen.getByRole('button', { name: 'new: Individual settings' })
    )
    const modal = screen.getByRole('dialog', {
      name: 'Individual model settings',
    })
    expect(within(modal).getByRole('textbox', { name: /Prompt/ })).toHaveValue(
      'current public value'
    )
    expect(
      within(modal).getByRole('combobox', { name: /^Resolution/ })
    ).toBeVisible()
    expect(
      within(modal).getByRole('checkbox', {
        name: /I checked this interface applies/,
      })
    ).not.toBeChecked()
    expect(
      within(modal).getByRole('button', { name: 'Restore document rules' })
    ).toBeVisible()
    await userEvent.click(within(modal).getByRole('button', { name: 'Cancel' }))
    expect(mocks.save).not.toHaveBeenCalled()
  })
  it('shows the actual absent difference, defaults to keeping it, and previews explicit removal', async () => {
    mount()
    await userEvent.click(
      await screen.findByRole('tab', { name: 'Removed (1)' })
    )
    const keep = await screen.findByRole('checkbox', {
      name: /Keep model: old|^old$/,
    })
    expect(keep).toBeChecked()
    await userEvent.click(keep)
    expect(
      screen.getByText(/Will be removed only after saving/)
    ).toHaveTextContent('old')
    expect(mocks.save).not.toHaveBeenCalled()
  })
  it('bulk keeps or removes only visible missing models and preserves hidden choices', async () => {
    mocks.get.mockResolvedValue({
      pluginVersion: '2.0.1',
      configuration: baseline,
      catalog,
      versions: [],
      channelModels: 'A,B,C,old,other',
    })
    mount()
    await userEvent.click(
      await screen.findByRole('tab', { name: 'Removed (2)' })
    )
    const all = screen.getByRole('checkbox', {
      name: 'Select all (filtered) · Keep model',
    })
    const old = screen.getByRole('checkbox', { name: /Keep model: old/ })
    expect(all).toBeChecked()
    await userEvent.click(old)
    expect(all).toBePartiallyChecked()
    await userEvent.click(all)
    expect(old).toBeChecked()
    await userEvent.click(all)
    expect(old).not.toBeChecked()
    const search = screen.getByRole('textbox', { name: 'Search models...' })
    await userEvent.type(search, 'old')
    await userEvent.click(
      screen.getByRole('checkbox', {
        name: 'Select all (filtered) · Keep model',
      })
    )
    expect(
      screen.getByRole('checkbox', { name: /Keep model: old/ })
    ).toBeChecked()
    await userEvent.clear(search)
    expect(
      screen.getByRole('checkbox', { name: /Keep model: other/ })
    ).not.toBeChecked()
    expect(
      screen.getByRole('checkbox', {
        name: 'Select all (filtered) · Keep model',
      })
    ).toBePartiallyChecked()
    expect(mocks.save).not.toHaveBeenCalled()
  })
  it('allows pending capabilities, offers their interface editor and lists gaps at review with unique material columns', async () => {
    const pendingCatalog = {
      ...catalog,
      models: Object.fromEntries(
        Object.entries(catalog.models).map(([name, model]) => [
          name,
          {
            ...model,
            modes: { text_video: { required: [] } },
          },
        ])
      ),
    }
    mocks.get.mockResolvedValue({
      pluginVersion: '2.0.1',
      configuration: baseline,
      catalog: pendingCatalog,
      versions: [],
    })
    mount()
    await userEvent.click(
      await screen.findByRole('button', {
        name: 'Next: output type and functions',
      })
    )
    const reference = screen.getByRole('checkbox', {
      name: /^Use reference video/,
    })
    expect(reference).not.toHaveAttribute('aria-disabled', 'true')
    await userEvent.click(reference)
    expect(reference).toBeChecked()
    const headers = screen.getAllByRole('columnheader')
    for (const name of [
      'Use a reference image',
      'Use reference video',
      'Use reference audio',
    ]) {
      expect(
        headers.filter((header) => header.textContent === name)
      ).toHaveLength(1)
    }
    for (const name of [
      'Reference images',
      'Reference videos',
      'Reference audio',
    ]) {
      expect(
        headers.filter((header) => header.textContent === name)
      ).toHaveLength(0)
    }
    await userEvent.click(
      screen.getByRole('button', { name: 'Next: documented parameters' })
    )
    // Text-to-video remains the first active function; select the pending mode.
    await userEvent.click(
      screen.getByRole('combobox', { name: 'Input capability' })
    )
    await userEvent.click(
      await screen.findByRole('option', { name: 'Use reference video' })
    )
    await userEvent.click(
      screen.getByText('Choose a documented interface for unconfirmed models')
    )
    expect(
      screen.getByRole('combobox', { name: 'A: Documented interface' })
    ).toBeVisible()
    await userEvent.click(
      screen.getByRole('button', { name: 'Next: model prices' })
    )
    await userEvent.click(
      screen.getByRole('button', { name: 'Next: check and save' })
    )
    const gaps = screen
      .getAllByRole('alert')
      .find((alert) => alert.textContent?.includes('Interface settings needed'))
    expect(gaps).toBeDefined()
    expect(gaps).toHaveTextContent(
      'A · Use reference video: Choose a documented interface'
    )
    expect(mocks.save).not.toHaveBeenCalled()
  })
  it('does not skip two stages on a rapid double click and allows changing output type without clearing the draft', async () => {
    mount()
    const next = await screen.findByRole('button', {
      name: 'Next: output type and functions',
    })
    await userEvent.dblClick(next)
    expect(
      screen.getByText('Choose output type, then supported functions')
    ).toBeVisible()
    await userEvent.click(screen.getByRole('button', { name: 'Image' }))
    expect(
      screen.getByRole('checkbox', { name: /^Image to image/ })
    ).toHaveAttribute('aria-disabled', 'true')
    await userEvent.click(screen.getByRole('button', { name: 'Video' }))
    expect(
      screen.getByRole('checkbox', { name: /^Text to video/ })
    ).toBeChecked()
  })
  it('retains invalid JSON, prevents Back, and uses exactly the applied draft for preview', async () => {
    mount()
    await advanceToParameters()
    await userEvent.click(
      screen.getByText('Advanced: complete parameters, JSON and file import')
    )
    const json = screen.getByRole('textbox', {
      name: 'Shared request parameter JSON',
    })
    fireEvent.change(json, { target: { value: '{bad' } })
    await userEvent.click(screen.getByRole('button', { name: 'Back' }))
    expect(screen.getByText('Parameters for this function')).toBeVisible()
    expect(json).toHaveValue('{bad')
  })
  it('keeps per-model prices independent and preview prevents real generation', async () => {
    mount()
    await advanceToParameters()
    await userEvent.click(
      screen.getByRole('button', { name: 'Next: model prices' })
    )
    const a = screen.getByRole('spinbutton', { name: 'A: Provider unit cost' })
    fireEvent.change(a, { target: { value: '1.25' } })
    expect(
      screen.getByRole('spinbutton', { name: 'B: Provider unit cost' })
    ).toHaveValue(null)
    await userEvent.click(
      screen.getByRole('button', { name: 'Next: check and save' })
    )
    await userEvent.click(screen.getByText('Real generation test'))
    expect(
      screen.getByRole('button', { name: 'Run one real call' })
    ).toBeDisabled()
  })
  it('uses one model price across optional inputs without a per-mode price selector', async () => {
    for (const mode of Object.values(baseline.groups.original.modes)) {
      mode.enabled = true
    }
    for (const bindings of Object.values(baseline.bindings)) {
      for (const binding of Object.values(bindings)) binding.enabled = true
    }
    mount()
    await advanceToParameters()
    await userEvent.click(
      screen.getByRole('button', { name: 'Next: model prices' })
    )
    expect(
      screen.queryByRole('combobox', { name: 'Selling price scope' })
    ).not.toBeInTheDocument()
    await userEvent.click(
      screen.getByRole('combobox', { name: 'A: Billing method' })
    )
    await userEvent.click(
      await screen.findByRole('option', { name: 'Per request' })
    )
    fireEvent.change(
      screen.getByRole('spinbutton', { name: 'A: Billing amount (USD)' }),
      { target: { value: '2' } }
    )
    expect(
      screen.getByRole('spinbutton', { name: 'A: Billing amount (USD)' })
    ).toHaveValue(2)
    fireEvent.change(
      screen.getByRole('spinbutton', { name: 'A: Billing amount (USD)' }),
      { target: { value: '3' } }
    )
    await userEvent.click(
      screen.getByRole('button', { name: 'Next: check and save' })
    )
    await userEvent.click(
      screen.getByRole('button', { name: 'Save and apply to this channel' })
    )
    await waitFor(() => expect(mocks.save).toHaveBeenCalledTimes(1))
    const saved = mocks.save.mock.calls[0][1] as Configuration
    expect(saved.bindings.A.text_video.billing?.expression).toBe(
      '3 * u("request_count")'
    )
    expect(saved.bindings.A.image_video.billing?.expression).toBe(
      '3 * u("request_count")'
    )
    expect(saved.bindings.A.video_ref.billing?.expression).toBe(
      '3 * u("request_count")'
    )
    expect(saved.bindings.B.text_video.billing).toBeUndefined()
  })
  it('saves only the allowed video resolution rates and blocks an incomplete price', async () => {
    mount()
    await advanceToParameters()
    await userEvent.click(
      screen.getByRole('button', { name: 'Next: model prices' })
    )
    await userEvent.click(
      screen.getByRole('combobox', { name: 'A: Billing method' })
    )
    await userEvent.click(
      await screen.findByRole('option', { name: 'Per second' })
    )
    await userEvent.click(screen.getByLabelText('A: Price by video resolution'))
    expect(
      screen.queryByRole('spinbutton', { name: 'A: Billing amount (USD)' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('spinbutton', { name: 'A: 480p Billing amount (USD)' })
    ).not.toBeInTheDocument()
    fireEvent.change(
      screen.getByRole('spinbutton', { name: 'A: 720p Billing amount (USD)' }),
      { target: { value: '0.2' } }
    )
    await userEvent.click(
      screen.getByRole('button', { name: 'Next: check and save' })
    )
    expect(
      screen.getByRole('spinbutton', { name: 'A: 1080p Billing amount (USD)' })
    ).toBeVisible()
    fireEvent.change(
      screen.getByRole('spinbutton', { name: 'A: 1080p Billing amount (USD)' }),
      { target: { value: '0.3' } }
    )
    await userEvent.click(
      screen.getByRole('button', { name: 'Next: check and save' })
    )
    expect(screen.getByText(/720p: 0.2 USD · 1080p: 0.3 USD/)).toBeVisible()
    expect(
      screen.queryByText(/other or unspecified resolutions:/)
    ).not.toBeInTheDocument()
    await userEvent.click(
      screen.getByRole('button', { name: 'Save and apply to this channel' })
    )
    await waitFor(() => expect(mocks.save).toHaveBeenCalledTimes(1))
    const saved = mocks.save.mock.calls[0][1] as Configuration
    expect(saved.bindings.A.text_video.billing?.expression).not.toContain(
      '480p'
    )
    expect(saved.bindings.A.text_video.billing?.expression).toContain(
      'tier("720p", 0.2 * u("seconds"))'
    )
    expect(saved.bindings.A.text_video.billing?.expression).toMatch(/ : nil$/)
    expect(saved.bindings.B.text_video.billing).toBeUndefined()
  })
  it('sets customer units and amounts, blocks incomplete edits and keeps bulk exceptions', async () => {
    baseline.bindings.C.text_video.billing = {
      expression: 'u("seconds") > 5 ? 12 : 5',
      currency: 'USD',
      confirmed: true,
    }
    mount()
    await advanceToParameters()
    await userEvent.click(
      screen.getByRole('button', { name: 'Next: model prices' })
    )
    await userEvent.click(
      screen.getByRole('combobox', { name: 'A: Billing method' })
    )
    await userEvent.click(
      await screen.findByRole('option', { name: 'Per second' })
    )
    const amount = screen.getByRole('spinbutton', {
      name: 'A: Billing amount (USD)',
    })
    await userEvent.click(
      screen.getByRole('button', { name: 'Next: check and save' })
    )
    expect(
      screen.getByRole('heading', {
        name: 'Set customer billing method and unit price',
      })
    ).toBeVisible()
    fireEvent.change(amount, { target: { value: '0.2' } })
    await userEvent.click(
      screen.getByRole('combobox', { name: 'A: Billing method' })
    )
    await userEvent.click(
      await screen.findByRole('option', { name: 'Per request' })
    )
    await userEvent.click(
      screen.getByRole('combobox', { name: 'Default billing method' })
    )
    await userEvent.click(
      await screen.findByRole('option', { name: 'Per second' })
    )
    fireEvent.change(
      screen.getByRole('spinbutton', { name: 'Default billing amount (USD)' }),
      { target: { value: '0.5' } }
    )
    await userEvent.click(
      screen.getByRole('button', {
        name: 'Fill only models without individual pricing',
      })
    )
    expect(amount).toHaveValue(0.2)
    expect(
      screen.getByRole('spinbutton', { name: 'B: Billing amount (USD)' })
    ).toHaveValue(0.5)
    expect(screen.getByText('Advanced pricing preserved')).toBeVisible()
    await userEvent.click(
      screen.getByRole('button', { name: 'Next: check and save' })
    )
    expect(screen.getByText(/计费方法：按次；计费金额：0.2 USD/)).toBeVisible()
    await userEvent.click(
      screen.getByRole('button', { name: 'Save and apply to this channel' })
    )
    await waitFor(() => expect(mocks.save).toHaveBeenCalledTimes(1))
    const saved = mocks.save.mock.calls[0][1]
    expect(saved.bindings.A.text_video.billing.expression).toBe(
      '0.2 * u("request_count")'
    )
    expect(saved.bindings.B.text_video.billing.expression).toBe(
      '0.5 * u("seconds")'
    )
    expect(saved.bindings.C.text_video.billing.expression).toBe(
      'u("seconds") > 5 ? 12 : 5'
    )
    expect(saved.groups.original.modes.text_video.cost).toEqual(
      baseline.groups.original.modes.text_video.cost
    )
  })
  it('shows a recoverable load error and retries the same channel', async () => {
    mocks.get.mockRejectedValueOnce(new Error('fixture unavailable'))
    mount()
    await screen.findByText('fixture unavailable')
    await userEvent.click(screen.getByRole('button', { name: 'Retry' }))
    await screen.findByText('Select models to configure together')
    expect(
      screen.getByRole('button', { name: 'Next: output type and functions' })
    ).toBeEnabled()
  })

  it('does not publish when double clicking the last Next button', async () => {
    mount()
    await advanceToParameters()
    await userEvent.click(
      screen.getByRole('button', { name: 'Next: model prices' })
    )
    await userEvent.dblClick(
      screen.getByRole('button', { name: 'Next: check and save' })
    )
    expect(
      screen.getByRole('button', { name: 'Save and apply to this channel' })
    ).toBeEnabled()
    expect(mocks.save).not.toHaveBeenCalled()
  })

  async function openSaveReview() {
    mount()
    await advanceToParameters()
    await userEvent.click(
      screen.getByRole('button', { name: 'Next: model prices' })
    )
    await userEvent.click(
      screen.getByRole('button', { name: 'Next: check and save' })
    )
    return screen.getByRole('button', {
      name: 'Save and apply to this channel',
    })
  }

  it('accepts a rapid click after advancing to save and ignores repeats after success', async () => {
    const save = await openSaveReview()
    fireEvent.click(save, { detail: 2 })
    await waitFor(() => expect(mocks.save).toHaveBeenCalledTimes(1))
    await waitFor(() =>
      expect(save).toHaveTextContent('Save and apply to this channel')
    )
    expect(save).toBeDisabled()
    await userEvent.click(save)
    expect(mocks.save).toHaveBeenCalledTimes(1)

    await userEvent.click(screen.getByRole('button', { name: 'Back' }))
    await userEvent.click(screen.getByRole('button', { name: 'Back' }))
    await userEvent.click(
      screen.getAllByRole('checkbox', { name: /resolution: 1080p/ })[0]
    )
    await userEvent.click(
      screen.getByRole('button', { name: 'Next: model prices' })
    )
    await userEvent.click(
      screen.getByRole('button', { name: 'Next: check and save' })
    )
    await userEvent.click(
      screen.getByRole('button', { name: 'Save and apply to this channel' })
    )
    expect(mocks.save).toHaveBeenCalledTimes(2)
    expect(mocks.save.mock.calls[1][1].revision).toBe(2)
  })

  it('blocks concurrent saves and enables retry after a failed save', async () => {
    let rejectSave!: (reason: Error) => void
    mocks.save.mockImplementationOnce(
      () =>
        new Promise((_, reject) => {
          rejectSave = reject
        })
    )
    const save = await openSaveReview()
    fireEvent.click(save)
    expect(save).toBeDisabled()
    fireEvent.click(save)
    expect(mocks.save).toHaveBeenCalledTimes(1)
    rejectSave(new Error('save failed'))
    await waitFor(() => expect(save).toBeEnabled())
    await userEvent.click(save)
    await waitFor(() => expect(mocks.save).toHaveBeenCalledTimes(2))
  })

  it('uses the same allowed-value draft for input preview and save; repeated Save cannot publish twice', async () => {
    mount()
    await advanceToParameters()
    await userEvent.click(
      screen.getAllByRole('checkbox', { name: /resolution: 1080p/ })[0]
    )
    expect(
      screen.getAllByRole('checkbox', { name: /resolution: 720p/ })[0]
    ).toBeChecked()
    expect(
      screen.getAllByRole('checkbox', { name: /resolution: 1080p/ })[0]
    ).not.toBeChecked()
    await userEvent.click(
      screen.getByRole('button', { name: 'Check filled values' })
    )
    expect(mocks.check).toHaveBeenCalledTimes(1)
    const checked = mocks.check.mock.calls[0][1]
    const group = Object.values(checked.groups)[0] as {
      modes: Record<string, { parameters: Record<string, { enum: string[] }> }>
    }
    expect(group.modes.text_video.parameters.resolution.enum).toEqual(['720p'])
    await userEvent.click(
      screen.getByRole('button', { name: 'Next: model prices' })
    )
    await userEvent.click(
      screen.getByRole('button', { name: 'Next: check and save' })
    )
    await userEvent.dblClick(
      screen.getByRole('button', { name: 'Save and apply to this channel' })
    )
    expect(mocks.save).toHaveBeenCalledTimes(1)
    expect(mocks.save.mock.calls[0][1]).toEqual(checked)
    expect(mocks.save.mock.calls[0][3]).toEqual([])
  })
  it.each([0, 1])(
    'outside clicks retain the draft until close button %s is pressed',
    async (closeButton) => {
      const client = new QueryClient({
        defaultOptions: { queries: { retry: false } },
      })
      function Harness() {
        const [open, setOpen] = useState(true)
        return (
          <QueryClientProvider client={client}>
            <button type='button' onClick={() => setOpen(true)}>
              Reopen fixture
            </button>
            <ModelConfigurationDialog
              channel={channel}
              open={open}
              onOpenChange={setOpen}
              preview
            />
          </QueryClientProvider>
        )
      }
      render(<Harness />)
      await screen.findByText('Select models to configure together')
      await userEvent.type(
        screen.getByRole('textbox', { name: 'Search models...' }),
        'A'
      )
      const backdrop = document.querySelector(
        '[data-slot="dialog-overlay"]'
      ) as HTMLElement
      await userEvent.click(backdrop)
      expect(
        screen.getByRole('dialog', { name: 'Model and interface settings' })
      ).toBeVisible()
      expect(
        screen.getByRole('textbox', { name: 'Search models...' })
      ).toHaveValue('A')
      await userEvent.click(
        screen.getAllByRole('button', { name: /^Close$/ })[closeButton]
      )
      await waitFor(() =>
        expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
      )
      await userEvent.click(
        screen.getByRole('button', { name: 'Reopen fixture' })
      )
      await screen.findByText('Select models to configure together')
      expect(
        screen.getByRole('textbox', { name: 'Search models...' })
      ).toHaveValue('')
      expect(mocks.save).not.toHaveBeenCalled()
    }
  )
  it('saves reference-image-only support with text-to-video deselected', async () => {
    mount('B,C,old', false)
    await screen.findByText('Select models to configure together')
    await userEvent.click(
      screen.getByRole('button', { name: 'Next: output type and functions' })
    )
    const image = screen.getByRole('checkbox', {
      name: /^Use a reference image/,
    })
    const text = screen.getByRole('checkbox', { name: /^Text to video/ })
    await userEvent.click(image)
    expect(text).not.toHaveAttribute('aria-disabled', 'true')
    await userEvent.click(text)
    expect(text).not.toBeChecked()
    expect(image).toBeChecked()
    await userEvent.click(
      screen.getByRole('button', { name: 'Next: documented parameters' })
    )
    await userEvent.click(
      screen.getByRole('button', { name: 'Next: model prices' })
    )
    await userEvent.click(
      screen.getByRole('button', { name: 'Next: check and save' })
    )
    await userEvent.click(
      screen.getByRole('button', { name: 'Save and apply to this channel' })
    )
    await waitFor(() => expect(mocks.save).toHaveBeenCalledTimes(1))
    const saved = mocks.save.mock.calls[0][1] as Configuration
    expect(mocks.save.mock.calls[0][2]).toEqual(['A'])
    expect(saved.bindings.A.text_video.enabled).toBe(false)
    expect(saved.bindings.A.image_video.enabled).toBe(true)
    expect(saved.bindings.B).toEqual(baseline.bindings.B)
    expect(saved.bindings.C).toEqual(baseline.bindings.C)
  })
  it('allows cancelling text video while reference video remains selected', async () => {
    mount()
    await screen.findByRole('button', {
      name: 'Next: output type and functions',
    })
    await userEvent.click(
      screen.getByRole('button', { name: 'Next: output type and functions' })
    )
    await userEvent.click(
      screen.getByRole('checkbox', { name: /^Use reference video/ })
    )
    const text = screen.getByRole('checkbox', { name: /^Text to video/ })
    await waitFor(() =>
      expect(
        screen.getByRole('checkbox', { name: /^Use reference video/ })
      ).toBeChecked()
    )
    expect(text).toBeChecked()
    expect(text).not.toHaveAttribute('aria-disabled', 'true')
    await userEvent.click(text)
    expect(text).not.toBeChecked()
    expect(
      screen.getByRole('checkbox', { name: /^Use reference video/ })
    ).toBeChecked()
  })
  it('keeps optional vendor fields scoped to one model and requires confirmation after edits', async () => {
    const initial = createSharedGroup(baseline, catalog, ['A', 'B'], 'shared')
    for (const model of ['A', 'B']) {
      for (const binding of Object.values(initial.bindings[model])) {
        binding.protocol = { templateModel: 'interface:video', confirmed: true }
      }
    }
    let current = initial
    function Harness() {
      const [draft, setDraft] = useState(initial)
      return (
        <ModelFieldsEditor
          draft={draft}
          initialModel='A'
          models={['A', 'B']}
          onChange={(next) => {
            current = next
            setDraft(next)
          }}
        />
      )
    }
    render(<Harness />)
    await userEvent.click(screen.getByText(/Optional upstream JSON fields/))
    await userEvent.type(
      screen.getByLabelText('Upstream field name'),
      'camera_lock'
    )
    await userEvent.click(screen.getByRole('button', { name: 'Add field' }))
    expect(current.extraFields).toEqual({
      A: {
        templateModel: 'interface:video',
        confirmed: false,
        fields: { camera_lock: 'boolean' },
      },
    })
    await userEvent.click(
      screen.getByRole('checkbox', { name: /I confirmed these fields/ })
    )
    expect(current.extraFields?.A.confirmed).toBe(true)
    await userEvent.click(screen.getByRole('button', { name: 'Remove' }))
    expect(current.extraFields).toBeUndefined()
    expect(current.bindings).toEqual(initial.bindings)
  })
  it('allows every video capability checkbox to be selected alone and then cancelled', async () => {
    const initial = createSharedGroup(baseline, catalog, ['A'], 'single')
    for (const mode of Object.values(initial.groups.single.modes)) {
      mode.enabled = false
    }
    for (const binding of Object.values(initial.bindings.A)) {
      binding.enabled = false
    }
    function Harness() {
      const [draft, setDraft] = useState(initial)
      return (
        <FunctionChoice
          draft={draft}
          catalog={catalog}
          selected={['A']}
          groupId='single'
          kind='video'
          onKind={vi.fn()}
          onChange={setDraft}
        />
      )
    }
    render(<Harness />)
    const strict = screen.getByRole('checkbox', {
      name: /^Reject unknown fields/,
    })
    expect(strict).not.toBeChecked()
    await userEvent.click(strict)
    expect(strict).toBeChecked()
    const names = [
      'Text to video',
      'First-frame reference',
      'Use first and last frames',
      'Use a reference image',
      'Use reference video',
      'Use reference audio',
    ]
    for (const name of names) {
      const selected = screen.getByRole('checkbox', {
        name: new RegExp(`^${name}`),
      })
      await userEvent.click(selected)
      for (const candidate of names) {
        const checkbox = screen.getByRole('checkbox', {
          name: new RegExp(`^${candidate}`),
        })
        if (candidate === name) expect(checkbox).toBeChecked()
        else expect(checkbox).not.toBeChecked()
        expect(checkbox).not.toHaveAttribute('aria-disabled', 'true')
      }
      await userEvent.click(selected)
      expect(strict).toBeChecked()
      expect(selected).not.toBeChecked()
    }
  })
  it.each([false, true])(
    'keeps both frame options checked and cancels them independently (pair first: %s)',
    async (pairFirst) => {
      const frameCatalog = structuredClone(catalog)
      frameCatalog.models.A.modes.frames = { required: [] }
      frameCatalog.models.A.capabilities = {
        firstFrame: true,
        lastFrame: true,
        multipleReferences: true,
      }
      const initial = createSharedGroup(baseline, frameCatalog, ['A'], 'frame')
      function Harness() {
        const [draft, setDraft] = useState(initial)
        return (
          <FunctionChoice
            draft={draft}
            catalog={frameCatalog}
            selected={['A']}
            groupId='frame'
            kind='video'
            onKind={vi.fn()}
            onChange={setDraft}
          />
        )
      }
      render(<Harness />)
      const first = screen.getByRole('checkbox', {
        name: /^First-frame reference/,
      })
      const pair = screen.getByRole('checkbox', {
        name: /^Use first and last frames/,
      })
      const [a, b] = pairFirst ? [pair, first] : [first, pair]
      await userEvent.click(a)
      await userEvent.click(b)
      expect(first).toBeChecked()
      expect(pair).toBeChecked()
      const supportCells = within(
        screen.getByRole('row', { name: /^A / })
      ).getAllByRole('cell')
      expect(supportCells[2]).toHaveTextContent(/^Documented$/)
      expect(supportCells[3]).toHaveTextContent(/^Documented$/)
      await userEvent.click(a)
      expect(a).not.toBeChecked()
      expect(b).toBeChecked()
      await userEvent.click(b)
      expect(b).not.toBeChecked()
      // Documentation support is independent of the user's enabled choices.
      expect(supportCells[2]).toHaveTextContent(/^Documented$/)
      expect(supportCells[3]).toHaveTextContent(/^Documented$/)
    }
  )
  it.each([
    {
      firstFrame: true,
      lastFrame: false,
      first: 'Documented',
      pair: 'Not confirmed',
    },
    {
      firstFrame: false,
      lastFrame: false,
      first: 'Not confirmed',
      pair: 'Not confirmed',
    },
    {
      firstFrame: undefined,
      lastFrame: undefined,
      first: 'Documented',
      pair: 'Documented',
    },
  ])('shows the same frame support in the summary and table: %j', (support) => {
    const frameCatalog = structuredClone(catalog)
    frameCatalog.models.A.modes.frames = { required: [] }
    if (support.firstFrame !== undefined && support.lastFrame !== undefined) {
      frameCatalog.models.A.capabilities = {
        firstFrame: support.firstFrame,
        lastFrame: support.lastFrame,
        multipleReferences: true,
      }
    }
    const draft = createSharedGroup(baseline, frameCatalog, ['A'], 'frame')
    render(
      <FunctionChoice
        draft={draft}
        catalog={frameCatalog}
        selected={['A']}
        groupId='frame'
        kind='video'
        onKind={vi.fn()}
        onChange={vi.fn()}
      />
    )
    const cells = within(screen.getByRole('row', { name: /^A / })).getAllByRole(
      'cell'
    )
    expect(cells[2]).toHaveTextContent(support.first)
    expect(cells[3]).toHaveTextContent(support.pair)
    for (const [label, status] of [
      ['First-frame reference', support.first],
      ['Use first and last frames', support.pair],
    ]) {
      const checkbox = screen.getByRole('checkbox', {
        name: new RegExp(`^${label}`),
      })
      expect(checkbox.closest('label')).toHaveTextContent(
        status === 'Documented' ? '1 / 1' : '0 / 1'
      )
    }
  })
  it('opens individual settings in a separate dialog and cancels without changing the outer draft', async () => {
    mount('old')
    await advanceToParameters()
    await userEvent.click(
      screen.getByRole('button', { name: 'A: Individual settings' })
    )
    let modal = screen.getByRole('dialog', {
      name: 'Individual model settings',
    })
    const prompt = within(modal).getByRole('textbox', { name: /Prompt/ })
    await userEvent.type(prompt, 'cancelled prompt')
    await userEvent.click(within(modal).getByRole('button', { name: 'Cancel' }))
    await userEvent.click(
      screen.getByRole('button', { name: 'A: Individual settings' })
    )
    modal = screen.getByRole('dialog', { name: 'Individual model settings' })
    expect(within(modal).getByRole('textbox', { name: /Prompt/ })).toHaveValue(
      ''
    )
    await userEvent.type(
      within(modal).getByRole('textbox', { name: /Prompt/ }),
      'A only'
    )
    await userEvent.click(within(modal).getByRole('button', { name: 'JSON' }))
    const json = within(modal).getByRole('textbox', {
      name: 'Individual overrides JSON',
    })
    expect(JSON.parse((json as HTMLTextAreaElement).value).input).toEqual({
      prompt: 'A only',
    })
    fireEvent.change(json, { target: { value: '{' } })
    await userEvent.click(
      within(modal).getByRole('button', { name: 'Apply individual settings' })
    )
    expect(within(modal).getByRole('alert')).toBeInTheDocument()
    expect(mocks.save).not.toHaveBeenCalled()
    fireEvent.change(json, {
      target: {
        value: JSON.stringify({
          input: { prompt: 'A only' },
          parameters: {},
          mapping: {},
        }),
      },
    })
    await userEvent.click(
      within(modal).getByRole('button', { name: 'Parameter list' })
    )
    expect(within(modal).getByRole('textbox', { name: /Prompt/ })).toHaveValue(
      'A only'
    )
    await userEvent.click(
      within(modal).getByRole('button', { name: 'Apply individual settings' })
    )
    expect(
      screen.queryByRole('dialog', { name: 'Individual model settings' })
    ).not.toBeInTheDocument()
    expect(mocks.save).not.toHaveBeenCalled()
  })
  it('excludes explicitly removed models from affected names and individual settings, and restores kept models', async () => {
    baseline.bindings.old = structuredClone(baseline.bindings.A)
    mount(channel.models)
    await userEvent.click(
      await screen.findByRole('tab', { name: 'Removed (1)' })
    )
    const keep = screen.getByRole('checkbox', { name: /Keep model: old/ })
    const scope = screen.getByRole('complementary', {
      name: 'Actual affected models',
    })
    expect(
      within(scope).queryByRole('button', { name: 'old: Individual settings' })
    ).not.toBeInTheDocument()
    await userEvent.click(keep)
    expect(
      within(scope).queryByRole('button', { name: 'old: Individual settings' })
    ).not.toBeInTheDocument()
    expect(within(scope).getByRole('heading')).toHaveTextContent('Selected · 0')
    expect(within(scope).queryByText(/^old$/)).not.toBeInTheDocument()
    await userEvent.click(keep)
    expect(
      within(scope).queryByRole('button', { name: 'old: Individual settings' })
    ).not.toBeInTheDocument()
    expect(mocks.save).not.toHaveBeenCalled()
  })
  it('preserves both frame views and their fields through individual edits, save and reopen', async () => {
    const frameCatalog = structuredClone(catalog)
    const model = frameCatalog.models.A
    model.modes.frames = { required: [], initiallyEnabled: true }
    for (const field of ['start_image_url', 'end_image_url']) {
      model.parameters[field] = {
        type: 'string',
        'x-channel-parameter': { capabilities: ['frames'] },
      }
    }
    const doc = createSharedGroup(baseline, frameCatalog, ['A'], 'frame')
    const first = 'First-frame reference'
    const pair = 'Use first and last frames'
    async function choose(name: string, dialog?: HTMLElement) {
      const scope = dialog ? within(dialog) : screen
      await userEvent.click(
        scope.getByRole('combobox', { name: 'Input capability' })
      )
      await userEvent.click(await screen.findByRole('option', { name }))
    }
    function checkFields(container: HTMLElement, paired: boolean) {
      const fields = within(container)
      expect(
        fields.getByLabelText('Include parameter: start_image_url')
      ).toBeChecked()
      const tail = fields.queryByLabelText('Include parameter: end_image_url')
      if (paired) expect(tail).toBeChecked()
      else expect(tail).not.toBeInTheDocument()
    }
    async function open(configuration: Configuration) {
      mocks.get.mockResolvedValueOnce({
        pluginVersion: '2.1.0',
        configuration,
        catalog: frameCatalog,
        versions: [],
      })
      const view = mount('A')
      await userEvent.click(
        await screen.findByRole('tab', { name: 'Edit configured models' })
      )
      const tab = screen.getByRole('tabpanel', {
        name: 'Edit configured models',
      })
      await userEvent.click(within(tab).getByRole('checkbox', { name: 'A' }))
      await advanceToParameters()
      await choose(pair)
      checkFields(screen.getByTestId('shared-parameter-fields'), true)
      await choose(first)
      checkFields(screen.getByTestId('shared-parameter-fields'), false)
      await userEvent.click(
        screen.getByRole('button', { name: 'A: Individual settings' })
      )
      const dialog = screen.getByRole('dialog', {
        name: 'Individual model settings',
      })
      expect(
        within(dialog).getByRole('combobox', { name: 'Input capability' })
      ).toHaveTextContent(first)
      checkFields(dialog, false)
      await choose(pair, dialog)
      checkFields(dialog, true)
      await choose(first, dialog)
      checkFields(dialog, false)
      return { view, dialog }
    }
    const { view, dialog } = await open(doc)
    await userEvent.click(
      within(dialog).getByRole('checkbox', { name: /resolution: 1080p/ })
    )
    for (const name of [
      'Apply individual settings',
      'Next: model prices',
      'Next: check and save',
      'Save and apply to this channel',
    ]) {
      await userEvent.click(screen.getByRole('button', { name }))
    }
    expect(mocks.save).toHaveBeenCalledTimes(1)
    const saved = await mocks.save.mock.results[0].value
    expect(saved.bindings.A).not.toHaveProperty('first_frame')
    expect(saved.bindings.A.frames.capabilities).toMatchObject({
      firstFrameReference: true,
      lastFrame: true,
    })
    view.unmount()
    const reopened = await open(structuredClone(saved))
    expect(
      within(reopened.dialog).getByRole('checkbox', {
        name: /resolution: 1080p/,
      })
    ).not.toBeChecked()
  }, 30000)

  it('opens the current capability with newly applied shared parameters and keeps individual edits isolated', async () => {
    baseline.groups.original.modes.audio_ref.enabled = true
    mount('old')
    await advanceToParameters()
    await userEvent.click(
      screen.getByRole('combobox', { name: 'Input capability' })
    )
    await userEvent.click(
      await screen.findByRole('option', { name: 'Use reference audio' })
    )
    const sharedJSON = screen.getByRole('textbox', {
      name: 'Shared request parameter JSON',
    })
    fireEvent.change(sharedJSON, {
      target: {
        value: JSON.stringify({
          prompt: 'shared audio prompt',
          unified_extra: 'shared new parameter',
        }),
      },
    })
    await userEvent.click(
      screen.getByRole('button', { name: 'Check and apply JSON' })
    )
    await userEvent.click(
      screen.getByRole('button', { name: 'A: Individual settings' })
    )
    let modal = screen.getByRole('dialog', {
      name: 'Individual model settings',
    })
    expect(
      within(modal).getByRole('combobox', { name: 'Input capability' })
    ).toHaveTextContent('Use reference audio')
    expect(within(modal).getByRole('textbox', { name: /Prompt/ })).toHaveValue(
      'shared audio prompt'
    )
    expect(
      within(modal).getByRole('textbox', { name: /unified_extra/ })
    ).toHaveValue('shared new parameter')
    fireEvent.change(
      within(modal).getByRole('textbox', { name: /unified_extra/ }),
      { target: { value: 'A only' } }
    )
    await userEvent.click(
      within(modal).getByRole('button', { name: 'Apply individual settings' })
    )
    await userEvent.click(
      screen.getByRole('button', { name: 'B: Individual settings' })
    )
    modal = screen.getByRole('dialog', { name: 'Individual model settings' })
    expect(
      within(modal).getByRole('textbox', { name: /unified_extra/ })
    ).toHaveValue('shared new parameter')
    await userEvent.click(within(modal).getByRole('button', { name: 'Cancel' }))
    await userEvent.click(
      screen.getByRole('button', { name: 'A: Individual settings' })
    )
    modal = screen.getByRole('dialog', { name: 'Individual model settings' })
    expect(
      within(modal).getByRole('textbox', { name: /unified_extra/ })
    ).toHaveValue('A only')
    expect(within(modal).getByRole('textbox', { name: /Prompt/ })).toHaveValue(
      'shared audio prompt'
    )
    expect(mocks.save).not.toHaveBeenCalled()
  })
  it('rejects invalid test JSON and preserves each model sample when switching', async () => {
    mount('old')
    await advanceToParameters()
    const sample = screen.getByRole('textbox', { name: '测试请求 JSON' })
    expect(JSON.parse((sample as HTMLTextAreaElement).value).model).toBe('A')
    fireEvent.change(sample, { target: { value: '{' } })
    expect(
      screen.getByRole('button', { name: 'Check filled values' })
    ).toBeDisabled()
    expect(mocks.check).not.toHaveBeenCalled()
    await userEvent.click(screen.getByRole('button', { name: 'B' }))
    expect(
      JSON.parse(
        (
          screen.getByRole('textbox', {
            name: '测试请求 JSON',
          }) as HTMLTextAreaElement
        ).value
      ).model
    ).toBe('B')
    await userEvent.click(screen.getByRole('button', { name: 'A' }))
    expect(screen.getByRole('textbox', { name: '测试请求 JSON' })).toHaveValue(
      '{'
    )
  })
  it('shows editable per-model reference-video limits when the real two Seedance schemas differ, and switches them with capability', async () => {
    const actual = publicCatalog as unknown as Catalog
    const names = Object.values(actual.models)
      .filter((model) => model.kind === 'video' && model.modes.mixed_ref)
      .slice(0, 2)
      .map((model) => model.id)
    const doc = createSharedGroup(
      {
        format: 'channel-model-configuration/v1',
        provider: actual.key,
        revision: 1,
        groups: {},
        bindings: {},
      },
      actual,
      names,
      'real-schema'
    )
    expect(
      doc.groups['real-schema'].modes.video_ref.parameters?.videos
    ).toBeUndefined()
    mocks.get.mockResolvedValueOnce({
      pluginVersion: '2.0.1',
      configuration: doc,
      catalog: actual,
      versions: [],
    })
    mount()
    await screen.findByRole('button', {
      name: 'Next: output type and functions',
    })
    await userEvent.click(
      screen.getByRole('button', { name: 'Next: output type and functions' })
    )
    await userEvent.click(
      screen.getByRole('checkbox', { name: /^Use reference video/ })
    )
    await userEvent.click(
      screen.getByRole('button', { name: 'Next: documented parameters' })
    )
    const union = screen.getByTestId('selected-capability-parameters')
    expect(
      within(union).getAllByRole('spinbutton', { name: /Reference videos/ })
    ).toHaveLength(2)
    await userEvent.click(
      screen.getByRole('combobox', { name: 'Input capability' })
    )
    await userEvent.click(
      screen.getByRole('option', { name: 'Use reference video' })
    )
    const editor = screen.getByTestId('shared-parameter-fields')
    const limits = within(editor).getAllByRole('spinbutton', {
      name: /Reference videos/,
    })
    expect(
      limits.map((input) => Number((input as HTMLInputElement).value))
    ).toEqual([3, 10])
    fireEvent.change(limits[0], { target: { value: '2' } })
    expect(
      within(editor)
        .getAllByRole('spinbutton', { name: /Reference videos/ })
        .map((input) => Number((input as HTMLInputElement).value))
    ).toEqual([2, 10])
    await userEvent.click(
      screen.getByRole('combobox', { name: 'Input capability' })
    )
    await userEvent.click(screen.getByRole('option', { name: 'Text to video' }))
    expect(
      within(editor).queryByRole('spinbutton', { name: /Reference videos/ })
    ).not.toBeInTheDocument()
    await userEvent.click(
      screen.getByRole('combobox', { name: 'Input capability' })
    )
    await userEvent.click(
      screen.getByRole('option', { name: 'Use reference video' })
    )
    expect(
      within(editor)
        .getAllByRole('spinbutton', { name: /Reference videos/ })
        .map((input) => Number((input as HTMLInputElement).value))
    ).toEqual([2, 10])
    const advanced = screen
      .getByText('高级：原始配置与技术差异')
      .closest('details')
    expect(advanced).not.toHaveAttribute('open')
    expect(advanced?.querySelector('pre')).not.toBeVisible()
    expect(screen.getAllByText('参考视频').length).toBeGreaterThan(0)
  })
})
