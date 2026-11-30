import { createElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ProviderDescriptors } from '../components/NodeFactProviders'
import type { FactDerivation, JsonObject, MatchRuleDocument, Scenario } from '../types'
import { api, scenarioPayload } from './api'
import { importRuleDocument, portableRuleDocument } from './ruleDocumentIO'
import { documentFromPortable, newPortableRule, parseRuleLibraryImport } from './ruleLibrary'
import { useRuleStore } from './ruleStore'
import { documentFromDraft, draftObject, draftRules, mergeRuleDraft } from './scenarioDraft'
import { validateRuleDocument } from './validation'

const derivation: FactDerivation = {
  schemaVersion: 'fact-derivation/v1',
  tick: [{ output: 'threshold', op: 'int64_constant', params: { value: 10 } }],
  object: [
    { output: 'wait', op: 'elapsed_since_created_at', params: {} },
    {
      output: 'active',
      op: 'uint64s_expire_after_wait',
      params: {
        input: { source: 'ticket_attribute', name: 'ids' },
        after: { source: 'tick_fact', name: 'threshold' },
      },
    },
  ],
  match: [
    { output: 'count', op: 'count_tickets', params: {} },
    {
      output: 'total',
      op: 'int64_add',
      params: { input: { source: 'ticket_attribute', name: 'amount' } },
    },
    {
      output: 'union',
      op: 'uint64s_union',
      params: { input: { source: 'object_fact', name: 'active' } },
    },
  ],
}

function portable(): MatchRuleDocument {
  const rule = newPortableRule({ ruleId: '1' })
  rule.contract.attributes = [
    { name: 'ids', type: 'uint64s', maxValues: 1 },
    { name: 'amount', type: 'int64' },
  ]
  rule.contract.facts = [
    { name: 'threshold', type: 'int64', scope: 'tick' },
    { name: 'wait', type: 'int64', scope: 'object' },
    { name: 'active', type: 'uint64s', maxValues: 1, scope: 'object' },
    { name: 'count', type: 'int64', scope: 'match' },
    { name: 'total', type: 'int64', scope: 'match' },
    { name: 'union', type: 'uint64s', maxValues: 8, scope: 'match' },
  ]
  rule.factDerivation = structuredClone(derivation)
  return rule
}

afterEach(() => {
  vi.unstubAllGlobals()
  useRuleStore.getState().clearGraphSession()
})

describe('Fact 派生配置', () => {
  it('经规则库、编辑器和单规则导入导出保持算子配置', () => {
    const source = portable()
    const imported = parseRuleLibraryImport({ rules: [source] }).rules[0]
    expect(imported.factDerivation).toEqual(derivation)
    const document = documentFromPortable(imported)
    expect(validateRuleDocument(document)).toEqual({ valid: true, errors: [] })
    useRuleStore.getState().setDocument(document)
    useRuleStore.getState().setEnvelope('scoring', { type: 'constant', params: { value: 5 } })
    const edited = useRuleStore.getState().document!
    expect(edited.factDerivation).toEqual(derivation)
    const exported = portableRuleDocument(edited)
    expect(exported.factDerivation).toEqual(derivation)
    expect(importRuleDocument(exported, edited).factDerivation).toEqual(derivation)
    const withoutDerivation = { ...source }
    delete withoutDerivation.factDerivation
    expect(portableRuleDocument(importRuleDocument(withoutDerivation, edited))).not.toHaveProperty(
      'factDerivation',
    )
    expect(source.factDerivation).toEqual(derivation)
  })

  it('校验派生算子结构，而不会因构造验证对象时遗漏配置', () => {
    const valid = documentFromPortable(portable())
    for (const broken of [
      { schemaVersion: 'fact-derivation/v1' },
      { schemaVersion: 'fact-derivation/v1', tick: [] },
      {
        schemaVersion: 'fact-derivation/v1',
        match: [{ output: 'total', op: 'int64_add', params: {} }],
      },
      {
        schemaVersion: 'fact-derivation/v1',
        object: [{ output: 'wait', op: 'elapsed_since_created_at', params: { extra: 1 } }],
      },
      null,
    ]) {
      const invalid = { ...valid, factDerivation: broken } as unknown as typeof valid
      const result = validateRuleDocument(invalid)
      expect(result.valid, JSON.stringify(broken)).toBe(false)
      expect(result.errors.some((issue) => issue.path.startsWith('/factDerivation'))).toBe(true)
    }
    const invalid = { ...portable(), factDerivation: { schemaVersion: 'wrong' } }
    expect(() => parseRuleLibraryImport(invalid)).toThrow(/规则文件无效/)
  })

  it('场景草稿编辑与保存保留派生配置', () => {
    const row = {
      logicalNode: { rule: { ruleId: '1' }, placementId: '4' },
      rule: portable(),
    }
    const draft = { schemaVersion: 'simulator-scenario/v1', rules: [row] } as unknown as JsonObject
    const document = documentFromDraft(draftRules(draft)[0])
    expect(document.factDerivation).toEqual(derivation)
    const saved = mergeRuleDraft(draft, 0, {
      ...document,
      runtime: { ...document.runtime, maxPlayers: 6 },
    })
    expect(draftObject(draftRules(saved)[0].rule).factDerivation).toEqual(derivation)
    const asScenario = { rawScenario: draft } as unknown as Scenario
    const payload = scenarioPayload(asScenario, document)
    expect(draftObject(draftRules(payload)[0].rule).factDerivation).toEqual(derivation)
  })

  it('从场景摘要读取规则并提交完整配置', async () => {
    const source = portable()
    const response = {
      revision: '2',
      scenario: {
        rules: [{ logicalNode: { rule: source.ruleKey, placementId: '4' }, rule: source }],
      },
    }
    const fetcher = vi
      .fn()
      .mockImplementation((url: string) =>
        Promise.resolve(
          new Response(
            JSON.stringify(
              url.includes('/rules/validate') ? { valid: true, errors: [] } : response,
            ),
            { status: 200, headers: { 'content-type': 'application/json' } },
          ),
        ),
      )
    vi.stubGlobal('fetch', fetcher)
    const scenario = await api.getScenario()
    expect(scenario.rules[0].factDerivation).toEqual(derivation)
    const document = await api.getRule('1', '4')
    expect(document.factDerivation).toEqual(derivation)
    await api.validateRule(document)
    const sent = JSON.parse(fetcher.mock.calls.at(-1)![1].body as string)
    expect(sent.rule.factDerivation).toEqual(derivation)
  })

  it('保留并展示运行时 mixed Provider 来源', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(
        new Response(
          JSON.stringify({
            logicalNode: { rule: { ruleId: '1' }, placementId: '4' },
            providerDescriptors: {
              match: { id: 'derived.mixed', version: 'v1', facts: [], source: 'mixed' },
            },
          }),
          { status: 200, headers: { 'content-type': 'application/json' } },
        ),
      ),
    )
    const metadata = await api.getLogicalNodeFacts({ ruleId: '1' }, '4')
    expect(metadata.providerDescriptors.match?.source).toBe('mixed')
    const html = renderToStaticMarkup(
      createElement(ProviderDescriptors, { descriptors: metadata.providerDescriptors }),
    )
    expect(html).toContain('混合：内置派生 + 外部 Provider')
    expect(html).toContain('derived.mixed')
  })
})
