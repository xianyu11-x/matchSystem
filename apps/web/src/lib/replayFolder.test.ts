import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  replayAbsoluteBaseNs,
  scanReplayFolder,
  scanReplayFolderSelection,
  type ReplayFolderProgress,
} from './replayFolder'

const logicalNode = { rule: { namespace: 'ns', ruleId: '18446744073709551615' }, placementId: '1' }

function event(
  type: string,
  sequence: number,
  offsetNs: number,
  extra: Record<string, unknown> = {},
) {
  return {
    type,
    sequence,
    logicalNode,
    baseTime: '2026-11-27T11:30:00.000000001+08:00',
    offsetNs,
    ...extra,
  }
}

function timeline(instanceId: string, events: unknown[]): string {
  const withIdentity = events.map((item) => ({ instanceId, ...(item as object) }))
  return JSON.stringify({
    schemaVersion: 'match-timeline/v1',
    instanceId,
    events: withIdentity,
  }).replaceAll('"RAW_BIG_INTEGER"', '18446744073709551615')
}

function input(path: string, fileIndex: number, content: string) {
  return { file: new File([content], path.split('/').at(-1)!), fileIndex, path }
}

afterEach(() => vi.unstubAllGlobals())

describe('目录时间线聚合', () => {
  it('按逻辑节点归组，以纳秒绝对时间交错排序并保留大整数、原分片和唯一序号', async () => {
    const a = input(
      'root/timelines/a.json',
      0,
      timeline('a', [
        event('stream_start', 1, 0),
        event('ticket_add', 2, 5, { ticket: { TicketID: 'RAW_BIG_INTEGER' } }),
        event('round_begin', 3, 8),
        event('produce_match', 4, 9, { result: 'no_match' }),
        event('produce_match', 5, 10, { result: 'match', matchTicketIds: ['RAW_BIG_INTEGER'] }),
        event('stream_end', 6, 20),
      ]),
    )
    const b = input(
      'root/timelines/b.json',
      1,
      timeline('b', [
        event('ticket_add', 1, 0, { baseTime: '2026-11-27T03:30:00.000000005Z' }),
        event('produce_match', 2, 3, {
          baseTime: '2026-11-27T03:30:00.000000005Z',
          result: 'error',
          error: '失败',
        }),
      ]),
    )
    const c = input(
      'root/timelines/c.json',
      2,
      timeline('c', [
        event('ticket_remove', 1, 0, { logicalNode: { ...logicalNode, placementId: '2' } }),
      ]),
    )
    const duplicate = input('root/timelines/copy.json', 3, await a.file.text())
    const broken = input('root/timelines/broken.json', 4, '{broken')
    const manifest = input(
      'root/manifest.json',
      5,
      JSON.stringify({
        timelines: [{ file: 'timelines/b.json', instance_id: 'b', source_instance_id: 'source' }],
      }),
    )
    const progress: ReplayFolderProgress[] = []
    const result = await scanReplayFolderSelection(
      { timelines: [a, b, c, duplicate, broken], manifests: [manifest] },
      (state) => progress.push(state),
    )

    expect(result.groups).toHaveLength(2)
    const group = result.groups.find((item) => item.logicalNode.placementId === '1')!
    expect(group.logicalNode.rule.ruleId).toBe('18446744073709551615')
    expect(group.events.map((item) => item.shardIndex)).toEqual([1, 0, 1, 0])
    expect(group.events.map((item) => item.sequence)).toEqual([1, 2, 3, 4])
    expect(group.events.map((item) => item.sourceSequence)).toEqual([1, 2, 2, 5])
    expect(new Set(group.events.map((item) => item.rowId)).size).toBe(4)
    expect(group.events.map((item) => item.offsetNs)).toEqual(['4', '5', '7', '10'])
    expect(group.events[1].ticket?.TicketID).toBe('18446744073709551615')
    expect(group.events[3].matchTicketIds).toEqual(['18446744073709551615'])
    expect(BigInt(group.endNs!) - BigInt(group.beginNs!)).toBe(20n)
    expect(group.shards.find((item) => item.instanceId === 'b')?.sourceInstanceId).toBe('source')
    expect(group.counts).toEqual({
      events: 8,
      rounds: 1,
      calls: 3,
      matches: 1,
      ticketAdds: 2,
      ticketWithdrawals: 0,
      ticketRemovals: 0,
      errors: 1,
      ignored: 4,
    })
    expect(result.issues).toHaveLength(2)
    expect(result.issues[0].message).toContain('重复')
    expect(progress.at(-1)).toMatchObject({ completed: 5, total: 5 })
    expect(progress.at(-1)?.completedBytes).toBe(progress.at(-1)?.totalBytes)
  })

  it('无可用绝对时间时保留焦点并提示，拒绝节点身份不一致或全部损坏的分片', async () => {
    const missingTime = input(
      'missing.json',
      0,
      timeline('good', [event('ticket_add', 1, 0, { baseTime: 'invalid' })]),
    )
    const mismatch = input(
      'mismatch.json',
      1,
      timeline('bad', [
        event('ticket_add', 1, 0),
        event('ticket_add', 2, 0, { logicalNode: { ...logicalNode, placementId: 'different' } }),
      ]),
    )
    const result = await scanReplayFolderSelection({
      timelines: [missingTime, mismatch],
      manifests: [],
    })
    expect(result.groups).toHaveLength(1)
    expect(result.groups[0].beginNs).toBeUndefined()
    expect(result.groups[0].events[0].absoluteTimeNs).toBeUndefined()
    expect(result.groups[0].events[0].offsetNs).toBeUndefined()
    expect(result.issues.map((item) => item.path)).toEqual(['missing.json', 'mismatch.json'])
    const failed = await scanReplayFolderSelection({ timelines: [mismatch], manifests: [] })
    expect(failed.groups).toEqual([])
    expect(failed.issues).toHaveLength(1)
  })

  it('不接收事件实例身份错误或缺少逻辑节点身份的分片', async () => {
    const wrongInstance = input(
      'wrong.json',
      0,
      timeline('instance-a', [event('ticket_add', 1, 0, { instanceId: 'instance-b' })]),
    )
    const missingNode = input(
      'missing.json',
      1,
      timeline('instance-a', [event('ticket_add', 1, 0, { logicalNode: undefined })]),
    )
    const result = await scanReplayFolderSelection({
      timelines: [wrongInstance, missingNode],
      manifests: [],
    })
    expect(result.groups).toEqual([])
    expect(result.issues.map((item) => item.message)).toEqual([
      '事件实例身份与时间线不一致。',
      '事件缺少逻辑节点身份。',
    ])
  })

  it('正确保留不同时区和 9 位小数的绝对时间', () => {
    expect(replayAbsoluteBaseNs('1970-01-01T08:00:00.123456789+08:00')).toBe(123456789n)
    expect(replayAbsoluteBaseNs('1969-12-31T23:59:59.999999999Z')).toBe(-1n)
    expect(replayAbsoluteBaseNs('2026-01-01T00:00:00')).toBeUndefined()
    expect(replayAbsoluteBaseNs('not-a-time')).toBeUndefined()
    expect(replayAbsoluteBaseNs('2026-02-30T12:00:00Z')).toBeUndefined()
    expect(replayAbsoluteBaseNs('2024-02-29T00:00:00Z')).toBeDefined()
    expect(replayAbsoluteBaseNs('2023-02-29T00:00:00Z')).toBeUndefined()
    expect(replayAbsoluteBaseNs('2026-01-01T24:00:00Z')).toBeUndefined()
  })

  it('父目录同时包含原始与派生数据集时分开统计，同一实例在各数据集中独立去重', async () => {
    const raw = input('root/timelines/a.json', 0, timeline('same', [event('ticket_add', 1, 0)]))
    const derived = input('root/cadence/timelines/a.json', 1, await raw.file.text())
    const nestedWithoutManifest = input('root/other/timelines/a.json', 2, await raw.file.text())
    const rootManifest = input(
      'root/manifest.json',
      3,
      JSON.stringify({
        timelines: [
          { file: 'timelines/a.json', instance_id: 'same' },
          { file: 'cadence/timelines/a.json', instance_id: 'same' },
        ],
      }),
    )
    const derivedManifest = input(
      'root/cadence/manifest.json',
      4,
      JSON.stringify({ timelines: [{ file: 'timelines/a.json', instance_id: 'same' }] }),
    )
    const result = await scanReplayFolderSelection({
      timelines: [raw, derived, nestedWithoutManifest],
      manifests: [derivedManifest, rootManifest],
    })
    expect(result.groups.map((group) => group.datasetPath)).toEqual([
      'root',
      'root/cadence',
      'root/other',
    ])
    expect(result.groups.map((group) => group.counts.ticketAdds)).toEqual([1, 1, 1])
    expect(new Set(result.groups.map((group) => group.key)).size).toBe(3)
    expect(result.issues).toEqual([])
  })

  it('只折叠由清单核实的携带票快照，窗口初始票保留并标识', async () => {
    const shard = input(
      'root/timelines/a.json',
      0,
      timeline('a', [
        event('ticket_add', 1, 0, { ticket: { TicketID: 42 } }),
        event('ticket_add', 2, 1, { ticket: { TicketID: 43 } }),
        event('ticket_add', 3, 2, { ticket: { TicketID: 44 } }),
      ]),
    )
    const manifest = input(
      'root/manifest.json',
      1,
      JSON.stringify({
        schema_version: 'cbt1-cadence-replay-manifest/v1',
        timelines: [
          {
            file: 'timelines/a.json',
            instance_id: 'a',
            source_instance_id: 'source',
            part: 3,
            carry_in: [
              {
                shard_add_sequence: 1,
                ticket_id: 42,
                source_add_sequence: 100,
                source_instance_id: 'source',
              },
              {
                shard_add_sequence: 2,
                ticket_id: 999,
                source_add_sequence: 101,
                source_instance_id: 'source',
              },
            ],
            window_initial: [{ shard_add_sequence: 3, ticket_id: 44 }],
          },
        ],
      }),
    )
    const result = await scanReplayFolderSelection({ timelines: [shard], manifests: [manifest] })
    expect(result.groups[0].events.map((item) => item.sourceSequence)).toEqual([2, 3])
    expect(result.groups[0].events[1].windowInitial).toBe(true)
    expect(result.groups[0].counts).toMatchObject({ events: 3, ticketAdds: 2, ignored: 1 })
    expect(result.groups[0].shards[0]).toMatchObject({
      sourceInstanceId: 'source',
      part: 3,
      carryIn: [
        { shardAddSequence: '1', ticketId: '42', sourceAddSequence: '100' },
        { shardAddSequence: '2', ticketId: '999', sourceAddSequence: '101' },
      ],
    })
    const withoutManifest = await scanReplayFolderSelection({ timelines: [shard], manifests: [] })
    expect(withoutManifest.groups[0].events).toHaveLength(3)
  })

  it('选取目录时排除规则和审计文件，保留文件在原数组中的下标', async () => {
    const files = [
      input('root/rules/rule.json', 0, '{}'),
      input('root/timelines/a.json', 1, timeline('a', [event('ticket_add', 1, 0)])),
      input('root/manifest.json', 2, '{"timelines":[]}'),
      input('root/validation.json', 3, '{}'),
    ].map(({ file, path }) => {
      Object.defineProperty(file, 'webkitRelativePath', { value: path })
      return file
    })
    class FakeWorker {
      onmessage?: (event: MessageEvent) => void
      onerror?: (event: ErrorEvent) => void
      terminate() {}
      postMessage(selection: Parameters<typeof scanReplayFolderSelection>[0]) {
        void scanReplayFolderSelection(selection).then((result) =>
          this.onmessage?.({ data: { type: 'complete', result } } as MessageEvent),
        )
      }
    }
    vi.stubGlobal('Worker', FakeWorker)
    const result = await scanReplayFolder(files)
    expect(result.groups).toHaveLength(1)
    expect(result.groups[0].shards[0].fileIndex).toBe(1)
    expect(result.issues).toEqual([])
  })

  it('同时导入平铺和 timelines 子目录中的分片，按内容忽略无关文件并报告坏分片', async () => {
    const files = [
      input('root/timelines/a.json', 0, timeline('a', [event('ticket_add', 1, 0)])),
      input('root/loose.json', 1, timeline('b', [event('ticket_add', 1, 1)])),
      input('root/derived/loose.json', 2, timeline('c', [event('ticket_add', 1, 2)])),
      input('root/rules/rule.json', 3, '{"schemaVersion":"match-rule/v1"}'),
      input('root/audit.json', 4, '{"counts":{}}'),
      input('root/timelines/broken.json', 5, '{broken'),
      input('root/manifest.json', 6, '{"timelines":[]}'),
    ].map(({ file, path }) => {
      Object.defineProperty(file, 'webkitRelativePath', { value: path })
      return file
    })
    class FakeWorker {
      onmessage?: (event: MessageEvent) => void
      onerror?: (event: ErrorEvent) => void
      terminate() {}
      postMessage(selection: Parameters<typeof scanReplayFolderSelection>[0]) {
        void scanReplayFolderSelection(selection, (progress) => {
          this.onmessage?.({ data: { type: 'progress', progress } } as MessageEvent)
        }).then((result) =>
          this.onmessage?.({ data: { type: 'complete', result } } as MessageEvent),
        )
      }
    }
    vi.stubGlobal('Worker', FakeWorker)
    const progress: ReplayFolderProgress[] = []
    const result = await scanReplayFolder(files, (state) => progress.push(state))
    expect(result.groups.map((group) => group.datasetPath)).toEqual(['root', 'root/derived'])
    expect(result.groups[0].shards.map((shard) => shard.fileIndex)).toEqual([0, 1])
    expect(result.groups[1].shards.map((shard) => shard.fileIndex)).toEqual([2])
    expect(result.issues.map((issue) => issue.path)).toEqual(['root/timelines/broken.json'])
    expect(progress.at(-1)).toMatchObject({ completed: 6, total: 6 })
    expect(progress.at(-1)?.completedBytes).toBe(progress.at(-1)?.totalBytes)
  })
})
