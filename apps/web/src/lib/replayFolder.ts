import { parseReplayJson, readReplayTimeline, type ReplayEvent, type ReplayInteger } from './replay'
import { parseRuleKey } from './ruleIdentity'
import type { ApiRuleKey } from '../types'

export interface ReplayFolderCounts {
  events: number
  rounds: number
  calls: number
  matches: number
  ticketAdds: number
  ticketWithdrawals: number
  ticketRemovals: number
  errors: number
  ignored: number
}

export interface ReplayFolderEvent extends ReplayEvent {
  rowId: string
  sourceSequence: ReplayInteger
  sourceOffsetNs?: ReplayInteger
  absoluteTimeNs?: string
  windowInitial?: boolean
  /** 此下标指向原始文件数组，而不是组内分片数组。 */
  shardIndex: number
}

export interface ReplayFolderShard {
  fileIndex: number
  path: string
  datasetPath: string
  instanceId: string
  sourceInstanceId?: string
  part?: number
  carryIn?: ReplayFolderCarry[]
  eventCount: number
  beginNs?: string
  endNs?: string
}

export interface ReplayFolderCarry {
  ticketId: string
  shardAddSequence: string
  sourceAddSequence: string
}

export interface ReplayFolderGroup {
  key: string
  datasetPath: string
  logicalNode: { rule: ApiRuleKey; placementId: string }
  shards: ReplayFolderShard[]
  events: ReplayFolderEvent[]
  counts: ReplayFolderCounts
  beginNs?: string
  endNs?: string
}

export interface ReplayFolderIssue {
  path: string
  message: string
}

export interface ReplayFolderResult {
  groups: ReplayFolderGroup[]
  issues: ReplayFolderIssue[]
}

export interface ReplayFolderProgress {
  completed: number
  total: number
  path: string
  completedBytes: number
  totalBytes: number
}

interface FolderFile {
  file: File
  fileIndex: number
  path: string
}

interface FolderSelection {
  timelines: FolderFile[]
  manifests: FolderFile[]
}

interface ManifestEntry {
  file?: unknown
  instance_id?: unknown
  source_instance_id?: unknown
  part?: unknown
  carry_in?: unknown
  window_initial?: unknown
}

interface IndexedManifestEntry {
  entry: ManifestEntry
  datasetPath: string
  cadence: boolean
  supportsContinuity: boolean
}

interface WorkingGroup extends Omit<ReplayFolderGroup, 'events'> {
  events: { event: ReplayFolderEvent; order: number }[]
}

type WorkerReply =
  | { type: 'progress'; progress: ReplayFolderProgress }
  | { type: 'complete'; result: ReplayFolderResult }
  | { type: 'error'; message: string }

function emptyCounts(): ReplayFolderCounts {
  return {
    events: 0,
    rounds: 0,
    calls: 0,
    matches: 0,
    ticketAdds: 0,
    ticketWithdrawals: 0,
    ticketRemovals: 0,
    errors: 0,
    ignored: 0,
  }
}

/** 在主线程取得相对路径，因为 File 的非标准目录路径不保证随结构化克隆保留。 */
function selectFolderFiles(files: File[]): FolderSelection {
  const entries = files.map((file, fileIndex) => ({
    file,
    fileIndex,
    path: (file.webkitRelativePath || file.name).replace(/\\/g, '/'),
  }))
  const json = entries.filter(({ path }) => /\.json$/i.test(path))
  return {
    timelines: json.filter(({ path }) => !/(?:^|\/)manifest\.json$/i.test(path)),
    manifests: json.filter(({ path }) => /(?:^|\/)manifest\.json$/i.test(path)),
  }
}

/** 支持 RFC3339 的 1–9 位小数，避免 Date.parse 截断毫秒以下的精度。 */
export function replayAbsoluteBaseNs(value: string): bigint | undefined {
  const match = /^(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d{1,9}))?(Z|[+-]\d\d:\d\d)$/.exec(value)
  if (!match) return undefined
  const year = Number(match[1].slice(0, 4))
  const month = Number(match[1].slice(5, 7))
  const day = Number(match[1].slice(8, 10))
  const hour = Number(match[1].slice(11, 13))
  const minute = Number(match[1].slice(14, 16))
  const second = Number(match[1].slice(17, 19))
  const leap = year % 4 === 0 && (year % 100 !== 0 || year % 400 === 0)
  const days = [31, leap ? 29 : 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31]
  if (
    month < 1 ||
    month > 12 ||
    day < 1 ||
    day > days[month - 1] ||
    hour > 23 ||
    minute > 59 ||
    second > 59
  )
    return undefined
  const milliseconds = Date.parse(`${match[1]}${match[3]}`)
  if (!Number.isSafeInteger(milliseconds)) return undefined
  return BigInt(milliseconds) * 1_000_000n + BigInt((match[2] ?? '').padEnd(9, '0') || '0')
}

function integerNs(value: unknown): bigint | undefined {
  if (typeof value === 'number' && Number.isSafeInteger(value)) return BigInt(value)
  if (typeof value === 'string' && /^-?\d+$/.test(value)) return BigInt(value)
  return undefined
}

function logicalNodeOf(value: unknown): ReplayFolderGroup['logicalNode'] | undefined {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return undefined
  const node = value as { rule?: unknown; placementId?: unknown }
  const rule = parseRuleKey(node.rule)
  if (!rule || typeof node.placementId !== 'string' || !node.placementId) return undefined
  return { rule, placementId: node.placementId }
}

function logicalNodeKey(node: ReplayFolderGroup['logicalNode']): string {
  return JSON.stringify([node.rule.namespace ?? '', String(node.rule.ruleId), node.placementId])
}

function datasetPathForFile(path: string): string {
  const lower = path.toLowerCase()
  if (lower.startsWith('timelines/')) return ''
  const timelineIndex = lower.lastIndexOf('/timelines/')
  if (timelineIndex >= 0) return path.slice(0, timelineIndex)
  return path.includes('/') ? path.slice(0, path.lastIndexOf('/')) : ''
}

/** 非分片目录中的 JSON 按内容识别，规则和审计文件不作为扫描错误。 */
function isLooseTimeline(text: string): boolean {
  try {
    const value: unknown = JSON.parse(text)
    return (
      !!value &&
      typeof value === 'object' &&
      !Array.isArray(value) &&
      (value as { schemaVersion?: unknown }).schemaVersion === 'match-timeline/v1'
    )
  } catch {
    return false
  }
}

function matchesLogicalNode(value: unknown, node: ReplayFolderGroup['logicalNode']): boolean {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return false
  const current = value as {
    rule?: { namespace?: unknown; ruleId?: unknown }
    placementId?: unknown
  }
  if (!current.rule || typeof current.rule !== 'object' || Array.isArray(current.rule)) return false
  const id = current.rule.ruleId
  return (
    (typeof id === 'string' || (typeof id === 'number' && Number.isSafeInteger(id))) &&
    String(id) === String(node.rule.ruleId) &&
    (current.rule.namespace ?? '') === (node.rule.namespace ?? '') &&
    current.placementId === node.placementId
  )
}

function isError(event: ReplayEvent): boolean {
  return (
    event.type === 'error' ||
    event.status === 'error' ||
    event.result === 'error' ||
    (typeof event.error === 'string' && event.error.length > 0)
  )
}

function isMatch(event: ReplayEvent): boolean {
  return (
    event.type === 'produce_match' &&
    (event.result === 'match' ||
      event.result === 'matched' ||
      event.status === 'match' ||
      event.status === 'matched')
  )
}

function countEvent(counts: ReplayFolderCounts, event: ReplayEvent, carryIn = false): boolean {
  counts.events++
  if (carryIn) {
    counts.ignored++
    return false
  }
  if (event.type === 'round_begin') counts.rounds++
  if (event.type === 'produce_match') counts.calls++
  if (event.type === 'ticket_add') counts.ticketAdds++
  if (event.type === 'ticket_withdraw') counts.ticketWithdrawals++
  if (event.type === 'ticket_remove') counts.ticketRemovals++
  if (isMatch(event)) counts.matches++
  if (isError(event)) counts.errors++
  const focus =
    event.type === 'ticket_add' ||
    event.type === 'ticket_withdraw' ||
    event.type === 'ticket_remove' ||
    isMatch(event) ||
    isError(event)
  if (!focus) counts.ignored++
  return focus
}

async function readManifestEntries(manifests: FolderFile[], issues: ReplayFolderIssue[]) {
  const entries = new Map<string, IndexedManifestEntry>()
  for (const manifest of manifests) {
    try {
      const doc = parseReplayJson<{ timelines?: unknown; schema_version?: unknown }>(
        await manifest.file.text(),
      )
      if (!doc || !Array.isArray(doc.timelines)) continue
      const prefix = manifest.path.includes('/')
        ? manifest.path.slice(0, manifest.path.lastIndexOf('/') + 1)
        : ''
      const datasetPath = prefix.endsWith('/') ? prefix.slice(0, -1) : ''
      for (const item of doc.timelines as ManifestEntry[]) {
        if (item && typeof item.file === 'string') {
          const path = prefix + item.file.replace(/\\/g, '/').replace(/^\.\//, '')
          const previous = entries.get(path)
          if (previous && previous.datasetPath.length >= datasetPath.length) continue
          entries.set(path, {
            entry: item,
            datasetPath,
            cadence: doc.schema_version === 'cbt1-cadence-replay-manifest/v1',
            supportsContinuity:
              doc.schema_version === 'cbt1-cadence-replay-manifest/v1' ||
              doc.schema_version === 'cbt1-event-replay-manifest/v1',
          })
        }
      }
    } catch (error) {
      issues.push({
        path: manifest.path,
        message: `清单读取失败：${error instanceof Error ? error.message : String(error)}`,
      })
    }
  }
  return entries
}

function exactUnsigned(value: unknown): string | undefined {
  if (typeof value === 'number')
    return Number.isSafeInteger(value) && value >= 0 ? String(value) : undefined
  return typeof value === 'string' && /^\d+$/.test(value) ? BigInt(value).toString() : undefined
}

function continuityCarry(
  value: unknown,
  sourceInstanceId: string,
): ReplayFolderCarry[] | undefined {
  if (!Array.isArray(value)) return undefined
  const result: ReplayFolderCarry[] = []
  const sequences = new Set<string>()
  const tickets = new Set<string>()
  for (const item of value) {
    if (!item || typeof item !== 'object') return undefined
    const row = item as {
      ticket_id?: unknown
      shard_add_sequence?: unknown
      source_add_sequence?: unknown
      source_instance_id?: unknown
    }
    const ticketId = exactUnsigned(row.ticket_id)
    const shardAddSequence = exactUnsigned(row.shard_add_sequence)
    const sourceAddSequence = exactUnsigned(row.source_add_sequence)
    if (
      !ticketId ||
      ticketId === '0' ||
      !shardAddSequence ||
      shardAddSequence === '0' ||
      !sourceAddSequence ||
      sourceAddSequence === '0' ||
      row.source_instance_id !== sourceInstanceId ||
      sequences.has(shardAddSequence) ||
      tickets.has(ticketId)
    )
      return undefined
    result.push({ ticketId, shardAddSequence, sourceAddSequence })
    sequences.add(shardAddSequence)
    tickets.add(ticketId)
  }
  return result
}

/** 只识别清单中序号和票据均能核对的快照，防止错误隐藏真实入池。 */
function snapshotSequences(value: unknown): Map<string, string | undefined> {
  const result = new Map<string, string | undefined>()
  if (!Array.isArray(value)) return result
  for (const item of value) {
    if (!item || typeof item !== 'object') continue
    const snapshot = item as { shard_add_sequence?: unknown; ticket_id?: unknown }
    const sequence = exactUnsigned(snapshot.shard_add_sequence)
    const ticket = exactUnsigned(snapshot.ticket_id)
    if (!sequence || !ticket) continue
    result.set(sequence, result.has(sequence) ? undefined : ticket)
  }
  return result
}

function isSnapshot(event: ReplayEvent, sequences: Map<string, string | undefined>): boolean {
  if (event.type !== 'ticket_add') return false
  const sequence = exactUnsigned(event.sequence)
  const ticket = exactUnsigned(event.ticketId ?? event.ticket?.ticketId ?? event.ticket?.TicketID)
  return sequence !== undefined && ticket !== undefined && sequences.get(sequence) === ticket
}

/** 单个文件处理完成即丢弃原文和机械事件；只保留焦点事件和可重新读取的文件索引。 */
export async function scanReplayFolderSelection(
  selection: FolderSelection,
  onProgress?: (progress: ReplayFolderProgress) => void,
): Promise<ReplayFolderResult> {
  const groups = new Map<string, WorkingGroup>()
  const instances = new Map<string, string>()
  const issues: ReplayFolderIssue[] = []
  const manifestEntries = await readManifestEntries(selection.manifests, issues)
  const total = selection.timelines.length
  const totalBytes = selection.timelines.reduce((sum, item) => sum + item.file.size, 0)
  let completed = 0
  let completedBytes = 0
  onProgress?.({ completed, total, path: '', completedBytes, totalBytes })

  for (const item of selection.timelines) {
    try {
      const text = await item.file.text()
      if (!/(?:^|\/)timelines\//i.test(item.path) && !isLooseTimeline(text)) continue
      const timeline = readReplayTimeline(text)
      if (!timeline.instanceId) throw new Error('时间线缺少实例身份。')
      const indexed = manifestEntries.get(item.path)
      const datasetPath = indexed?.datasetPath ?? datasetPathForFile(item.path)
      const instanceKey = JSON.stringify([datasetPath, timeline.instanceId])
      const duplicate = instances.get(instanceKey)
      if (duplicate) throw new Error(`实例与 ${duplicate} 重复，已跳过以避免重复统计。`)
      let node: ReplayFolderGroup['logicalNode'] | undefined
      for (const event of timeline.events) {
        if (event.instanceId !== timeline.instanceId)
          throw new Error('事件实例身份与时间线不一致。')
        if (event.logicalNode === undefined) throw new Error('事件缺少逻辑节点身份。')
        if (!node) {
          node = logicalNodeOf(event.logicalNode)
          if (!node) throw new Error('事件的逻辑节点身份无效。')
        } else if (!matchesLogicalNode(event.logicalNode, node)) {
          throw new Error('单个分片包含多个不同的逻辑节点。')
        }
      }
      if (!node) throw new Error('时间线缺少逻辑节点身份。')
      const key = JSON.stringify([
        datasetPath,
        node.rule.namespace ?? '',
        String(node.rule.ruleId),
        node.placementId,
      ])
      let group = groups.get(key)
      if (!group) {
        group = {
          key,
          datasetPath,
          logicalNode: node,
          shards: [],
          events: [],
          counts: emptyCounts(),
        }
        groups.set(key, group)
      }

      const manifest = indexed?.entry
      const trustedCadence = indexed?.cadence && manifest?.instance_id === timeline.instanceId
      const carried = snapshotSequences(trustedCadence ? manifest.carry_in : undefined)
      const initial = snapshotSequences(trustedCadence ? manifest.window_initial : undefined)
      const bases = new Map<string, bigint | undefined>()
      let begin: bigint | undefined
      let end: bigint | undefined
      let undatedFocus = 0
      timeline.events.forEach((event, order) => {
        let absolute: bigint | undefined
        if (typeof event.baseTime === 'string') {
          if (!bases.has(event.baseTime))
            bases.set(event.baseTime, replayAbsoluteBaseNs(event.baseTime))
          const base = bases.get(event.baseTime)
          const offset = integerNs(event.offsetNs)
          if (base !== undefined && offset !== undefined) absolute = base + offset
        }
        if (absolute !== undefined) {
          if (begin === undefined || absolute < begin) begin = absolute
          if (end === undefined || absolute > end) end = absolute
        }
        if (!countEvent(group.counts, event, isSnapshot(event, carried))) return
        if (absolute === undefined) undatedFocus++
        group.events.push({
          order,
          event: {
            ...event,
            rowId: JSON.stringify([item.fileIndex, String(event.sequence), order]),
            sourceSequence: event.sequence,
            sourceOffsetNs: event.offsetNs,
            absoluteTimeNs: absolute?.toString(),
            windowInitial: isSnapshot(event, initial) || undefined,
            shardIndex: item.fileIndex,
          },
        })
      })
      const sourceInstanceId =
        manifest?.instance_id === timeline.instanceId &&
        typeof manifest.source_instance_id === 'string'
          ? manifest.source_instance_id
          : undefined
      const partText = exactUnsigned(manifest?.part)
      const partNumber = partText === undefined ? undefined : Number(partText)
      const part =
        indexed?.supportsContinuity &&
        sourceInstanceId &&
        partNumber !== undefined &&
        Number.isSafeInteger(partNumber) &&
        partNumber > 0
          ? partNumber
          : undefined
      const carryIn =
        part !== undefined && sourceInstanceId
          ? continuityCarry(manifest?.carry_in, sourceInstanceId)
          : undefined
      group.shards.push({
        fileIndex: item.fileIndex,
        path: item.path,
        datasetPath,
        instanceId: timeline.instanceId,
        sourceInstanceId,
        part,
        carryIn,
        eventCount: timeline.events.length,
        beginNs: begin?.toString(),
        endNs: end?.toString(),
      })
      instances.set(instanceKey, item.path)
      if (begin !== undefined && (group.beginNs === undefined || begin < BigInt(group.beginNs)))
        group.beginNs = begin.toString()
      if (end !== undefined && (group.endNs === undefined || end > BigInt(group.endNs)))
        group.endNs = end.toString()
      if (undatedFocus)
        issues.push({
          path: item.path,
          message: `${undatedFocus} 条焦点事件缺少可精确计算的绝对时间。`,
        })
    } catch (error) {
      issues.push({
        path: item.path,
        message: error instanceof Error ? error.message : String(error),
      })
    } finally {
      completed++
      completedBytes += item.file.size
      onProgress?.({ completed, total, path: item.path, completedBytes, totalBytes })
    }
  }

  const result = [...groups.values()].map((group): ReplayFolderGroup => {
    group.events.sort((a, b) => {
      const left = a.event.absoluteTimeNs === undefined ? undefined : BigInt(a.event.absoluteTimeNs)
      const right =
        b.event.absoluteTimeNs === undefined ? undefined : BigInt(b.event.absoluteTimeNs)
      if (left === undefined && right !== undefined) return 1
      if (left !== undefined && right === undefined) return -1
      if (left !== undefined && right !== undefined && left !== right) return left < right ? -1 : 1
      return a.event.shardIndex - b.event.shardIndex || a.order - b.order
    })
    const origin = group.beginNs === undefined ? undefined : BigInt(group.beginNs)
    return {
      ...group,
      events: group.events.map(({ event }, index) => ({
        ...event,
        sequence: index + 1,
        offsetNs:
          origin !== undefined && event.absoluteTimeNs !== undefined
            ? (BigInt(event.absoluteTimeNs) - origin).toString()
            : undefined,
      })),
    }
  })
  return { groups: result, issues }
}

/** 目录文件在 Worker 内逐个读取；取消操作会结束 Worker 并释放当前分片。 */
export async function scanReplayFolder(
  files: File[],
  onProgress?: (progress: ReplayFolderProgress) => void,
  signal?: AbortSignal,
): Promise<ReplayFolderResult> {
  if (signal?.aborted) throw new DOMException('已取消目录扫描。', 'AbortError')
  const selection = selectFolderFiles(files)
  if (!selection.timelines.length) throw new Error('所选文件夹中没有时间线 JSON 文件。')
  return new Promise((resolve, reject) => {
    const worker = new Worker(new URL('./replayFolder.worker.ts', import.meta.url), {
      type: 'module',
    })
    const cleanup = () => {
      signal?.removeEventListener('abort', abort)
      worker.terminate()
    }
    const abort = () => {
      cleanup()
      reject(new DOMException('已取消目录扫描。', 'AbortError'))
    }
    signal?.addEventListener('abort', abort, { once: true })
    worker.onmessage = (message: MessageEvent<WorkerReply>) => {
      if (message.data.type === 'progress') onProgress?.(message.data.progress)
      else if (message.data.type === 'complete') {
        cleanup()
        resolve(message.data.result)
      } else {
        cleanup()
        reject(new Error(message.data.message))
      }
    }
    worker.onerror = (event) => {
      cleanup()
      reject(new Error(event.message || '目录扫描失败。'))
    }
    worker.onmessageerror = () => {
      cleanup()
      reject(new Error('无法读取目录扫描结果。'))
    }
    try {
      worker.postMessage(selection)
    } catch (error) {
      cleanup()
      reject(error)
    }
  })
}
