import { createElement, isValidElement, type ReactElement, type ReactNode } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import { RuleSettingsEditor } from '../components/RuleSettingsEditor'
import type { BuiltinAttribute, JsonObject, RuleDocument } from '../types'
import { capabilitiesFromWire, scenarioPayload } from './api'
import { demoRule } from './mockData'
import { documentFromPortable, parseRuleLibraryImport } from './ruleLibrary'
import { portableRuleDocument } from './ruleDocumentIO'
import { documentFromDraft, mergeRuleDraft } from './scenarioDraft'
import { validateRuleDocument } from './validation'

const builtin: BuiltinAttribute = {
  name: 'createTime',
  type: 'int64',
  readOnly: true,
  source: 'ticket.createdAt',
  indexTypes: ['int64_range'],
}
const capabilities = capabilitiesFromWire({
  schemaVersions: ['match-rule/v1'],
  candidateScorers: ['constant', 'created_at', 'int64_field', 'int64_distance'],
  builtinAttributes: [builtin],
})

function ruleWithDistance(): RuleDocument {
  const rule = structuredClone(demoRule)
  rule.contract.attributes.push({ name: 'rating', type: 'int64' })
  rule.scoring = {
    type: 'int64_distance',
    params: {
      fields: [
        { field: 'playerLevel', weight: 1 },
        { field: 'rating', weight: 0.2 },
        { field: 'createTime', weight: 0.5 },
      ],
    },
  }
  return rule
}

type ElementProps = {
  children?: ReactNode
  label?: string
  options?: Array<{ value: string; label: string }>
  onChange?: (value: never) => void
  onClick?: () => void
  disabled?: boolean
}

function findElement(
  node: ReactNode,
  predicate: (element: ReactElement<ElementProps>) => boolean,
): ReactElement<ElementProps> | undefined {
  if (Array.isArray(node)) {
    for (const child of node) {
      const found = findElement(child, predicate)
      if (found) return found
    }
  } else if (isValidElement<ElementProps>(node)) {
    if (predicate(node)) return node
    return findElement(node.props.children, predicate)
  }
  return undefined
}

describe('加权整数距离评分', () => {
  it('validates the actual schema and attribute semantics', () => {
    const rule = ruleWithDistance()
    expect(validateRuleDocument(rule, capabilities)).toEqual({ valid: true, errors: [] })
    expect(
      validateRuleDocument(rule).errors.some(
        (issue) => issue.path === '/scoring/params/fields/2/field',
      ),
    ).toBe(true)

    const invalidConfigs: unknown[] = [
      { type: 'int64_distance', params: { fields: [] } },
      { type: 'int64_distance', params: { fields: [{ field: 'rating' }] } },
      { type: 'int64_distance', params: { fields: [{ field: 'rating', weight: 0 }] } },
      { type: 'int64_distance', params: { fields: [{ field: 'rating', weight: -1 }] } },
      { type: 'int64_distance', params: { fields: [{ field: 'rating', weight: Infinity }] } },
      { type: 'int64_distance', params: { fields: [{ field: 'rating', weight: NaN }] } },
      {
        type: 'int64_distance',
        params: { fields: [{ field: 'rating', weight: 1 }], direction: 'ascending' },
      },
      {
        type: 'int64_distance',
        params: { fields: [{ field: 'rating', weight: 1 }], missingScore: 0 },
      },
      {
        type: 'int64_distance',
        params: { fields: [{ field: 'rating', weight: 1, direction: 'ascending' }] },
      },
    ]
    for (const config of invalidConfigs) {
      rule.scoring = config as RuleDocument['scoring']
      expect(validateRuleDocument(rule, capabilities).valid, JSON.stringify(config)).toBe(false)
    }

    rule.scoring = {
      type: 'int64_distance',
      params: {
        fields: [
          { field: 'rating', weight: 1 },
          { field: 'rating', weight: 0.2 },
        ],
      },
    }
    expect(validateRuleDocument(rule, capabilities).errors).toContainEqual(
      expect.objectContaining({
        path: '/scoring/params/fields/1/field',
        message: '距离评分属性不能重复',
      }),
    )
    rule.scoring.params.fields[1].field = 'region'
    expect(validateRuleDocument(rule, capabilities).errors).toContainEqual(
      expect.objectContaining({
        path: '/scoring/params/fields/1/field',
        message: '必须选择已声明的 int64 属性',
      }),
    )
    rule.scoring.params.fields[1].field = 'unknown'
    expect(validateRuleDocument(rule, capabilities).valid).toBe(false)
  })

  it('adds unused fields, edits and removes rows, and keeps existing values through round trips', () => {
    const rule = ruleWithDistance()
    rule.scoring = { type: 'constant', params: { value: 0 } }
    const tree = () =>
      RuleSettingsEditor({
        document: rule,
        builtinAttributes: [builtin],
        onChange: (key, value) => {
          if (key === 'scoring') rule.scoring = value as RuleDocument['scoring']
        },
      })
    const labelled = (label: string) => findElement(tree(), (node) => node.props.label === label)!
    const add = () =>
      findElement(
        tree(),
        (node) => node.type === 'button' && node.props.children === '+ 添加距离属性',
      )!

    labelled('候选评分算法').props.onChange!('int64_distance' as never)
    expect(rule.scoring).toEqual({
      type: 'int64_distance',
      params: { fields: [{ field: 'playerLevel', weight: 1 }] },
    })
    add().props.onClick!()
    expect(rule.scoring).toEqual({
      type: 'int64_distance',
      params: {
        fields: [
          { field: 'playerLevel', weight: 1 },
          { field: 'rating', weight: 1 },
        ],
      },
    })
    expect(labelled('距离属性 1').props.options?.map((item) => item.value)).toEqual([
      'playerLevel',
      'createTime',
    ])
    expect(labelled('距离属性 2').props.options?.map((item) => item.value)).toEqual([
      'rating',
      'createTime',
    ])
    labelled('距离属性 2').props.onChange!('createTime' as never)
    labelled('距离权重 2').props.onChange!(0.2 as never)
    add().props.onClick!()
    expect(add().props.disabled).toBe(true)
    const expected = {
      type: 'int64_distance',
      params: {
        fields: [
          { field: 'playerLevel', weight: 1 },
          { field: 'createTime', weight: 0.2 },
          { field: 'rating', weight: 1 },
        ],
      },
    }
    expect(rule.scoring).toEqual(expected)
    expect(validateRuleDocument(rule, capabilities).valid).toBe(true)
    const html = renderToStaticMarkup(
      createElement(RuleSettingsEditor, {
        document: rule,
        builtinAttributes: [builtin],
        onChange: () => {},
      }),
    )
    expect(html).toContain('距离权重 2')
    expect(html).not.toContain('评分排序方向')
    expect(html).not.toContain('缺失属性的最终分数')

    const portable = portableRuleDocument(rule)
    expect(parseRuleLibraryImport(portable, capabilities).rules[0].scoring).toEqual(expected)
    expect(documentFromPortable(portable).scoring).toEqual(expected)
    const raw = scenarioPayload({ rawScenario: {} } as never, rule)
    const row = (raw.rules as JsonObject[])[0]
    expect(documentFromDraft(row).scoring).toEqual(expected)
    expect(
      ((mergeRuleDraft(raw, 0, rule).rules as JsonObject[])[0].rule as JsonObject).scoring,
    ).toEqual(expected)

    const remove = findElement(
      tree(),
      (node) =>
        node.type === 'button' &&
        (node.props as Record<string, unknown>)['aria-label'] === '删除距离属性 2',
    )!
    remove.props.onClick!()
    expect(rule.scoring).toEqual({
      type: 'int64_distance',
      params: {
        fields: [
          { field: 'playerLevel', weight: 1 },
          { field: 'rating', weight: 1 },
        ],
      },
    })
  })

  it('renders malformed imported distance settings without altering their raw values', () => {
    const rule = ruleWithDistance()
    rule.scoring = {
      type: 'int64_distance',
      params: { fields: [null, { field: 'rating', weight: 1 }] },
    } as unknown as RuleDocument['scoring']
    const raw = structuredClone(rule.scoring)
    expect(validateRuleDocument(rule, capabilities).valid).toBe(false)
    expect(() =>
      renderToStaticMarkup(
        createElement(RuleSettingsEditor, {
          document: rule,
          builtinAttributes: [builtin],
          onChange: () => {},
        }),
      ),
    ).not.toThrow()
    expect(rule.scoring).toEqual(raw)
    let edited: unknown
    const tree = RuleSettingsEditor({
      document: rule,
      builtinAttributes: [builtin],
      onChange: (key, value) => {
        if (key === 'scoring') edited = value
      },
    })
    findElement(tree, (node) => node.props.label === '距离属性 2')!.props.onChange!(
      'playerLevel' as never,
    )
    expect(edited).toEqual({
      type: 'int64_distance',
      params: { fields: [null, { field: 'playerLevel', weight: 1 }] },
    })
    rule.scoring = { type: 'int64_distance', params: null } as unknown as RuleDocument['scoring']
    expect(validateRuleDocument(rule, capabilities).valid).toBe(false)
    expect(() =>
      renderToStaticMarkup(
        createElement(RuleSettingsEditor, { document: rule, onChange: () => {} }),
      ),
    ).not.toThrow()
  })
})
