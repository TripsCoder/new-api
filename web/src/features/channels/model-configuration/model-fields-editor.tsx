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
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Field, FieldGroup, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'

import type { Configuration, ModelFields } from './types'

const types = ['boolean', 'integer', 'number', 'string']

export function ModelFieldsEditor(props: {
  draft: Configuration
  models: string[]
  initialModel: string
  onChange: (next: Configuration) => void
}) {
  const { t } = useTranslation()
  const id = useId()
  const [selected, setSelected] = useState('')
  const [name, setName] = useState('')
  const [type, setType] = useState('boolean')
  const { draft, models } = props
  const available = models.filter(
    (name) =>
      draft.extraFields?.[name] ||
      Object.entries(draft.bindings[name] ?? {}).some(([key, binding]) =>
        (
          binding.protocol ??
          draft.groups[binding.groupId]?.modes[key]?.protocol
        )?.templateModel.startsWith('interface:')
      )
  )
  const model =
    [selected, props.initialModel].find((name) => available.includes(name)) ??
    available[0]
  if (!model) return null
  const current = draft.extraFields?.[model]
  const templates = new Set(
    Object.entries(draft.bindings[model] ?? {}).flatMap(([key, binding]) => {
      const mode = draft.groups[binding.groupId]?.modes[key]
      const template = (binding.protocol ?? mode?.protocol)?.templateModel
      return template?.startsWith('interface:') ? [template] : []
    })
  )
  const templateModel = templates.size === 1 ? [...templates][0] : ''
  if (!templateModel && !current) return null
  const stale = !!current && current.templateModel !== templateModel
  const field = name.trim()
  const valid =
    /^[a-zA-Z][a-zA-Z0-9_]{0,63}$/.test(field) &&
    !Object.hasOwn(current?.fields ?? {}, field) &&
    !['prototype', 'constructor'].includes(field)
  function update(value?: ModelFields) {
    const extraFields = { ...draft.extraFields }
    if (value && Object.keys(value.fields).length) extraFields[model] = value
    else delete extraFields[model]
    props.onChange({
      ...draft,
      extraFields: Object.keys(extraFields).length ? extraFields : undefined,
    })
  }
  return (
    <details className='space-y-3 rounded-md border p-3'>
      <summary className='cursor-pointer text-sm font-medium'>
        {t('Optional upstream JSON fields')} · {model} (
        {Object.keys(current?.fields ?? {}).length})
      </summary>
      <p className='text-muted-foreground text-sm'>
        {t(
          'Only add fields missing from this plugin. Names must match the upstream JSON exactly. Billing and routing fields are reserved.'
        )}
      </p>
      {available.length > 1 && (
        <Select
          value={model}
          onValueChange={(v) => {
            setSelected(String(v))
            setName('')
          }}
        >
          <SelectTrigger aria-label={t('Model')}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectGroup>
              {available.map((m) => (
                <SelectItem key={m} value={m}>
                  {m}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>
      )}
      {current &&
        Object.entries(current.fields).map(([key, kind]) => (
          <div key={key} className='flex items-center gap-2 text-sm'>
            <code className='break-all'>{key}</code>
            <span className='text-muted-foreground'>{kind}</span>
            <Button
              size='sm'
              variant='ghost'
              type='button'
              className='ml-auto'
              onClick={() => {
                const fields = { ...current.fields }
                delete fields[key]
                update({ ...current, fields, confirmed: false })
              }}
            >
              {t('Remove')}
            </Button>
          </div>
        ))}
      {stale ? (
        <p role='alert'>
          {t(
            'The interface changed. Remove the old fields before adding new ones.'
          )}
        </p>
      ) : (
        <FieldGroup className='flex flex-wrap items-end gap-2 sm:flex-row'>
          <Field className='min-w-32 flex-1'>
            <FieldLabel htmlFor={id}>{t('Upstream field name')}</FieldLabel>
            <Input
              id={id}
              value={name}
              maxLength={64}
              placeholder='camera_lock'
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
          <Select value={type} onValueChange={(v) => setType(String(v))}>
            <SelectTrigger aria-label={t('Field type')}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                {types.map((k) => (
                  <SelectItem key={k} value={k}>
                    {k}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
          <Button
            type='button'
            variant='outline'
            disabled={
              !valid ||
              !templateModel ||
              Object.keys(current?.fields ?? {}).length >= 32
            }
            onClick={() => {
              update({
                templateModel,
                fields: { ...current?.fields, [field]: type },
                confirmed: false,
              })
              setName('')
            }}
          >
            {t('Add field')}
          </Button>
        </FieldGroup>
      )}
      {current && !stale && (
        <label className='flex items-center gap-2 text-sm'>
          <Checkbox
            checked={current.confirmed}
            onCheckedChange={(value) =>
              update({ ...current, confirmed: value === true })
            }
          />
          {t(
            'I confirmed these fields are optional and do not affect billing for this model.'
          )}
        </label>
      )}
    </details>
  )
}
