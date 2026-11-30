import type {
  CandidateScoringConfig,
  BuiltinAttribute,
  RuleDocument,
  RuleRuntimeConfig,
  SeedSelectionConfig,
} from '../types'
import { ChoiceField, NumberField } from './RuleFormControls'
import { effectiveAttributes } from '../lib/builtinAttributes'

const runtimeFields: Array<{ key: keyof RuleRuntimeConfig; label: string; help: string }> = [
  {
    key: 'maxPlayers',
    label: '每场最大成员数',
    help: '单场容量上限；是否可以成局仍由 canComplete（成局条件）决定。',
  },
  {
    key: 'candidateScoringLimitPerSeed',
    label: '每个种子的评分候选上限',
    help: '最多对多少个预筛选候选计算分数，默认 500。',
  },
  {
    key: 'candidateLimitPerSeed',
    label: '每个种子的入选候选上限',
    help: '评分后保留的候选数，默认 50；实际候选数量同时受评分上限约束。',
  },
  {
    key: 'attemptLimitPerProduceMatch',
    label: '单次成局的种子尝试上限',
    help: '一次 ProduceMatch（产出匹配）最多尝试多少个种子。',
  },
  {
    key: 'attemptLimitPerMatchRound',
    label: '整轮的种子尝试上限',
    help: '整轮 MatchRound（匹配轮次）累计尝试预算。',
  },
]
const directions = [
  { value: 'ascending', label: '升序：较小值优先' },
  { value: 'descending', label: '降序：较大值优先' },
]
const distanceEntry = (value: unknown): Record<string, unknown> =>
  value && typeof value === 'object' && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : {}
const distanceFieldName = (value: unknown): string => {
  const field = distanceEntry(value).field
  return typeof field === 'string' ? field : ''
}

export function RuleSettingsEditor({
  document,
  builtinAttributes = [],
  onChange,
}: {
  document: RuleDocument
  builtinAttributes?: readonly BuiltinAttribute[]
  onChange: (key: 'scoring' | 'seedSelection' | 'runtime', value: unknown) => void
}) {
  const { scoring, seedSelection, runtime } = document
  const fields = effectiveAttributes(document.contract, builtinAttributes)
    .filter((field) => field.type === 'int64')
    .map((field) => ({ value: field.name, label: field.name }))
  const distanceFields: unknown[] =
    scoring.type === 'int64_distance' && Array.isArray(scoring.params?.fields)
      ? scoring.params.fields
      : []
  const seedParams =
    seedSelection.params &&
    typeof seedSelection.params === 'object' &&
    !Array.isArray(seedSelection.params)
      ? (seedSelection.params as Record<string, unknown>)
      : {}
  const setScoringParam = (key: string, value: string | number | undefined) => {
    const params = { ...scoring.params } as Record<string, unknown>
    if (value === undefined) delete params[key]
    else params[key] = value
    onChange('scoring', { ...scoring, params })
  }
  const setDistanceFields = (next: unknown[]) => {
    if (scoring.type === 'int64_distance')
      onChange('scoring', { ...scoring, params: { ...scoring.params, fields: next } })
  }
  const setSeedParam = (key: string, value: string | number) =>
    onChange('seedSelection', {
      ...seedSelection,
      params: { ...seedParams, [key]: value },
    })
  return (
    <div className="rule-form-panel">
      <section>
        <h3>常用：种子顺序（SeedOrder）</h3>
        <p className="field-hint">
          决定先从哪个等待 Ticket（匹配票据）开始组局；每个 LogicalNode（逻辑节点）独立维护顺序。
        </p>
        <ChoiceField
          label="种子选择算法"
          value={seedSelection.type}
          options={[
            { value: 'arrival', label: '到达顺序 (arrival)' },
            { value: 'oldest', label: '最早创建 (oldest)' },
            {
              value: 'latest_oldest_weighted',
              label: '最新入队与最早创建加权 (latest_oldest_weighted)',
            },
            { value: 'int64_priority', label: '整数属性优先级 (int64_priority)' },
            { value: 'random', label: '随机顺序 (random)' },
          ]}
          onChange={(type) => {
            const next: SeedSelectionConfig =
              type === 'int64_priority'
                ? { type, params: { field: fields[0]?.value ?? '', direction: 'descending' } }
                : type === 'random'
                  ? { type, params: { randomSeed: 1 } }
                  : type === 'latest_oldest_weighted'
                    ? { type, params: { latestWeight: 80, oldestWeight: 20 } }
                    : { type: type as 'arrival' | 'oldest', params: {} }
            onChange('seedSelection', next)
          }}
        />
        {seedSelection.type === 'latest_oldest_weighted' && (
          <>
            <p className="field-hint">
              平滑加权轮询按相对权重选择最新入队或最早创建的票据；权重为 0
              时禁用对应方向，两项至少一项大于 0。
            </p>
            <div className="rule-form-grid">
              <NumberField
                label="最新入队权重"
                min={0}
                max={2147483647}
                value={
                  typeof seedParams.latestWeight === 'number' ? seedParams.latestWeight : undefined
                }
                onChange={(value) => setSeedParam('latestWeight', value ?? NaN)}
              />
              <NumberField
                label="最早创建权重"
                min={0}
                max={2147483647}
                value={
                  typeof seedParams.oldestWeight === 'number' ? seedParams.oldestWeight : undefined
                }
                onChange={(value) => setSeedParam('oldestWeight', value ?? NaN)}
              />
            </div>
            {seedParams.latestWeight === 0 && seedParams.oldestWeight === 0 && (
              <p className="form-error" role="alert">
                两项权重不能同时为 0。
              </p>
            )}
          </>
        )}
        {seedSelection.type === 'int64_priority' && (
          <div className="rule-form-grid">
            <ChoiceField
              label="种子优先级属性"
              value={typeof seedParams.field === 'string' ? seedParams.field : ''}
              options={fields}
              onChange={(value) => setSeedParam('field', value)}
            />
            <ChoiceField
              label="种子排序方向"
              value={typeof seedParams.direction === 'string' ? seedParams.direction : ''}
              options={directions}
              onChange={(value) => setSeedParam('direction', value)}
            />
          </div>
        )}
        {seedSelection.type === 'random' && (
          <NumberField
            label="随机种子"
            value={typeof seedParams.randomSeed === 'number' ? seedParams.randomSeed : undefined}
            onChange={(value) => setSeedParam('randomSeed', value!)}
            help="相同随机种子与相同输入次序用于复现随机选择。"
          />
        )}
      </section>
      <section>
        <h3>常用：候选评分（CandidateScorer）</h3>
        <p className="field-hint">核心按最终分数从高到低选择候选。</p>
        <ChoiceField
          label="候选评分算法"
          value={scoring.type}
          options={[
            { value: 'constant', label: '常量评分 (constant)' },
            { value: 'created_at', label: '创建时间评分 (created_at)' },
            { value: 'int64_field', label: '整数属性评分 (int64_field)' },
            { value: 'int64_distance', label: '加权整数距离评分 (int64_distance)' },
          ]}
          onChange={(type) => {
            const next: CandidateScoringConfig =
              type === 'constant'
                ? { type, params: { value: 0 } }
                : type === 'created_at'
                  ? { type, params: { direction: 'ascending' } }
                  : type === 'int64_distance'
                    ? { type, params: { fields: [{ field: fields[0]?.value ?? '', weight: 1 }] } }
                    : {
                        type: 'int64_field',
                        params: { field: fields[0]?.value ?? '', direction: 'descending' },
                      }
            onChange('scoring', next)
          }}
        />
        {scoring.type === 'constant' ? (
          <NumberField
            label="固定分数"
            integer={false}
            value={scoring.params.value}
            onChange={(value) => setScoringParam('value', value)}
          />
        ) : scoring.type === 'int64_distance' ? (
          <fieldset className="rule-array">
            <legend>距离属性与权重</legend>
            <p className="field-hint">
              分数为种子与候选各属性的绝对差值乘以权重后的负和，距离越近越优先；任一属性缺失时排在最后。
            </p>
            {distanceFields.map((item, index) => (
              <div className="rule-array-row" key={index}>
                <div className="rule-form-grid">
                  <ChoiceField
                    label={`距离属性 ${index + 1}`}
                    value={distanceFieldName(item)}
                    options={fields.filter(
                      (field) =>
                        field.value === distanceFieldName(item) ||
                        !distanceFields.some(
                          (entry, i) => i !== index && distanceFieldName(entry) === field.value,
                        ),
                    )}
                    onChange={(field) =>
                      setDistanceFields(
                        distanceFields.map((entry, i) =>
                          i === index ? { ...distanceEntry(entry), field } : entry,
                        ),
                      )
                    }
                  />
                  <NumberField
                    label={`距离权重 ${index + 1}`}
                    integer={false}
                    exclusiveMin={0}
                    value={
                      typeof distanceEntry(item).weight === 'number'
                        ? (distanceEntry(item).weight as number)
                        : undefined
                    }
                    onChange={(weight) =>
                      setDistanceFields(
                        distanceFields.map((entry, i) =>
                          i === index ? { ...distanceEntry(entry), weight: weight ?? NaN } : entry,
                        ),
                      )
                    }
                    help="必须是大于 0 的有限数值。"
                  />
                </div>
                {distanceFields.some(
                  (entry, i) => i !== index && distanceFieldName(entry) === distanceFieldName(item),
                ) && (
                  <p className="form-error" role="alert">
                    距离评分属性不能重复。
                  </p>
                )}
                <div className="rule-array-actions">
                  <button
                    type="button"
                    className="button button-ghost"
                    aria-label={`删除距离属性 ${index + 1}`}
                    onClick={() => setDistanceFields(distanceFields.filter((_, i) => i !== index))}
                  >
                    删除
                  </button>
                </div>
              </div>
            ))}
            {distanceFields.length === 0 && (
              <p className="form-error" role="alert">
                至少需要一个距离属性。
              </p>
            )}
            <button
              type="button"
              className="button button-ghost"
              disabled={
                !fields.some(
                  (field) =>
                    !distanceFields.some((item) => distanceFieldName(item) === field.value),
                )
              }
              onClick={() => {
                const next = fields.find(
                  (field) =>
                    !distanceFields.some((item) => distanceFieldName(item) === field.value),
                )
                if (next) setDistanceFields([...distanceFields, { field: next.value, weight: 1 }])
              }}
            >
              + 添加距离属性
            </button>
            {fields.length === 0 && <p className="field-hint">请先声明 int64 属性。</p>}
          </fieldset>
        ) : (
          <div className="rule-form-grid">
            {scoring.type === 'int64_field' && (
              <ChoiceField
                label="评分属性"
                value={scoring.params.field}
                options={fields}
                onChange={(value) => setScoringParam('field', value)}
              />
            )}
            <ChoiceField
              label="评分排序方向"
              value={scoring.params.direction}
              options={directions}
              onChange={(value) => setScoringParam('direction', value)}
            />
            <NumberField
              label="评分权重（可选）"
              optional
              integer={false}
              exclusiveMin={0}
              max={1.94906280228e289}
              value={scoring.params.weight}
              onChange={(value) => setScoringParam('weight', value)}
              help="留空使用 1；必须大于 0。"
            />
            {scoring.type === 'int64_field' && (
              <NumberField
                label="缺失属性的最终分数（可选）"
                optional
                integer={false}
                value={scoring.params.missingScore}
                onChange={(value) => setScoringParam('missingScore', value)}
                help="留空时缺失值排在最后；该分数不再乘权重或反转方向。"
              />
            )}
          </div>
        )}
      </section>
      <section>
        <h3>常用：成局容量</h3>
        <NumberField
          label={runtimeFields[0].label}
          help={runtimeFields[0].help}
          value={runtime.maxPlayers}
          min={1}
          onChange={(value) => onChange('runtime', { ...runtime, maxPlayers: value })}
        />
      </section>
      <details open>
        <summary>高级：候选及尝试预算（Runtime）</summary>
        <div className="rule-form-grid">
          {runtimeFields.slice(1).map(({ key, label, help }) => (
            <NumberField
              key={key}
              label={label}
              help={help}
              value={runtime[key]}
              min={1}
              onChange={(value) => onChange('runtime', { ...runtime, [key]: value })}
            />
          ))}
        </div>
      </details>
    </div>
  )
}
