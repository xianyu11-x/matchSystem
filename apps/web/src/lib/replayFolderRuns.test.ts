import { afterEach, describe, expect, it, vi } from 'vitest'
import { parseReplayJson } from './replay'
import type { ReplayFolderGroup, ReplayFolderShard } from './replayFolder'
import { getReplayFolderRuns, readReplayFolderRun } from './replayFolderRuns'
import { mergeReplayFolderRun } from './replayFolderRunsMerge'

const node = { rule: { namespace: 'test', ruleId: '1' }, placementId: '1' }
const big = '18446744073709551615'
const negative = '-9223372036854775808'

function sourceEvent(
  instance: string,
  baseTime: string,
  sequence: number,
  type: string,
  offsetNs: number,
  extra = {},
) {
  return {
    version: 'match-timeline/v1',
    type,
    physicalNodeId: 1,
    logicalNode: node,
    instanceId: instance,
    sequence,
    baseTime,
    offsetNs,
    round: 0,
    now: 0,
    seedAttempts: 0,
    initialEmpty: false,
    ...extra,
  }
}

function input(part: number, changed = false) {
  const instance = `node-${part}`
  const baseTime = part === 1 ? '2026-01-01T00:00:00.000000000Z' : '2026-01-01T00:00:00.000000011Z'
  const add = {
    TicketID: 'RAW_BIG',
    CreatedAt: 1,
    StringLists: { note: [big] },
    Uint64Lists: { role: ['RAW_BIG'] },
    Int64Values: { score: changed ? 8 : 7 },
  }
  const start = sourceEvent(instance, baseTime, 1, 'stream_start', 0, {
    initialEmpty: true,
    ruleJson: { ruleKey: node.rule },
    providerDescriptors: { Tick: null, Object: null, Match: null },
  })
  const events =
    part === 1
      ? [
          start,
          sourceEvent(instance, baseTime, 2, 'ticket_add', 1, { ticket: add }),
          sourceEvent(instance, baseTime, 3, 'round_begin', 5, { round: 1, now: 100 }),
          sourceEvent(instance, baseTime, 4, 'produce_match', 6, {
            round: 1,
            now: 100,
            result: 'no_match',
          }),
          sourceEvent(instance, baseTime, 5, 'stream_end', 10),
        ]
      : [
          start,
          sourceEvent(instance, baseTime, 2, 'ticket_add', 0, { ticket: add }),
          sourceEvent(instance, baseTime, 3, 'ticket_withdraw', 1, {
            ticketId: 'RAW_BIG',
            addSequence: 2,
          }),
          sourceEvent(instance, baseTime, 4, 'ticket_add', 2, { ticket: { ...add, TicketID: 2 } }),
          sourceEvent(instance, baseTime, 5, 'round_begin', 3, { round: 1, now: 200 }),
          sourceEvent(instance, baseTime, 6, 'produce_match', 4, {
            round: 1,
            now: 200,
            result: 'match',
            matchTicketIds: [2],
          }),
          sourceEvent(instance, baseTime, 7, 'stream_end', 5),
        ]
  const facts = [
    {
      instanceId: instance,
      afterSequence: part === 1 ? 4 : 2,
      order: 1,
      ticketId: 'RAW_BIG',
      addSequence: 2,
      facts: { int64s: { score: 'RAW_NEG' } },
    },
  ]
  const text = JSON.stringify({
    schemaVersion: 'match-timeline/v1',
    instanceId: instance,
    events,
    facts,
  })
    .replaceAll('"RAW_BIG"', big)
    .replaceAll('"RAW_NEG"', negative)
  const file = new File([text], `part${part}.json`)
  const startNs = part === 1 ? '1767225600000000000' : '1767225600000000011'
  const shard: ReplayFolderShard = {
    fileIndex: part - 1,
    path: `root/timelines/part${part}.json`,
    datasetPath: 'root',
    instanceId: instance,
    sourceInstanceId: 'same-source',
    part,
    eventCount: events.length,
    beginNs: startNs,
    endNs: (BigInt(startNs) + BigInt(part === 1 ? 10 : 5)).toString(),
    carryIn: part === 1 ? [] : [{ ticketId: big, shardAddSequence: '2', sourceAddSequence: '99' }],
  }
  return { file, shard }
}

function group(shards: ReplayFolderShard[]): ReplayFolderGroup {
  return {
    key: 'group',
    datasetPath: 'root',
    logicalNode: node,
    shards,
    events: [],
    counts: {
      events: 0,
      rounds: 0,
      calls: 0,
      matches: 0,
      ticketAdds: 0,
      ticketWithdrawals: 0,
      ticketRemovals: 0,
      errors: 0,
      ignored: 0,
    },
  }
}

afterEach(() => vi.unstubAllGlobals())

describe('连续分片回放输入', () => {
  it('按清单隔离缺片、重复分片与不同源实例', () => {
    const a = input(1).shard
    const b = input(2).shard
    const c = {
      ...b,
      part: 3,
      fileIndex: 2,
      beginNs: '1767225600000000020',
      endNs: '1767225600000000025',
    }
    expect(
      getReplayFolderRuns(group([b, a])).map((run) => run.shards.map((item) => item.part)),
    ).toEqual([[1, 2]])
    expect(getReplayFolderRuns(group([a, c])).map((run) => run.shards.length)).toEqual([1, 1])
    expect(
      getReplayFolderRuns(group([a, b, { ...b, fileIndex: 3 }, c])).map((run) => run.shards.length),
    ).toEqual([1, 1, 1, 1])
    expect(
      getReplayFolderRuns(group([a, { ...b, sourceInstanceId: 'other' }])).map(
        (run) => run.shards.length,
      ),
    ).toEqual([1, 1])
  })

  it('逐片折叠相同承接票、保留事实时点并重编序号，整数仍为精确 JSON 数值', async () => {
    const a = input(1)
    const b = input(2)
    const progress: number[] = []
    const raw = await mergeReplayFolderRun([a, b], (state) => progress.push(state.completed))
    expect(raw).toContain(`"TicketID":${big}`)
    expect(raw).toContain(`"score":${negative}`)
    expect(raw).toContain(`"note":["${big}"]`)
    const result = parseReplayJson<{
      instanceId: string
      events: Array<Record<string, unknown>>
      facts: Array<Record<string, unknown>>
    }>(raw)
    expect(result.instanceId).toBe('node-1')
    expect(result.events.map((item) => item.type)).toEqual([
      'stream_start',
      'ticket_add',
      'round_begin',
      'round_begin',
      'ticket_withdraw',
      'ticket_add',
      'round_begin',
      'produce_match',
      'stream_end',
    ])
    expect(result.events.map((item) => item.sequence)).toEqual([1, 2, 3, 4, 5, 6, 7, 8, 9])
    expect(result.events.map((item) => String(item.offsetNs))).toEqual([
      '0',
      '1',
      '6',
      '11',
      '12',
      '13',
      '14',
      '15',
      '16',
    ])
    expect(result.events[4].addSequence).toBe(2)
    expect(
      result.facts.map((item) => [item.order, item.afterSequence, item.addSequence, item.ticketId]),
    ).toEqual([
      [1, 3, 2, big],
      [2, 4, 2, big],
    ])
    expect(progress).toEqual([0, 1, 2])
  })

  it('拒绝承接快照不同、缺清单或分片编号不连续', async () => {
    const a = input(1)
    const b = input(2, true)
    await expect(mergeReplayFolderRun([a, b])).rejects.toThrow('承接票据快照不一致')
    await expect(
      mergeReplayFolderRun([a, { ...b, shard: { ...b.shard, carryIn: undefined } }]),
    ).rejects.toThrow('来源或序号不连续')
    await expect(
      mergeReplayFolderRun([a, { ...b, shard: { ...b.shard, part: 3 } }]),
    ).rejects.toThrow('来源或序号不连续')
  })

  it('合并结果超过 32 MiB 时拒绝提交', async () => {
    const original = input(1)
    const text = (await original.file.text()).replace(
      `"note":["${big}"]`,
      `"note":["${'x'.repeat(32 * 1024 * 1024)}"]`,
    )
    await expect(
      mergeReplayFolderRun([{ ...original, file: new File([text], 'large.json') }]),
    ).rejects.toThrow('超过 32 MiB')
  }, 15000)

  it('取消读取时结束 Worker 并返回取消状态', async () => {
    const item = input(1)
    let terminated = false
    class FakeWorker {
      onmessage?: (event: MessageEvent) => void
      onerror?: (event: ErrorEvent) => void
      onmessageerror?: () => void
      postMessage() {}
      terminate() {
        terminated = true
      }
    }
    vi.stubGlobal('Worker', FakeWorker)
    const controller = new AbortController()
    const result = readReplayFolderRun(
      [item.file],
      { id: 'run', shards: [item.shard] },
      undefined,
      controller.signal,
    )
    controller.abort()
    await expect(result).rejects.toMatchObject({ name: 'AbortError' })
    expect(terminated).toBe(true)
  })
})
