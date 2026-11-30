import { createElement, isValidElement, type ReactElement, type ReactNode } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import Ajv2020 from 'ajv/dist/2020'
import { describe, expect, it } from 'vitest'
import contractSchema from '../../../../api/schema/logical-node-contract/v3.schema.json'
import matchRuleSchema from '../../../../api/schema/match-rule/v1.schema.json'
import evaluationSchema from '../../../../api/schema/evaluation/v3.schema.json'
import expressionSchema from '../../../../api/schema/expression-scalar/v3.schema.json'
import prefilterSchema from '../../../../api/schema/prefilter/v3.schema.json'
import { RuleSettingsEditor } from '../components/RuleSettingsEditor'
import type { JsonObject, RuleDocument } from '../types'
import { capabilitiesFromWire, scenarioPayload } from './api'
import { demoRule } from './mockData'
import { importRuleDocument, portableRuleDocument } from './ruleDocumentIO'
import { documentFromPortable, newPortableRule, parseRuleLibraryImport } from './ruleLibrary'
import { documentFromDraft, mergeRuleDraft } from './scenarioDraft'
import { validateRuleDocument } from './validation'

type ElementProps = {
  children?: ReactNode
  label?: string
  min?: number
  max?: number
  onChange?: (value: never) => void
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

describe('最新与最早加权种子选择', () => {
  it('使用实际规则 Schema 约束权重范围、类型和至少一个正值', () => {
    const ajv = new Ajv2020({ allErrors: true, strict: false, strictNumbers: true })
    ajv.addSchema([contractSchema, evaluationSchema, expressionSchema, prefilterSchema])
    const validate = ajv.compile(matchRuleSchema)
    const rule = newPortableRule({ ruleId: 1 })
    const selection = (params: unknown) => ({
      ...rule,
      seedSelection: { type: 'latest_oldest_weighted', params },
    })
    for (const params of [
      { latestWeight: 80, oldestWeight: 20 },
      { latestWeight: 0, oldestWeight: 1 },
      { latestWeight: 1, oldestWeight: 0 },
      { latestWeight: 2147483647, oldestWeight: 2147483647 },
      { latestWeight: 999, oldestWeight: 333 },
    ])
      expect(validate(selection(params)), JSON.stringify(validate.errors)).toBe(true)
    for (const params of [
      {},
      { latestWeight: 1 },
      { oldestWeight: 1 },
      { latestWeight: 0, oldestWeight: 0 },
      { latestWeight: -1, oldestWeight: 1 },
      { latestWeight: 1, oldestWeight: -1 },
      { latestWeight: 2147483648, oldestWeight: 1 },
      { latestWeight: 1, oldestWeight: 2147483648 },
      { latestWeight: 1.5, oldestWeight: 1 },
      { latestWeight: 1, oldestWeight: 0.5 },
      { latestWeight: '1', oldestWeight: 1 },
      { latestWeight: null, oldestWeight: 1 },
      { latestWeight: true, oldestWeight: 1 },
      { latestWeight: 1, oldestWeight: NaN },
      { latestWeight: Infinity, oldestWeight: 1 },
      { latestWeight: 1, oldestWeight: 1, extra: 1 },
      null,
      [],
    ])
      expect(validate(selection(params)), JSON.stringify(params)).toBe(false)
  })

  it('编辑相对权重并在规则文件、规则库和场景中保留', () => {
    const rule = structuredClone(demoRule)
    const capabilities = capabilitiesFromWire({
      schemaVersions: ['match-rule/v1'],
      seedSelections: ['arrival', 'latest_oldest_weighted'],
    })
    const tree = () =>
      RuleSettingsEditor({
        document: rule,
        onChange: (key, value) => {
          if (key === 'seedSelection') rule.seedSelection = value as RuleDocument['seedSelection']
        },
      })
    const labelled = (label: string) => findElement(tree(), (node) => node.props.label === label)!
    labelled('种子选择算法').props.onChange!('latest_oldest_weighted' as never)
    expect(rule.seedSelection).toEqual({
      type: 'latest_oldest_weighted',
      params: { latestWeight: 80, oldestWeight: 20 },
    })
    for (const label of ['最新入队权重', '最早创建权重']) {
      expect(labelled(label).props.min).toBe(0)
      expect(labelled(label).props.max).toBe(2147483647)
    }
    labelled('最新入队权重').props.onChange!(0 as never)
    labelled('最早创建权重').props.onChange!(200 as never)
    const expected = {
      type: 'latest_oldest_weighted',
      params: { latestWeight: 0, oldestWeight: 200 },
    }
    expect(rule.seedSelection).toEqual(expected)
    expect(validateRuleDocument(rule, capabilities)).toEqual({ valid: true, errors: [] })
    const unsupported = capabilitiesFromWire({
      schemaVersions: ['match-rule/v1'],
      seedSelections: ['arrival'],
    })
    expect(validateRuleDocument(rule, unsupported).errors).toContainEqual(
      expect.objectContaining({ path: '/seedSelection/type', keyword: 'capability' }),
    )
    const html = renderToStaticMarkup(
      createElement(RuleSettingsEditor, { document: rule, onChange: () => {} }),
    )
    expect(html).toContain('最新入队权重')
    expect(html).toContain('最早创建权重')
    expect(html).toContain('相对权重')

    const portable = JSON.parse(JSON.stringify(portableRuleDocument(rule)))
    expect(importRuleDocument(portable, rule).seedSelection).toEqual(expected)
    expect(parseRuleLibraryImport(portable, capabilities).rules[0].seedSelection).toEqual(expected)
    expect(documentFromPortable(portable).seedSelection).toEqual(expected)
    const raw = scenarioPayload({ rawScenario: {} } as never, rule)
    const row = (raw.rules as JsonObject[])[0]
    expect(documentFromDraft(row).seedSelection).toEqual(expected)
    expect(
      ((mergeRuleDraft(raw, 0, rule).rules as JsonObject[])[0].rule as JsonObject).seedSelection,
    ).toEqual(expected)

    labelled('最早创建权重').props.onChange!(0 as never)
    expect(validateRuleDocument(rule, capabilities).valid).toBe(false)
    expect(
      renderToStaticMarkup(
        createElement(RuleSettingsEditor, { document: rule, onChange: () => {} }),
      ),
    ).toContain('两项权重不能同时为 0')
  })

  it('畸形导入安全校验和显示，且未经编辑时保留原始参数', () => {
    const current = structuredClone(demoRule)
    for (const params of [undefined, null, [], 'wrong', { latestWeight: '80', oldestWeight: 20 }]) {
      const portable = portableRuleDocument(current) as unknown as Record<string, unknown>
      portable.seedSelection = { type: 'latest_oldest_weighted', params }
      const rule = importRuleDocument(portable, current)
      const raw = structuredClone(rule.seedSelection)
      expect(validateRuleDocument(rule).valid).toBe(false)
      expect(() =>
        renderToStaticMarkup(
          createElement(RuleSettingsEditor, { document: rule, onChange: () => {} }),
        ),
      ).not.toThrow()
      expect(rule.seedSelection).toEqual(raw)
      expect(() => parseRuleLibraryImport(portable)).toThrow()
    }
  })
})
