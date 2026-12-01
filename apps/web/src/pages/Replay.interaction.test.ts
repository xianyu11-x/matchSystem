import { beforeEach, expect, it, vi } from 'vitest'
import type { ReplayFolderProgress, ReplayFolderResult } from '../lib/replayFolder'

const hooks = vi.hoisted(() => ({
  state: [] as unknown[],
  cursor: 0,
  refs: [] as { current: unknown }[],
  refCursor: 0,
}))
const mocks = vi.hoisted(() => ({
  scan: vi.fn(),
  runs: vi.fn(),
  readRun: vi.fn(),
  extract: vi.fn(),
  replay: vi.fn(),
}))

vi.mock('react', async (importOriginal) => ({
  ...(await importOriginal<typeof import('react')>()),
  useMemo: (compute: () => unknown) => compute(),
  useRef: () => {
    const index = hooks.refCursor++
    if (!hooks.refs[index]) hooks.refs[index] = { current: null }
    return hooks.refs[index]
  },
  useEffect: () => {},
  useState: (initial: unknown) => {
    const index = hooks.cursor++
    if (!(index in hooks.state)) hooks.state[index] = initial
    return [
      hooks.state[index],
      (next: unknown) => {
        hooks.state[index] = typeof next === 'function' ? next(hooks.state[index]) : next
      },
    ]
  },
}))
vi.mock('../lib/replayFolder', () => ({ scanReplayFolder: mocks.scan }))
vi.mock('../lib/replayFolderRuns', () => ({
  getReplayFolderRuns: mocks.runs,
  readReplayFolderRun: mocks.readRun,
}))
vi.mock('../lib/queries', () => ({
  useRuleLibrary: () => ({ data: { rules: [{ ruleKey: { ruleId: 101 } }] } }),
  useScenario: () => ({ data: { rules: [] } }),
}))
vi.mock('../lib/api', () => ({
  ApiError: class extends Error {},
  api: { extractTimeline: mocks.extract, replayTimeline: mocks.replay },
  formatApiError: (error: unknown) => (error instanceof Error ? error.message : String(error)),
  isDemoMode: false,
}))

import { EventTimeline, FolderTimeline, Replay } from './Replay'

type Element = { type: unknown; props: Record<string, unknown> }
function elements(value: unknown): Element[] {
  if (Array.isArray(value)) return value.flatMap(elements)
  if (!value || typeof value !== 'object' || !('props' in value)) return []
  const element = value as Element
  return [element, ...elements(element.props.children)]
}

function findButton(nodes: Element[], label: string) {
  return nodes.find((node) => node.type === 'button' && node.props.children === label)!
}

function selectInLabel(nodes: Element[], label: string) {
  const wrapper = nodes.find(
    (node) =>
      node.type === 'label' &&
      Array.isArray(node.props.children) &&
      node.props.children[0] === label,
  )!
  return elements(wrapper).find((node) => node.type === 'select')!
}

function inputInLabel(nodes: Element[], label: string) {
  const wrapper = nodes.find(
    (node) =>
      node.type === 'label' &&
      Array.isArray(node.props.children) &&
      node.props.children[0] === label,
  )!
  return elements(wrapper).find((node) => node.type === 'input')!
}

beforeEach(() => {
  hooks.state = []
  hooks.cursor = 0
  hooks.refs = []
  hooks.refCursor = 0
  vi.clearAllMocks()
  mocks.runs.mockImplementation((group: ReplayFolderResult['groups'][number]) =>
    group.shards.map((shard) => ({ id: String(shard.fileIndex), shards: [shard] })),
  )
})

it('后台扫描目录并按组查看，打开单片回放后可返回原目录', async () => {
  const raw = JSON.stringify({
    schemaVersion: 'match-timeline/v1',
    instanceId: 'one',
    events: [
      { sequence: 1, type: 'ticket_add', offsetNs: 0 },
      { sequence: 2, type: 'stream_end', offsetNs: 1000000000 },
    ],
  })
  const fileOne = { name: 'one.json', size: 100, text: vi.fn(async () => raw) } as unknown as File
  const fileTwo = { name: 'two.json', size: 100, text: vi.fn(async () => raw) } as unknown as File
  const counts = {
    events: 20,
    rounds: 8,
    calls: 8,
    matches: 1,
    ticketAdds: 1,
    ticketWithdrawals: 1,
    ticketRemovals: 1,
    errors: 0,
    ignored: 16,
  }
  const groups: ReplayFolderResult['groups'] = [
    {
      key: 'one',
      datasetPath: 'first',
      logicalNode: { rule: { ruleId: 101 }, placementId: 'a' },
      shards: [
        {
          fileIndex: 0,
          datasetPath: 'first',
          path: 'timelines/one.json',
          instanceId: 'one',
          eventCount: 20,
        },
      ],
      events: [],
      counts,
      beginNs: '100',
      endNs: '200',
    },
    {
      key: 'two',
      datasetPath: 'second',
      logicalNode: { rule: { ruleId: 101 }, placementId: 'a' },
      shards: [
        {
          fileIndex: 1,
          datasetPath: 'second',
          path: 'timelines/two.json',
          instanceId: 'two',
          eventCount: 20,
        },
      ],
      events: [],
      counts,
    },
  ]
  let finish!: (result: ReplayFolderResult) => void
  let progress!: (progress: ReplayFolderProgress) => void
  mocks.scan.mockImplementation((_files, onProgress) => {
    progress = onProgress
    return new Promise<ReplayFolderResult>((resolve) => {
      finish = resolve
    })
  })
  mocks.replay.mockImplementation(async (input) => ({
    instanceId: 'one',
    targetRuleId: '101',
    status: 'completed',
    events: [],
    rounds: 0,
    calls: 0,
    matches: 0,
    seedAttempts: 0,
    ...(input.schedule ? { schedule: input.schedule } : {}),
  }))
  const render = () => {
    hooks.cursor = 0
    hooks.refCursor = 0
    return elements(Replay())
  }
  let nodes = render()
  ;(findButton(nodes, '时间线文件夹').props.onClick as () => void)()
  nodes = render()
  const input = nodes.find((node) => node.type === 'input' && node.props.multiple)!
  const inputElement = { webkitdirectory: false }
  ;(input.props.ref as (input: unknown) => void)(inputElement)
  expect(inputElement.webkitdirectory).toBe(true)
  const target = { files: [fileOne, fileTwo], value: 'selected' }
  ;(input.props.onChange as (event: unknown) => void)({ target })
  expect(target.value).toBe('')
  expect(mocks.scan).toHaveBeenCalledWith(
    [fileOne, fileTwo],
    expect.any(Function),
    expect.any(AbortSignal),
  )
  progress({ completed: 1, total: 2, path: 'one.json', completedBytes: 100, totalBytes: 200 })
  nodes = render()
  expect(nodes.some((node) => node.type === 'progress' && node.props.value === 100)).toBe(true)
  expect(findButton(nodes, '取消扫描')).toBeDefined()
  expect(fileOne.text).not.toHaveBeenCalled()
  expect(fileTwo.text).not.toHaveBeenCalled()

  finish({ groups, issues: [{ path: 'bad.json', message: '格式错误' }] })
  await Promise.resolve()
  nodes = render()
  expect(nodes.some((node) => node.type === 'summary')).toBe(true)
  expect(nodes.find((node) => node.type === FolderTimeline)?.props.group).toBe(groups[0])
  const groupOptions = elements(selectInLabel(nodes, '逻辑节点 / 规则组')).filter(
    (node) => node.type === 'option',
  )
  expect(String(groupOptions[0].props.children)).toContain('数据集 first')
  expect(String(groupOptions[1].props.children)).toContain('数据集 second')
  ;(selectInLabel(nodes, '逻辑节点 / 规则组').props.onChange as (event: unknown) => void)({
    target: { value: 'two' },
  })
  nodes = render()
  expect(nodes.find((node) => node.type === FolderTimeline)?.props.group).toBe(groups[1])
  ;(selectInLabel(nodes, '逻辑节点 / 规则组').props.onChange as (event: unknown) => void)({
    target: { value: 'one' },
  })
  nodes = render()
  ;(selectInLabel(nodes, '选择单个分片回放').props.onChange as (event: unknown) => void)({
    target: { value: '0' },
  })
  nodes = render()
  ;(findButton(nodes, '打开分片').props.onClick as () => void)()
  await Promise.resolve()
  nodes = render()
  expect(fileOne.text).toHaveBeenCalledOnce()
  expect(fileTwo.text).not.toHaveBeenCalled()
  expect(nodes.find((node) => node.type === FolderTimeline)).toBeUndefined()
  ;(selectInLabel(nodes, '目标规则').props.onChange as (event: unknown) => void)({
    target: { value: '101' },
  })
  nodes = render()
  expect(inputInLabel(nodes, '每轮间隔（毫秒）').props.value).toBe('200')
  expect(inputInLabel(nodes, '每轮最大调用次数').props.value).toBe('10')
  const setInput = (label: string, value: string) => {
    ;(inputInLabel(nodes, label).props.onChange as (event: unknown) => void)({ target: { value } })
    nodes = render()
  }
  setInput('每轮间隔（毫秒）', '250')
  setInput('每轮最大调用次数', '5')
  setInput('开始偏移（毫秒，可选）', '100')
  setInput('结束偏移（毫秒，可选）', '50')
  expect(findButton(nodes, '校验并回放').props.disabled).toBe(true)
  setInput('结束偏移（毫秒，可选）', '800')
  ;(findButton(nodes, '校验并回放').props.onClick as () => void)()
  await Promise.resolve()
  expect(mocks.replay).toHaveBeenCalledWith({
    timelineJson: raw,
    targetRuleId: '101',
    schedule: { intervalMs: 250, maxCallsPerRound: 5, startOffsetMs: 100, endOffsetMs: 800 },
  })
  nodes = render()
  const [sourceView, resultView] = nodes.filter((node) => node.type === EventTimeline)
  expect(sourceView.props.events).toEqual([])
  expect(sourceView.props.timeBounds).toEqual({ minimum: 100_000_000n, maximum: 800_000_000n })
  expect(resultView.props.timeBounds).toEqual(sourceView.props.timeBounds)
  setInput('开始偏移（毫秒，可选）', '200')
  expect(nodes.find((node) => node.type === EventTimeline)?.props.timeBounds).toEqual({
    minimum: 100_000_000n,
    maximum: 800_000_000n,
  })
  ;(findButton(nodes, '按源记录').props.onClick as () => void)()
  nodes = render()
  expect(nodes.find((node) => node.type === EventTimeline)?.props.timeBounds).toEqual({
    minimum: 100_000_000n,
    maximum: 800_000_000n,
  })
  ;(findButton(nodes, '校验并回放').props.onClick as () => void)()
  await Promise.resolve()
  expect(mocks.replay).toHaveBeenLastCalledWith({ timelineJson: raw, targetRuleId: '101' })
  nodes = render()
  expect(nodes.find((node) => node.type === EventTimeline)?.props.timeBounds).toBeUndefined()
  expect(mocks.extract).not.toHaveBeenCalled()
  nodes = render()
  ;(findButton(nodes, '返回目录总览').props.onClick as () => void)()
  nodes = render()
  expect(nodes.find((node) => node.type === FolderTimeline)?.props.group).toBe(groups[0])
  expect(selectInLabel(nodes, '选择单个分片回放').props.value).toBe('0')
})

it('可取消后台扫描，取消后允许重新选择目录', async () => {
  const file = { name: 'one.json', size: 100 } as File
  mocks.scan.mockImplementation(
    (_files, _progress, signal: AbortSignal) =>
      new Promise((_resolve, reject) => {
        signal.addEventListener('abort', () => reject(new DOMException('已取消', 'AbortError')))
      }),
  )
  const render = () => {
    hooks.cursor = 0
    hooks.refCursor = 0
    return elements(Replay())
  }
  let nodes = render()
  ;(findButton(nodes, '时间线文件夹').props.onClick as () => void)()
  nodes = render()
  const input = nodes.find((node) => node.type === 'input' && node.props.multiple)!
  ;(input.props.onChange as (event: unknown) => void)({ target: { files: [file], value: '' } })
  nodes = render()
  ;(findButton(nodes, '取消扫描').props.onClick as () => void)()
  await Promise.resolve()
  nodes = render()
  expect(nodes.some((node) => node.type === 'progress')).toBe(false)
  expect(nodes.find((node) => node.type === 'input' && node.props.multiple)?.props.disabled).toBe(
    false,
  )
  expect(nodes.some((node) => node.props.role === 'alert')).toBe(false)
})

it('切换来源会中止目录扫描，过期结果不会污染新来源', async () => {
  let signal!: AbortSignal
  let finish!: (result: ReplayFolderResult) => void
  mocks.scan.mockImplementation((_files, _progress, nextSignal: AbortSignal) => {
    signal = nextSignal
    return new Promise<ReplayFolderResult>((resolve) => {
      finish = resolve
    })
  })
  const render = () => {
    hooks.cursor = 0
    hooks.refCursor = 0
    return elements(Replay())
  }
  let nodes = render()
  ;(findButton(nodes, '时间线文件夹').props.onClick as () => void)()
  nodes = render()
  const input = nodes.find((node) => node.type === 'input' && node.props.multiple)!
  ;(input.props.onChange as (event: unknown) => void)({
    target: { files: [{ name: 'one.json', size: 100 }], value: '' },
  })
  nodes = render()
  ;(findButton(nodes, '上传日志').props.onClick as () => void)()
  expect(signal.aborted).toBe(true)
  finish({ groups: [], issues: [{ path: 'late.json', message: '过期错误' }] })
  await Promise.resolve()
  nodes = render()
  expect(nodes.some((node) => node.props.role === 'alert')).toBe(false)
  ;(findButton(nodes, '时间线文件夹').props.onClick as () => void)()
  nodes = render()
  expect(nodes.some((node) => node.type === 'progress')).toBe(false)
  expect(nodes.some((node) => node.type === 'summary')).toBe(false)
  expect(nodes.find((node) => node.type === 'input' && node.props.multiple)?.props.disabled).toBe(
    false,
  )
})

it('选择连续分片子段后通过后台读取完整输入并可返回目录', async () => {
  const files = [0, 1, 2].map((index) => ({ name: `${index}.json`, size: 100 }) as File)
  const shards = files.map((_, index) => ({
    fileIndex: index,
    datasetPath: 'dataset',
    path: `timelines/${index}.json`,
    instanceId: `instance-${index}`,
    sourceInstanceId: 'source',
    eventCount: 2,
  }))
  const counts = {
    events: 6,
    rounds: 0,
    calls: 0,
    matches: 0,
    ticketAdds: 3,
    ticketWithdrawals: 0,
    ticketRemovals: 0,
    errors: 0,
    ignored: 3,
  }
  const group: ReplayFolderResult['groups'][number] = {
    key: 'group',
    datasetPath: 'dataset',
    logicalNode: { rule: { ruleId: 101 }, placementId: 'a' },
    shards,
    events: [],
    counts,
  }
  const run = { id: 'run', shards }
  mocks.runs.mockReturnValue([run])
  mocks.scan.mockResolvedValue({ groups: [group], issues: [] })
  let finish!: (raw: string) => void
  let progress!: (value: ReplayFolderProgress) => void
  mocks.readRun.mockImplementation((_files, _run, onProgress) => {
    progress = onProgress
    return new Promise<string>((resolve) => {
      finish = resolve
    })
  })
  const render = () => {
    hooks.cursor = 0
    hooks.refCursor = 0
    return elements(Replay())
  }
  let nodes = render()
  ;(findButton(nodes, '时间线文件夹').props.onClick as () => void)()
  nodes = render()
  const input = nodes.find((node) => node.type === 'input' && node.props.multiple)!
  ;(input.props.onChange as (event: unknown) => void)({ target: { files, value: '' } })
  await Promise.resolve()
  nodes = render()
  ;(selectInLabel(nodes, '连续分片段').props.onChange as (event: unknown) => void)({
    target: { value: 'run' },
  })
  nodes = render()
  ;(selectInLabel(nodes, '起始分片').props.onChange as (event: unknown) => void)({
    target: { value: '1' },
  })
  nodes = render()
  expect(selectInLabel(nodes, '结束分片').props.value).toBe('2')
  ;(findButton(nodes, '打开连续分片').props.onClick as () => void)()
  expect(mocks.readRun).toHaveBeenCalledWith(
    files,
    { id: 'run', shards: shards.slice(1) },
    expect.any(Function),
    expect.any(AbortSignal),
  )
  progress({ completed: 1, total: 2, path: shards[1].path, completedBytes: 100, totalBytes: 200 })
  nodes = render()
  expect(nodes.some((node) => node.type === 'progress' && node.props.value === 100)).toBe(true)
  expect(findButton(nodes, '取消加载')).toBeDefined()
  const raw = JSON.stringify({
    schemaVersion: 'match-timeline/v1',
    instanceId: 'combined',
    events: [{ sequence: 1, type: 'stream_start', offsetNs: 0 }],
  })
  finish(raw)
  await Promise.resolve()
  nodes = render()
  expect(nodes.find((node) => node.type === FolderTimeline)).toBeUndefined()
  expect(nodes.some((node) => node.props.children === '返回目录总览')).toBe(true)
  ;(selectInLabel(nodes, '目标规则').props.onChange as (event: unknown) => void)({
    target: { value: '101' },
  })
  mocks.replay.mockResolvedValue({
    instanceId: 'combined',
    targetRuleId: '101',
    status: 'completed',
    schedule: { intervalMs: 200, maxCallsPerRound: 10 },
    events: [],
    rounds: 0,
    calls: 0,
    matches: 0,
    seedAttempts: 0,
  })
  nodes = render()
  ;(findButton(nodes, '校验并回放').props.onClick as () => void)()
  await Promise.resolve()
  expect(mocks.replay).toHaveBeenCalledWith({
    timelineJson: raw,
    targetRuleId: '101',
    schedule: { intervalMs: 200, maxCallsPerRound: 10 },
  })
  nodes = render()
  ;(findButton(nodes, '返回目录总览').props.onClick as () => void)()
  nodes = render()
  expect(nodes.find((node) => node.type === FolderTimeline)?.props.group).toBe(group)
})
