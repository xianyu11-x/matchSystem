import { useEffect, useMemo, useRef, useState } from 'react'
import { ReplayTimelineView, type ReplayTimelineItem } from '../components/ReplayTimelineView'
import { PageHeader, SectionTitle } from '../components/States'
import { ApiError, api, formatApiError, isDemoMode } from '../lib/api'
import { useRuleLibrary, useScenario } from '../lib/queries'
import { ruleIdentity, ruleIdentityLabel } from '../lib/ruleIdentity'
import { saveJsonFile } from '../lib/saveJsonFile'
import {
  scanReplayFolder,
  type ReplayFolderEvent,
  type ReplayFolderGroup,
  type ReplayFolderProgress,
  type ReplayFolderResult,
  type ReplayFolderShard,
} from '../lib/replayFolder'
import {
  getReplayFolderRuns,
  readReplayFolderRun,
  type ReplayFolderRun,
} from '../lib/replayFolderRuns'
import {
  readReplayTimeline,
  replayOffset,
  replayRows,
  type ReplayEvent,
  type ReplayInstance,
  type ReplayResult,
  type ReplaySchedule,
  type ReplayTimeline,
} from '../lib/replay'
import './Replay.css'

const noEvents: ReplayEvent[] = []

function errorText(error: unknown): string {
  const message = formatApiError(error)
  if (!(error instanceof ApiError)) return message
  const envelope = error.details as { error?: { details?: unknown } } | undefined
  const details = envelope?.error?.details
  if (!Array.isArray(details)) return message
  const issues = details.flatMap((item: unknown) => {
    if (!item || typeof item !== 'object') return []
    const issue = item as { path?: string; message?: string; code?: string }
    return issue.message ? [`${issue.path ? `${issue.path}: ` : ''}${issue.message}`] : []
  })
  return [message, ...issues.filter((issue) => !message.includes(issue))].join('\n')
}

function labelForInstance(instance: ReplayInstance): string {
  const logical = instance.logicalNode
  return `规则 ${ruleIdentityLabel(logical.rule)} · 部署 ${logical.placementId} · 物理节点 ${instance.physicalNodeId} · 实例 ${instance.instanceId}`
}

function eventType(type: string): string {
  const names: Record<string, string> = {
    stream_start: '录制开始',
    stream_end: '录制结束',
    ticket_add: '票据加入',
    ticket_withdraw: '票据主动退出',
    ticket_remove: '票据移除',
    round_begin: '轮次开始',
    produce_match: '匹配调用',
  }
  return names[type] ?? type
}

const statusLabels: Record<string, string> = {
  match: '已成局',
  matched: '已成局',
  no_match: '未成局',
  applied: '已执行',
  already_left: '票据已离池',
  error: '执行出错',
}

interface ReplayTimelineRow extends ReplayTimelineItem {
  event: ReplayEvent
  source?: ReplayEvent
  call?: number
  previousRound?: { round: ReplayEvent['round']; now: ReplayEvent['now'] }
}

function eventTicket(event: ReplayEvent, source?: ReplayEvent) {
  return (
    event.ticketId ??
    event.ticket?.ticketId ??
    event.ticket?.TicketID ??
    source?.ticketId ??
    source?.ticket?.ticketId ??
    source?.ticket?.TicketID
  )
}

/** 仅折叠明确未成局的调用；异常、未知状态和任一侧成局都保留。 */
function isFocusEvent(event: ReplayEvent, source?: ReplayEvent): boolean | undefined {
  if (
    event.error ||
    source?.error ||
    event.status === 'error' ||
    event.result === 'error' ||
    source?.status === 'error' ||
    source?.result === 'error'
  )
    return true
  if (event.type !== 'produce_match') return undefined
  if (
    ['match', 'matched'].includes(event.status ?? '') ||
    ['match', 'matched'].includes(event.result ?? '') ||
    ['match', 'matched'].includes(source?.status ?? '') ||
    ['match', 'matched'].includes(source?.result ?? '')
  )
    return true
  return event.status === 'no_match' || event.result === 'no_match' ? false : true
}

/** 原始事件一对一映射到时间轴，序号相同的异常输入也保留独立入口。 */
export function buildReplayTimelineRows(
  events: ReplayEvent[],
  sourceEvents: ReplayEvent[] = noEvents,
  result = false,
  scheduled = false,
): ReplayTimelineRow[] {
  const sources = new Map(sourceEvents.map((event) => [String(event.sequence), event]))
  let previousRound: ReplayTimelineRow['previousRound']
  return replayRows(events).map(({ event, call: recordedCall }, index) => {
    const source =
      result && scheduled
        ? event.sourceSequence === undefined
          ? undefined
          : sources.get(String(event.sourceSequence))
        : sources.get(String(event.sequence))
    const call = result && scheduled ? event.callInRound : recordedCall
    if (event.type === 'round_begin') previousRound = { round: event.round, now: event.now }
    const ticket = eventTicket(event, source)
    const status = result ? event.status : event.result
    const label = [
      `${eventType(event.type)}${call === undefined ? '' : ` ${call}`}`,
      ticket === undefined ? '' : `票据 ${ticket}`,
      (event.type === 'round_begin' || event.type === 'produce_match') && event.round !== undefined
        ? `第 ${event.round} 轮`
        : '',
      status ? (statusLabels[status] ?? status) : '',
    ]
      .filter(Boolean)
      .join(' · ')
    return {
      id: `${String(event.sequence)}-${index}`,
      offsetNs: event.offsetNs,
      kind: event.type,
      label,
      focus: isFocusEvent(event, source),
      event,
      source,
      call,
      previousRound,
    }
  })
}

export function ReplayEventDetail({ row, result }: { row: ReplayTimelineRow; result: boolean }) {
  const { event, source, call, previousRound } = row
  const ticket = eventTicket(event, source)
  const createdAt = event.ticket?.CreatedAt ?? source?.ticket?.CreatedAt
  const isRoundEvent = event.type === 'round_begin' || event.type === 'produce_match'
  const sourceMembers = source?.matchTicketIds ?? event.sourceTicketIds
  return (
    <section className="replay-event-detail" aria-label="事件详情">
      <div className="replay-detail-heading">
        <h3>
          {eventType(event.type)}
          {call === undefined ? '' : ` ${call}`}
        </h3>
        <span>
          序号 {String(event.sequence)}
          {source && event.sourceSequence !== undefined
            ? ` · 源序号 ${String(event.sourceSequence)}`
            : ''}
        </span>
      </div>
      <dl className="replay-detail-fields">
        <div>
          <dt>事件时点</dt>
          <dd>{replayOffset(event.offsetNs)}</dd>
        </div>
        {isRoundEvent && event.round !== undefined ? (
          <div>
            <dt>轮次</dt>
            <dd>第 {event.round} 轮</dd>
          </div>
        ) : previousRound?.round !== undefined ? (
          <div>
            <dt>最近轮次</dt>
            <dd>第 {previousRound.round} 轮</dd>
          </div>
        ) : null}
        {isRoundEvent && event.now !== undefined ? (
          <div>
            <dt>逻辑时间</dt>
            <dd>now={String(event.now)}</dd>
          </div>
        ) : previousRound?.now !== undefined ? (
          <div>
            <dt>最近轮次逻辑时间</dt>
            <dd>now={String(previousRound.now)}</dd>
          </div>
        ) : null}
        {ticket !== undefined ? (
          <div>
            <dt>票据</dt>
            <dd>{String(ticket)}</dd>
          </div>
        ) : null}
        {event.type === 'ticket_add' && createdAt !== undefined ? (
          <div>
            <dt>创建时间</dt>
            <dd>{String(createdAt)}</dd>
          </div>
        ) : null}
        {event.type === 'produce_match' ? (
          <div>
            <dt>尝试种子</dt>
            <dd>{String(event.seedAttempts ?? 0)}</dd>
          </div>
        ) : null}
        {result ? (
          <div>
            <dt>执行结果</dt>
            <dd>{statusLabels[event.status ?? ''] ?? event.status ?? '—'}</dd>
          </div>
        ) : event.result ? (
          <div>
            <dt>源结果</dt>
            <dd>{statusLabels[event.result] ?? event.result}</dd>
          </div>
        ) : null}
        {(result ? event.ticketIds : event.matchTicketIds)?.length ? (
          <div>
            <dt>成员</dt>
            <dd>{(result ? event.ticketIds : event.matchTicketIds)?.join(', ')}</dd>
          </div>
        ) : null}
      </dl>
      {event.error ? <p className="replay-row-error">{event.error}</p> : null}
      {result && event.type === 'produce_match' && (source || sourceMembers?.length) ? (
        <p className="replay-source-result">
          源调用：{statusLabels[source?.result ?? ''] ?? source?.result ?? '—'} · 尝试种子{' '}
          {source?.seedAttempts === undefined ? '—' : String(source.seedAttempts)}
          {sourceMembers?.length ? ` · 成员 ${sourceMembers.join(', ')}` : ''}
        </p>
      ) : null}
      {result && source?.error ? (
        <p className="replay-row-error">源事件错误：{source.error}</p>
      ) : null}
      <details>
        <summary>查看完整事件</summary>
        <pre>{JSON.stringify(event, null, 2)}</pre>
      </details>
      {result && source ? (
        <details>
          <summary>查看完整源事件</summary>
          <pre>{JSON.stringify(source, null, 2)}</pre>
        </details>
      ) : null}
    </section>
  )
}

export function EventTimeline({
  events,
  result = false,
  sourceEvents = noEvents,
  scheduled = false,
  timeBounds,
}: {
  events: ReplayEvent[]
  result?: boolean
  sourceEvents?: ReplayEvent[]
  scheduled?: boolean
  timeBounds?: { minimum: bigint; maximum: bigint }
}) {
  const rows = useMemo(
    () => buildReplayTimelineRows(events, sourceEvents, result, scheduled),
    [events, sourceEvents, result, scheduled],
  )
  const rowsById = useMemo(() => new Map(rows.map((row) => [row.id, row])), [rows])
  return (
    <ReplayTimelineView
      events={rows}
      timeBounds={timeBounds}
      ariaLabel={result ? '回放结果时间轴' : '提取时间线时间轴'}
      renderDetail={(item) => {
        const row = rowsById.get(item.id)
        return row ? <ReplayEventDetail row={row} result={result} /> : null
      }}
    />
  )
}

/** Unix 纳秒保留精度，时间按浏览器所在时区显示。 */
export function formatReplayAbsoluteTime(value: bigint): string {
  let seconds = value / 1_000_000_000n
  let fraction = value % 1_000_000_000n
  if (fraction < 0n) {
    seconds--
    fraction += 1_000_000_000n
  }
  const date = new Date(Number(seconds) * 1000)
  if (!Number.isFinite(date.getTime())) return '—'
  const pad = (part: number) => String(part).padStart(2, '0')
  const subseconds = fraction ? `.${String(fraction).padStart(9, '0').replace(/0+$/, '')}` : ''
  const zoneMinutes = -date.getTimezoneOffset()
  const zone = `${zoneMinutes < 0 ? '-' : '+'}${pad(Math.floor(Math.abs(zoneMinutes) / 60))}:${pad(Math.abs(zoneMinutes) % 60)}`
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}${subseconds} UTC${zone}`
}

function formatReplayAbsoluteTick(value: bigint): string {
  return formatReplayAbsoluteTime(value).replace(/ UTC[+-]\d{2}:\d{2}$/, '')
}

function folderGroupLabel(group: ReplayFolderGroup): string {
  return `规则 ${ruleIdentityLabel(group.logicalNode.rule)} · 部署 ${group.logicalNode.placementId}`
}

function folderShardLabel(shard: ReplayFolderShard): string {
  return `${shard.path} · 实例 ${shard.instanceId}${shard.sourceInstanceId ? ` · 源实例 ${shard.sourceInstanceId}` : ''}`
}

interface FolderTimelineRow extends ReplayTimelineRow {
  folderEvent: ReplayFolderEvent
}

/** 目录只保存焦点事件；完整事件仍以各自的原始分片为准。 */
export function buildFolderTimelineRows(events: ReplayFolderEvent[]): FolderTimelineRow[] {
  return events.map((event) => {
    const ticket = eventTicket(event)
    const label = [
      event.windowInitial ? '窗口初始票据' : eventType(event.type),
      ticket === undefined ? '' : `票据 ${ticket}`,
      event.round === undefined ? '' : `第 ${event.round} 轮`,
      event.result ? (statusLabels[event.result] ?? event.result) : '',
    ]
      .filter(Boolean)
      .join(' · ')
    return {
      id: event.rowId,
      offsetNs: event.absoluteTimeNs,
      kind: event.type,
      label,
      focus: true,
      event,
      folderEvent: event,
    }
  })
}

export function FolderTimeline({
  group,
  onOpenShard,
}: {
  group: ReplayFolderGroup
  onOpenShard: (shard: ReplayFolderShard) => void
}) {
  const rows = useMemo(() => buildFolderTimelineRows(group.events), [group.events])
  const rowsById = useMemo(() => new Map(rows.map((row) => [row.id, row])), [rows])
  const shardsByFile = useMemo(
    () => new Map(group.shards.map((shard) => [shard.fileIndex, shard])),
    [group.shards],
  )
  const bounds = useMemo(
    () =>
      group.beginNs !== undefined && group.endNs !== undefined
        ? { minimum: BigInt(group.beginNs), maximum: BigInt(group.endNs) }
        : undefined,
    [group.beginNs, group.endNs],
  )
  return (
    <ReplayTimelineView
      events={rows}
      ariaLabel="目录聚合时间轴"
      formatTime={formatReplayAbsoluteTime}
      formatTick={formatReplayAbsoluteTick}
      timeAxisLabel="绝对时间"
      timeDescription="横轴按实际时间定位，显示浏览器所在时区。"
      timeBounds={bounds}
      compactOnly
      renderDetail={(item) => {
        const row = rowsById.get(item.id)
        if (!row) return null
        const shard = shardsByFile.get(row.folderEvent.shardIndex)
        const event = {
          ...row.event,
          sequence: row.folderEvent.sourceSequence,
          offsetNs: row.folderEvent.sourceOffsetNs,
        }
        return (
          <div className="replay-folder-event">
            <p className="replay-hint">
              实际时间：
              {row.folderEvent.absoluteTimeNs === undefined
                ? '未知'
                : formatReplayAbsoluteTime(BigInt(row.folderEvent.absoluteTimeNs))}
              {shard ? ` · 分片 ${shard.path}` : ''}
            </p>
            {row.folderEvent.windowInitial ? (
              <p className="replay-hint">这是窗口开始时已经在池中的票据快照。</p>
            ) : null}
            <ReplayEventDetail row={{ ...row, event }} result={false} />
            {shard ? (
              <button
                type="button"
                className="button button-ghost"
                onClick={() => onOpenShard(shard)}
              >
                打开此事件的分片
              </button>
            ) : null}
          </div>
        )
      }}
    />
  )
}

function replayBytes(bytes: number): string {
  return bytes >= 1024 * 1024 * 1024
    ? `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GiB`
    : `${(bytes / (1024 * 1024)).toFixed(1)} MiB`
}

interface ReplayScheduleInput {
  intervalMs: string
  maxCallsPerRound: string
  startOffsetMs: string
  endOffsetMs: string
}

/** 保留输入中的空值，避免向服务端发送与完整时间线不同的默认边界。 */
export function parseReplaySchedule(
  input: ReplayScheduleInput,
  durationMs?: number,
): { value?: ReplaySchedule; error?: string } {
  const integer = (value: string, minimum: number, maximum: number) => {
    if (!/^\d+$/.test(value)) return undefined
    const parsed = Number(value)
    return Number.isSafeInteger(parsed) && parsed >= minimum && parsed <= maximum
      ? parsed
      : undefined
  }
  const intervalMs = integer(input.intervalMs, 1, 86_400_000)
  if (intervalMs === undefined) return { error: '每轮间隔需要是 1–86400000 的整数毫秒。' }
  const maxCallsPerRound = integer(input.maxCallsPerRound, 1, 100)
  if (maxCallsPerRound === undefined) return { error: '每轮最大调用次数需要是 1–100 的整数。' }
  const maxOffsetMs = 9_223_372_036_854
  const startOffsetMs = input.startOffsetMs
    ? integer(input.startOffsetMs, 0, maxOffsetMs)
    : undefined
  const endOffsetMs = input.endOffsetMs ? integer(input.endOffsetMs, 0, maxOffsetMs) : undefined
  if (
    (input.startOffsetMs && startOffsetMs === undefined) ||
    (input.endOffsetMs && endOffsetMs === undefined)
  )
    return { error: '起止偏移需要是 0–9223372036854 的整数毫秒。' }
  if (startOffsetMs !== undefined && endOffsetMs !== undefined && startOffsetMs > endOffsetMs)
    return { error: '开始偏移不能晚于结束偏移。' }
  if (
    durationMs !== undefined &&
    ((startOffsetMs !== undefined && startOffsetMs > durationMs) ||
      (endOffsetMs !== undefined && endOffsetMs > durationMs))
  )
    return { error: `起止偏移不能超过时间线末尾 ${durationMs} 毫秒。` }
  return {
    value: {
      intervalMs,
      maxCallsPerRound,
      ...(startOffsetMs !== undefined ? { startOffsetMs } : {}),
      ...(endOffsetMs !== undefined ? { endOffsetMs } : {}),
    },
  }
}

function replayEventOffset(event: ReplayEvent): bigint | undefined {
  const offset = event.offsetNs
  if (
    (typeof offset === 'number' && Number.isSafeInteger(offset) && offset >= 0) ||
    (typeof offset === 'string' && /^\d+$/.test(offset))
  )
    return BigInt(offset)
  return undefined
}

/** 录制事件按时间排列，末个有效偏移给出范围输入的上界。 */
function replayDurationNs(timeline?: ReplayTimeline): bigint | undefined {
  if (!timeline) return undefined
  for (let index = timeline.events.length - 1; index >= 0; index--) {
    const offset = replayEventOffset(timeline.events[index])
    if (offset !== undefined) return offset
  }
  return undefined
}

export function Replay() {
  const library = useRuleLibrary()
  const scenario = useScenario()
  const [source, setSource] = useState<'live' | 'logs' | 'folder'>('live')
  const [logs, setLogs] = useState('')
  const [fileNames, setFileNames] = useState('')
  const [folderFiles, setFolderFiles] = useState<File[]>([])
  const [folder, setFolder] = useState<ReplayFolderResult>()
  const [folderProgress, setFolderProgress] = useState<ReplayFolderProgress>()
  const [folderScanning, setFolderScanning] = useState(false)
  const [folderMessage, setFolderMessage] = useState<{ text: string; error: boolean }>()
  const [folderGroupKey, setFolderGroupKey] = useState('')
  const [folderShardIndex, setFolderShardIndex] = useState('')
  const [folderRunId, setFolderRunId] = useState('')
  const [folderRunStart, setFolderRunStart] = useState('0')
  const [folderRunEnd, setFolderRunEnd] = useState('0')
  const [folderRunProgress, setFolderRunProgress] = useState<ReplayFolderProgress>()
  const [folderView, setFolderView] = useState<'overview' | 'shard'>('overview')
  const [openFolderShard, setOpenFolderShard] = useState<ReplayFolderShard>()
  const [openFolderRun, setOpenFolderRun] = useState<ReplayFolderRun>()
  const [instances, setInstances] = useState<ReplayInstance[]>([])
  const [instanceId, setInstanceId] = useState('')
  const [timelineJson, setTimelineJson] = useState('')
  const [timeline, setTimeline] = useState<ReplayTimeline>()
  const [targetRuleId, setTargetRuleId] = useState('')
  const [providerId, setProviderId] = useState('')
  const [scheduleMode, setScheduleMode] = useState<'schedule' | 'recorded'>('schedule')
  const [intervalMs, setIntervalMs] = useState('200')
  const [maxCallsPerRound, setMaxCallsPerRound] = useState('10')
  const [startOffsetMs, setStartOffsetMs] = useState('')
  const [endOffsetMs, setEndOffsetMs] = useState('')
  const [result, setResult] = useState<ReplayResult>()
  const [busy, setBusy] = useState(false)
  const [message, setMessage] = useState('')
  const [notice, setNotice] = useState('')
  const requestId = useRef(0)
  const timelineInput = useRef<HTMLInputElement>(null)
  const folderInput = useRef<HTMLInputElement>(null)
  const folderAbort = useRef<AbortController | null>(null)
  const folderRunAbort = useRef<AbortController | null>(null)

  const deployments = useMemo(
    () =>
      (scenario.data?.rules ?? []).filter(
        (rule) => rule.apiRule && ruleIdentity(rule.apiRule) === targetRuleId,
      ),
    [scenario.data?.rules, targetRuleId],
  )
  const selectedInstance = instances.find((instance) => instance.instanceId === instanceId)
  const timelineDurationNs = useMemo(() => replayDurationNs(timeline), [timeline])
  const durationMs = timelineDurationNs === undefined ? undefined : timelineDurationNs / 1_000_000n
  const timelineDurationMs =
    durationMs !== undefined && durationMs <= BigInt(Number.MAX_SAFE_INTEGER)
      ? Number(durationMs)
      : undefined
  const schedule = useMemo(
    () =>
      parseReplaySchedule(
        { intervalMs, maxCallsPerRound, startOffsetMs, endOffsetMs },
        timelineDurationMs,
      ),
    [intervalMs, maxCallsPerRound, startOffsetMs, endOffsetMs, timelineDurationMs],
  )
  const selectedTimeBounds = useMemo(() => {
    if (!result?.schedule || timelineDurationNs === undefined) return undefined
    return {
      minimum: BigInt(result.schedule.startOffsetMs ?? 0) * 1_000_000n,
      maximum:
        result.schedule.endOffsetMs === undefined
          ? timelineDurationNs
          : BigInt(result.schedule.endOffsetMs) * 1_000_000n,
    }
  }, [result?.schedule, timelineDurationNs])
  const displayedSourceEvents = useMemo(() => {
    if (!timeline) return noEvents
    if (
      !selectedTimeBounds ||
      (result?.schedule?.startOffsetMs === undefined && result?.schedule?.endOffsetMs === undefined)
    )
      return timeline.events
    return timeline.events.filter((event) => {
      const offset = replayEventOffset(event)
      return (
        offset !== undefined &&
        offset >= selectedTimeBounds.minimum &&
        offset <= selectedTimeBounds.maximum
      )
    })
  }, [timeline, selectedTimeBounds, result?.schedule])
  const selectedFolderGroup = folder?.groups.find((group) => group.key === folderGroupKey)
  const selectedFolderShard = selectedFolderGroup?.shards.find(
    (shard) => String(shard.fileIndex) === folderShardIndex,
  )
  const folderRuns = useMemo(
    () => (selectedFolderGroup ? getReplayFolderRuns(selectedFolderGroup) : []),
    [selectedFolderGroup],
  )
  const continuousRuns = folderRuns.filter((run) => run.shards.length >= 2)
  const independentShardCount = folderRuns.filter((run) => run.shards.length === 1).length
  const selectedFolderRun = continuousRuns.find((run) => run.id === folderRunId)
  const runStartIndex = Number(folderRunStart)
  const runEndIndex = Number(folderRunEnd)
  const validRunRange =
    !!selectedFolderRun &&
    Number.isInteger(runStartIndex) &&
    Number.isInteger(runEndIndex) &&
    runStartIndex >= 0 &&
    runEndIndex > runStartIndex &&
    runEndIndex < selectedFolderRun.shards.length
  const folderLabelCounts = useMemo(() => {
    const labels = new Map<string, number>()
    for (const group of folder?.groups ?? []) {
      const label = folderGroupLabel(group)
      labels.set(label, (labels.get(label) ?? 0) + 1)
    }
    return labels
  }, [folder])
  const displayFolderGroup = (group: ReplayFolderGroup) => {
    const label = folderGroupLabel(group)
    return (folderLabelCounts.get(label) ?? 0) > 1
      ? `${label} · 数据集 ${group.datasetPath || '所选目录'}`
      : label
  }

  const clearTimeline = () => {
    setTimelineJson('')
    setTimeline(undefined)
    setResult(undefined)
    setMessage('')
    setNotice('')
  }

  const listInstances = async (sourceLogs?: string) => {
    const request = ++requestId.current
    setBusy(true)
    setMessage('')
    setNotice('')
    try {
      const response = await api.extractTimeline(
        sourceLogs === undefined ? {} : { logs: sourceLogs },
      )
      if (request !== requestId.current) return
      setInstances(response.instances ?? [])
      setInstanceId('')
      clearTimeline()
    } catch (error) {
      if (request === requestId.current) {
        setInstances([])
        setMessage(errorText(error))
      }
    } finally {
      if (request === requestId.current) setBusy(false)
    }
  }

  useEffect(() => {
    void listInstances()
    return () => {
      requestId.current++
      const controller = folderAbort.current
      folderAbort.current = null
      controller?.abort()
      const runController = folderRunAbort.current
      folderRunAbort.current = null
      runController?.abort()
    }
  }, [])

  const changeSource = (next: 'live' | 'logs' | 'folder') => {
    requestId.current++
    if (source === 'folder' && next !== 'folder' && folderAbort.current) {
      const controller = folderAbort.current
      folderAbort.current = null
      controller.abort()
      setFolderScanning(false)
      setFolderProgress(undefined)
      setFolderMessage({ text: '切换来源后已取消目录扫描。', error: false })
    }
    setSource(next)
    setInstances([])
    setInstanceId('')
    setFolderView('overview')
    setOpenFolderShard(undefined)
    setOpenFolderRun(undefined)
    clearTimeline()
    if (next === 'live') void listInstances()
    else if (next === 'logs' && logs) void listInstances(logs)
  }

  const loadFolder = async (files: FileList | null) => {
    if (!files?.length) return
    folderAbort.current?.abort()
    const controller = new AbortController()
    folderAbort.current = controller
    const selected = Array.from(files)
    setFolderFiles(selected)
    setFolder(undefined)
    setFolderMessage(undefined)
    setFolderGroupKey('')
    setFolderShardIndex('')
    setFolderRunId('')
    setFolderRunStart('0')
    setFolderRunEnd('0')
    setFolderView('overview')
    setOpenFolderShard(undefined)
    setOpenFolderRun(undefined)
    setFolderScanning(true)
    setFolderProgress({
      completed: 0,
      total: selected.length,
      path: '',
      completedBytes: 0,
      totalBytes: selected.reduce((sum, file) => sum + file.size, 0),
    })
    clearTimeline()
    try {
      const scanned = await scanReplayFolder(
        selected,
        (progress) => {
          if (!controller.signal.aborted) setFolderProgress(progress)
        },
        controller.signal,
      )
      if (controller.signal.aborted) return
      setFolder(scanned)
      setFolderGroupKey(scanned.groups[0]?.key ?? '')
      if (!scanned.groups.length)
        setFolderMessage({ text: '目录中没有可用的时间线分片。请查看扫描问题。', error: true })
    } catch (error) {
      if (!controller.signal.aborted) setFolderMessage({ text: errorText(error), error: true })
    } finally {
      if (folderAbort.current === controller) {
        folderAbort.current = null
        setFolderScanning(false)
      }
    }
  }

  const cancelFolderScan = () => {
    folderAbort.current?.abort()
    setFolderProgress(undefined)
    setFolderMessage({ text: '已取消目录扫描。', error: false })
  }

  const loadLogs = async (files: FileList | null) => {
    if (!files?.length) return
    setBusy(true)
    clearTimeline()
    setInstances([])
    setInstanceId('')
    setLogs('')
    setFileNames('')
    try {
      const selected = Array.from(files)
      const content = (await Promise.all(selected.map((file) => file.text()))).join('\n')
      if (!content.trim()) throw new Error('所选日志为空。')
      setLogs(content)
      setFileNames(selected.map((file) => file.name).join('、'))
      await listInstances(content)
    } catch (error) {
      setMessage(errorText(error))
      setBusy(false)
    }
  }

  const extract = async () => {
    if (!instanceId) return
    setBusy(true)
    clearTimeline()
    try {
      const response = await api.extractTimeline({
        ...(source === 'logs' ? { logs } : {}),
        instanceId,
      })
      if (!response.timelineJson) throw new Error('服务未返回时间线。')
      setTimeline(readReplayTimeline(response.timelineJson))
      setTimelineJson(response.timelineJson)
      setInstances(response.instances ?? instances)
    } catch (error) {
      setMessage(errorText(error))
    } finally {
      setBusy(false)
    }
  }

  const importTimeline = async (file?: File, shard?: ReplayFolderShard) => {
    if (!file) return
    setBusy(true)
    clearTimeline()
    try {
      const raw = await file.text()
      setTimeline(readReplayTimeline(raw))
      setTimelineJson(raw)
      setInstanceId('')
      if (source === 'folder') {
        setFolderView('shard')
        setOpenFolderShard(shard)
        setOpenFolderRun(undefined)
      }
      setNotice(`已载入 ${shard?.path ?? file.name}。回放前会再次校验时间线和目标规则。`)
    } catch (error) {
      setMessage(errorText(error))
    } finally {
      setBusy(false)
      if (timelineInput.current) timelineInput.current.value = ''
    }
  }

  const openShard = (shard: ReplayFolderShard) => {
    if (busy || folderScanning) return
    const file = folderFiles[shard.fileIndex]
    if (!file) {
      setMessage('找不到对应的分片，请重新选择文件夹。')
      return
    }
    setFolderShardIndex(String(shard.fileIndex))
    void importTimeline(file, shard)
  }

  const returnToFolder = () => {
    setFolderView('overview')
    setOpenFolderShard(undefined)
    setOpenFolderRun(undefined)
    clearTimeline()
  }

  const openRun = async () => {
    if (!selectedFolderRun || !validRunRange || busy) return
    const run = {
      ...selectedFolderRun,
      shards: selectedFolderRun.shards.slice(runStartIndex, runEndIndex + 1),
    }
    const controller = new AbortController()
    folderRunAbort.current = controller
    setBusy(true)
    setMessage('')
    setNotice('')
    setResult(undefined)
    setFolderRunProgress({
      completed: 0,
      total: run.shards.length,
      path: '',
      completedBytes: 0,
      totalBytes: run.shards.reduce(
        (sum, shard) => sum + (folderFiles[shard.fileIndex]?.size ?? 0),
        0,
      ),
    })
    try {
      const raw = await readReplayFolderRun(
        folderFiles,
        run,
        (progress) => {
          if (!controller.signal.aborted) setFolderRunProgress(progress)
        },
        controller.signal,
      )
      if (controller.signal.aborted) return
      const loaded = readReplayTimeline(raw)
      setTimeline(loaded)
      setTimelineJson(raw)
      setInstanceId('')
      setFolderView('shard')
      setOpenFolderShard(undefined)
      setOpenFolderRun(run)
      setNotice(`已载入 ${run.shards.length} 个连续分片。回放前会再次校验时间线和目标规则。`)
    } catch (error) {
      if (!controller.signal.aborted) setMessage(errorText(error))
    } finally {
      if (folderRunAbort.current === controller) {
        folderRunAbort.current = null
        setFolderRunProgress(undefined)
        setBusy(false)
      }
    }
  }

  const cancelRunLoad = () => {
    folderRunAbort.current?.abort()
    setNotice('已取消加载连续分片。')
  }

  const exportTimeline = async () => {
    if (!timelineJson) return
    try {
      const safeName = (timeline?.instanceId ?? 'timeline').replace(/[^a-zA-Z0-9._-]+/g, '-')
      const saved = await saveJsonFile(`match-timeline-${safeName}.json`, () => timelineJson)
      if (saved) setNotice(`时间线已保存：${saved}`)
    } catch (error) {
      setMessage(errorText(error))
    }
  }

  const replay = async () => {
    if (!timelineJson || !targetRuleId || (scheduleMode === 'schedule' && !schedule.value)) return
    setBusy(true)
    setMessage('')
    setResult(undefined)
    try {
      const provider = deployments.find((item) => item.placementId === providerId)
      const response = await api.replayTimeline({
        timelineJson,
        targetRuleId,
        ...(scheduleMode === 'schedule' && schedule.value ? { schedule: schedule.value } : {}),
        ...(provider?.apiRule
          ? { providerLogicalNode: { rule: provider.apiRule, placementId: provider.placementId } }
          : {}),
      })
      setResult(response)
    } catch (error) {
      setMessage(errorText(error))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="page-stack replay-page">
      <PageHeader
        eyebrow="SIMULATOR / REPLAY"
        title="匹配时间线回放"
        description="选择具体逻辑节点实例，查看其票据与匹配调用，并用规则库中的规则在隔离节点重放。"
      />
      <section className="panel replay-panel">
        <SectionTitle
          title="1. 选择数据来源"
          detail="日志与时间线按逻辑节点实例区分。目录用于跨分片查看。"
        />
        <div className="replay-body">
          <div className="mode-switch replay-source" role="group" aria-label="日志来源">
            <button
              type="button"
              className={source === 'live' ? 'active' : ''}
              disabled={busy}
              onClick={() => changeSource('live')}
            >
              当前模拟器
            </button>
            <button
              type="button"
              className={source === 'logs' ? 'active' : ''}
              disabled={busy}
              onClick={() => changeSource('logs')}
            >
              上传日志
            </button>
            <button
              type="button"
              className={source === 'folder' ? 'active' : ''}
              disabled={busy}
              onClick={() => changeSource('folder')}
            >
              时间线文件夹
            </button>
          </div>
          {source === 'logs' ? (
            <label className="field-label replay-upload">
              选择录制的 .log、宿主日志或历史 JSONL（UTF-8，可多选，合计不超过 32 MiB）
              <input
                className="text-input"
                type="file"
                multiple
                accept=".log,.json,.jsonl,.txt,application/json,text/plain"
                disabled={busy}
                onChange={(event) => void loadLogs(event.target.files)}
              />
              {fileNames ? <span>{fileNames}</span> : null}
            </label>
          ) : source === 'folder' ? (
            <div className="replay-folder-source">
              <div className="replay-upload">
                <span className="field-label">选择包含时间线 JSON 分片的文件夹</span>
                <div className="replay-folder-picker">
                  <input
                    ref={(input) => {
                      folderInput.current = input
                      if (input) input.webkitdirectory = true
                    }}
                    className="visually-hidden"
                    type="file"
                    multiple
                    aria-label="选择时间线文件夹"
                    disabled={busy || folderScanning}
                    onChange={(event) => {
                      void loadFolder(event.target.files)
                      event.target.value = ''
                    }}
                  />
                  <button
                    type="button"
                    className="button button-ghost"
                    disabled={busy || folderScanning}
                    onClick={() => folderInput.current?.click()}
                  >
                    选择文件夹
                  </button>
                  <span className="replay-hint">
                    {folderFiles.length
                      ? `已选择 ${folderFiles[0].webkitRelativePath?.split('/')[0] || '所选文件夹'}（${folderFiles.length} 个文件）`
                      : '尚未选择文件夹'}
                  </span>
                </div>
                <p className="replay-hint">
                  可选择整个数据目录或其中的 timelines 文件夹。选择包含 manifest.json
                  的数据目录可识别分片承接快照。扫描在后台进行。
                </p>
              </div>
              {folderScanning && folderProgress ? (
                <div className="replay-folder-progress" role="status" aria-live="polite">
                  <div>
                    已扫描 {folderProgress.completed} / {folderProgress.total} 个文件 ·{' '}
                    {replayBytes(folderProgress.completedBytes)} /{' '}
                    {replayBytes(folderProgress.totalBytes)}
                  </div>
                  <progress
                    value={folderProgress.completedBytes}
                    max={folderProgress.totalBytes || 1}
                  />
                  {folderProgress.path ? <span>最近完成：{folderProgress.path}</span> : null}
                  <button type="button" className="button button-ghost" onClick={cancelFolderScan}>
                    取消扫描
                  </button>
                </div>
              ) : null}
              {folderMessage ? (
                <p
                  className={
                    folderMessage.error ? 'replay-message replay-message-error' : 'replay-message'
                  }
                  role={folderMessage.error ? 'alert' : 'status'}
                >
                  {folderMessage.text}
                </p>
              ) : null}
              {folder ? (
                <>
                  <p className="replay-hint">
                    已扫描 {folderProgress?.completed ?? 0} 个文件，找到 {folder.groups.length}{' '}
                    个逻辑节点组、
                    {folder.groups.reduce((count, group) => count + group.shards.length, 0)}{' '}
                    个分片。总览聚合关键事件，可打开单片或经清单确认的连续分片。单份时间线回放上限为
                    32 MiB。
                  </p>
                  {folder.issues.length ? (
                    <details className="replay-folder-issues">
                      <summary>扫描问题：{folder.issues.length} 项</summary>
                      <ul>
                        {folder.issues.map((issue, index) => (
                          <li key={`${issue.path}-${index}`}>
                            {issue.path}：{issue.message}
                          </li>
                        ))}
                      </ul>
                    </details>
                  ) : null}
                  {selectedFolderGroup ? (
                    <>
                      <div className="replay-controls">
                        <label className="field-label replay-grow">
                          逻辑节点 / 规则组
                          <select
                            className="filter-select"
                            value={folderGroupKey}
                            disabled={busy}
                            onChange={(event) => {
                              setFolderGroupKey(event.target.value)
                              setFolderShardIndex('')
                              setFolderRunId('')
                              setFolderRunStart('0')
                              setFolderRunEnd('0')
                              returnToFolder()
                            }}
                          >
                            {folder.groups.map((group) => (
                              <option key={group.key} value={group.key}>
                                {displayFolderGroup(group)} · {group.shards.length} 个分片
                              </option>
                            ))}
                          </select>
                        </label>
                        <label className="field-label replay-grow">
                          选择单个分片回放
                          <select
                            className="filter-select"
                            value={folderShardIndex}
                            disabled={busy}
                            onChange={(event) => setFolderShardIndex(event.target.value)}
                          >
                            <option value="">请选择分片</option>
                            {selectedFolderGroup.shards.map((shard) => (
                              <option key={shard.fileIndex} value={String(shard.fileIndex)}>
                                {folderShardLabel(shard)}
                              </option>
                            ))}
                          </select>
                        </label>
                        <button
                          type="button"
                          className="button button-primary"
                          disabled={busy || !selectedFolderShard}
                          onClick={() => selectedFolderShard && openShard(selectedFolderShard)}
                        >
                          打开分片
                        </button>
                        {folderView === 'shard' ? (
                          <button
                            type="button"
                            className="button button-ghost"
                            disabled={busy}
                            onClick={returnToFolder}
                          >
                            返回目录总览
                          </button>
                        ) : null}
                      </div>
                      <div className="replay-folder-runs">
                        <p className="replay-hint">
                          已识别 {continuousRuns.length} 个连续分片段，{independentShardCount}{' '}
                          个分片独立回放。 连续段加载时会校验边界，并保留首片的初始队列。
                        </p>
                        {continuousRuns.length ? (
                          <div className="replay-controls">
                            <label className="field-label replay-grow">
                              连续分片段
                              <select
                                className="filter-select"
                                value={folderRunId}
                                disabled={busy}
                                onChange={(event) => {
                                  const run = continuousRuns.find(
                                    (item) => item.id === event.target.value,
                                  )
                                  setFolderRunId(event.target.value)
                                  setFolderRunStart('0')
                                  setFolderRunEnd(
                                    String(Math.max(0, (run?.shards.length ?? 1) - 1)),
                                  )
                                }}
                              >
                                <option value="">请选择连续段</option>
                                {continuousRuns.map((run) => (
                                  <option key={run.id} value={run.id}>
                                    源实例{' '}
                                    {run.shards[0].sourceInstanceId ?? run.shards[0].instanceId} ·{' '}
                                    {run.shards.length} 个分片 · {run.shards[0].path} 至{' '}
                                    {run.shards[run.shards.length - 1].path}
                                  </option>
                                ))}
                              </select>
                            </label>
                            {selectedFolderRun ? (
                              <>
                                <label className="field-label replay-grow">
                                  起始分片
                                  <select
                                    className="filter-select"
                                    value={folderRunStart}
                                    disabled={busy}
                                    onChange={(event) => {
                                      const start = Number(event.target.value)
                                      setFolderRunStart(event.target.value)
                                      if (runEndIndex <= start) setFolderRunEnd(String(start + 1))
                                    }}
                                  >
                                    {selectedFolderRun.shards.map((shard, index) => (
                                      <option
                                        key={shard.fileIndex}
                                        value={String(index)}
                                        disabled={index === selectedFolderRun.shards.length - 1}
                                      >
                                        {index + 1}. {folderShardLabel(shard)}
                                      </option>
                                    ))}
                                  </select>
                                </label>
                                <label className="field-label replay-grow">
                                  结束分片
                                  <select
                                    className="filter-select"
                                    value={folderRunEnd}
                                    disabled={busy}
                                    onChange={(event) => setFolderRunEnd(event.target.value)}
                                  >
                                    {selectedFolderRun.shards.map((shard, index) => (
                                      <option
                                        key={shard.fileIndex}
                                        value={String(index)}
                                        disabled={index <= runStartIndex}
                                      >
                                        {index + 1}. {folderShardLabel(shard)}
                                      </option>
                                    ))}
                                  </select>
                                </label>
                              </>
                            ) : null}
                            <button
                              type="button"
                              className="button button-primary"
                              disabled={busy || !validRunRange}
                              onClick={() => void openRun()}
                            >
                              打开连续分片
                            </button>
                          </div>
                        ) : null}
                        {folderRunProgress ? (
                          <div className="replay-folder-progress" role="status" aria-live="polite">
                            <div>
                              已读取 {folderRunProgress.completed} / {folderRunProgress.total}{' '}
                              个分片 · {replayBytes(folderRunProgress.completedBytes)} /{' '}
                              {replayBytes(folderRunProgress.totalBytes)}
                            </div>
                            <progress
                              value={folderRunProgress.completedBytes}
                              max={folderRunProgress.totalBytes || 1}
                            />
                            {folderRunProgress.path ? (
                              <span>最近完成：{folderRunProgress.path}</span>
                            ) : null}
                            <button
                              type="button"
                              className="button button-ghost"
                              onClick={cancelRunLoad}
                            >
                              取消加载
                            </button>
                          </div>
                        ) : null}
                      </div>
                    </>
                  ) : null}
                </>
              ) : null}
            </div>
          ) : (
            <p className="replay-hint">
              读取本次服务启动以来保留的录制数据。缓存达到上限后，较早记录可能被丢弃。
            </p>
          )}
          {source !== 'folder' ? (
            <div className="replay-controls">
              <label className="field-label replay-grow">
                逻辑节点实例
                <select
                  className="filter-select"
                  value={instanceId}
                  disabled={busy || instances.length === 0}
                  onChange={(event) => {
                    setInstanceId(event.target.value)
                    clearTimeline()
                  }}
                >
                  <option value="">{instances.length ? '请选择实例' : '没有可选实例'}</option>
                  {instances.map((instance) => (
                    <option key={instance.instanceId} value={instance.instanceId}>
                      {labelForInstance(instance)} · {instance.eventCount} 条
                    </option>
                  ))}
                </select>
              </label>
              <button
                type="button"
                className="button button-ghost"
                disabled={busy || (source === 'logs' && !logs)}
                onClick={() => void listInstances(source === 'live' ? undefined : logs)}
              >
                刷新实例
              </button>
              <button
                type="button"
                className="button button-primary"
                disabled={busy || !instanceId}
                onClick={() => void extract()}
              >
                提取时间线
              </button>
            </div>
          ) : null}
          {source !== 'folder' && selectedInstance ? (
            <p className="replay-hint">
              序号 {selectedInstance.firstSequence}–{selectedInstance.lastSequence} ·{' '}
              {selectedInstance.replayable ? '可供回放' : '需检查完整性'}
              {selectedInstance.issue ? ` · ${selectedInstance.issue}` : ''}
            </p>
          ) : null}
          <div className="replay-actions">
            <input
              ref={timelineInput}
              className="visually-hidden"
              type="file"
              accept=".json,application/json"
              aria-label="选择时间线 JSON 文件"
              onChange={(event) => void importTimeline(event.target.files?.[0])}
            />
            <button
              type="button"
              className="button button-ghost"
              disabled={busy}
              onClick={() => timelineInput.current?.click()}
            >
              载入时间线文件
            </button>
            <button
              type="button"
              className="button button-ghost"
              disabled={busy || !timelineJson}
              onClick={() => void exportTimeline()}
            >
              保存时间线
            </button>
          </div>
          {isDemoMode ? (
            <p className="replay-hint">演示模式不提供时间线录制和回放，请连接模拟器服务。</p>
          ) : null}
        </div>
      </section>

      <section className="panel replay-panel">
        <SectionTitle
          title="2. 查看时间线"
          detail={
            source === 'folder' && folderView === 'overview' && selectedFolderGroup
              ? `目录总览 · ${displayFolderGroup(selectedFolderGroup)} · ${selectedFolderGroup.shards.length} 个分片`
              : timeline
                ? `实例 ${timeline.instanceId} · ${displayedSourceEvents.length} / ${timeline.events.length} 条事件${selectedTimeBounds ? ' · 按上次回放范围显示' : ''} · 事件时点为相对录制起点的偏移${typeof timeline.events[0]?.baseTime === 'string' ? ` · 起点 ${timeline.events[0].baseTime}` : ''}`
                : '提取或载入时间线后，在这里查看票据与每轮调用。'
          }
        />
        {source === 'folder' && folderView === 'overview' && selectedFolderGroup ? (
          <>
            <div className="replay-body replay-folder-summary">
              <p>
                原始事件 {selectedFolderGroup.counts.events.toLocaleString()} 条 · 轮次{' '}
                {selectedFolderGroup.counts.rounds.toLocaleString()} 次 · 匹配调用{' '}
                {selectedFolderGroup.counts.calls.toLocaleString()} 次 · 成局{' '}
                {selectedFolderGroup.counts.matches.toLocaleString()} 次
              </p>
              <p className="replay-hint">
                已折叠 {selectedFolderGroup.counts.ignored.toLocaleString()}{' '}
                条其他事件（包括机械轮次和未成局调用）。需要查看完整事件时可打开对应分片。
              </p>
              {selectedFolderGroup.beginNs !== undefined &&
              selectedFolderGroup.endNs !== undefined ? (
                <p className="replay-hint">
                  完整时间范围：{formatReplayAbsoluteTime(BigInt(selectedFolderGroup.beginNs))} 至{' '}
                  {formatReplayAbsoluteTime(BigInt(selectedFolderGroup.endNs))}
                </p>
              ) : null}
            </div>
            <FolderTimeline group={selectedFolderGroup} onOpenShard={openShard} />
          </>
        ) : timeline ? (
          <>
            {source === 'folder' && openFolderShard ? (
              <p className="replay-hint replay-open-shard">
                当前分片：{folderShardLabel(openFolderShard)}。仅该实例参与回放。
              </p>
            ) : null}
            {source === 'folder' && openFolderRun ? (
              <p className="replay-hint replay-open-shard">
                当前连续段：{openFolderRun.shards[0].path} 至{' '}
                {openFolderRun.shards[openFolderRun.shards.length - 1].path} ·{' '}
                {openFolderRun.shards.length} 个分片。已保留首片的初始队列。
              </p>
            ) : null}
            <EventTimeline events={displayedSourceEvents} timeBounds={selectedTimeBounds} />
          </>
        ) : (
          <p className="replay-empty">尚未载入时间线。</p>
        )}
      </section>

      <section className="panel replay-panel">
        <SectionTitle
          title="3. 校验并回放"
          detail="选择已保存的规则；提交后校验属性、Fact 和时间线完整性。"
        />
        <div className="replay-body">
          <div className="replay-controls">
            <label className="field-label replay-grow">
              目标规则
              <select
                className="filter-select"
                value={targetRuleId}
                disabled={busy || library.isLoading}
                onChange={(event) => {
                  setTargetRuleId(event.target.value)
                  setProviderId('')
                }}
              >
                <option value="">
                  {library.data?.rules.length ? '请选择规则' : '规则库中没有规则'}
                </option>
                {(library.data?.rules ?? []).map((rule) => (
                  <option key={ruleIdentity(rule.ruleKey)} value={ruleIdentity(rule.ruleKey)}>
                    {ruleIdentityLabel(rule.ruleKey)}
                  </option>
                ))}
              </select>
            </label>
            <label className="field-label replay-grow">
              Fact Provider 来源（可选）
              <select
                className="filter-select"
                value={providerId}
                disabled={busy || !targetRuleId}
                onChange={(event) => {
                  setProviderId(event.target.value)
                }}
              >
                <option value="">不指定部署</option>
                {deployments.map((rule) => (
                  <option key={rule.placementId} value={rule.placementId}>
                    部署 {rule.placementId} · 物理节点 {rule.physicalNodeId ?? '—'}
                  </option>
                ))}
              </select>
            </label>
            <button
              type="button"
              className="button button-primary"
              disabled={
                busy ||
                !timelineJson ||
                !targetRuleId ||
                isDemoMode ||
                (scheduleMode === 'schedule' && !schedule.value)
              }
              onClick={() => void replay()}
            >
              {busy ? '处理中…' : '校验并回放'}
            </button>
          </div>
          <div className="replay-schedule">
            <div className="field-label">回放节奏</div>
            <div className="mode-switch replay-schedule-mode" role="group" aria-label="回放节奏">
              <button
                type="button"
                className={scheduleMode === 'schedule' ? 'active' : ''}
                disabled={busy}
                onClick={() => setScheduleMode('schedule')}
              >
                按节拍模拟
              </button>
              <button
                type="button"
                className={scheduleMode === 'recorded' ? 'active' : ''}
                disabled={busy}
                onClick={() => setScheduleMode('recorded')}
              >
                按源记录
              </button>
            </div>
            {scheduleMode === 'schedule' ? (
              <>
                <div className="replay-controls replay-schedule-fields">
                  <label className="field-label replay-grow">
                    每轮间隔（毫秒）
                    <input
                      className="text-input"
                      type="number"
                      min={1}
                      max={86400000}
                      step={1}
                      value={intervalMs}
                      disabled={busy}
                      onChange={(event) => setIntervalMs(event.target.value)}
                    />
                  </label>
                  <label className="field-label replay-grow">
                    每轮最大调用次数
                    <input
                      className="text-input"
                      type="number"
                      min={1}
                      max={100}
                      step={1}
                      value={maxCallsPerRound}
                      disabled={busy}
                      onChange={(event) => setMaxCallsPerRound(event.target.value)}
                    />
                  </label>
                  <label className="field-label replay-grow">
                    开始偏移（毫秒，可选）
                    <input
                      className="text-input"
                      type="number"
                      min={0}
                      max={timelineDurationMs ?? 9223372036854}
                      step={1}
                      placeholder="从时间线起点"
                      value={startOffsetMs}
                      disabled={busy}
                      onChange={(event) => setStartOffsetMs(event.target.value)}
                    />
                  </label>
                  <label className="field-label replay-grow">
                    结束偏移（毫秒，可选）
                    <input
                      className="text-input"
                      type="number"
                      min={0}
                      max={timelineDurationMs ?? 9223372036854}
                      step={1}
                      placeholder="至时间线末尾"
                      value={endOffsetMs}
                      disabled={busy}
                      onChange={(event) => setEndOffsetMs(event.target.value)}
                    />
                  </label>
                </div>
                <p className="replay-hint">
                  起止偏移相对于当前时间线的起点，留空表示完整时间线。开始前按同一节拍预热并保留队列状态，预热结果不计入所选范围。
                  {timelineDurationMs !== undefined
                    ? ` 当前时间线末尾约为 ${timelineDurationMs.toLocaleString()} 毫秒。`
                    : ''}
                </p>
                {schedule.error ? (
                  <p className="form-error" role="alert">
                    {schedule.error}
                  </p>
                ) : null}
              </>
            ) : (
              <p className="replay-hint">按源时间线记录的轮次和匹配调用执行回放。</p>
            )}
          </div>
          <p className="replay-hint">
            目标规则需要运行时 Fact 时，可选择其现有部署作为 Provider
            配置来源。回放不修改现有节点的等待队列。
          </p>
          {library.isError ? (
            <p className="form-error" role="alert">
              读取规则库失败：{errorText(library.error)}
            </p>
          ) : null}
          {scenario.isError ? (
            <p className="form-error" role="alert">
              读取部署失败：{errorText(scenario.error)}
            </p>
          ) : null}
        </div>
      </section>

      {message ? (
        <p className="replay-message replay-message-error" role="alert">
          {message}
        </p>
      ) : null}
      {notice ? (
        <p className="replay-message" role="status">
          {notice}
        </p>
      ) : null}

      {result ? (
        <section className="panel replay-panel">
          <SectionTitle
            title="回放结果"
            detail={`源实例 ${result.instanceId} · 目标规则 ${result.targetRuleId}${result.schedule ? ` · 每 ${result.schedule.intervalMs} 毫秒一轮 · 每轮最多 ${result.schedule.maxCallsPerRound} 次 · 范围 ${result.schedule.startOffsetMs ?? 0}–${result.schedule.endOffsetMs ?? '末尾'} 毫秒` : ' · 按源记录'}`}
          />
          {result.status === 'interrupted' ? (
            <p className="replay-message replay-message-error" role="alert">
              回放在序号 {result.interruptedAt ?? '未知'} 中断：{result.error ?? '请查看事件详情。'}
              。以下为已执行的部分结果。
            </p>
          ) : (
            <p className="replay-result-status">回放已完成</p>
          )}
          {result.schedule ? (
            <p className="replay-hint replay-result-hint">
              节拍回放展示票据变化、成局和错误。轮次、匹配调用与种子尝试统计包含未成局调用。
            </p>
          ) : null}
          <div className="replay-stats">
            <div>
              <span>轮次</span>
              <strong>{result.rounds}</strong>
            </div>
            <div>
              <span>匹配调用</span>
              <strong>{result.calls}</strong>
            </div>
            <div>
              <span>成局</span>
              <strong>{result.matches}</strong>
            </div>
            <div>
              <span>种子尝试</span>
              <strong>{result.seedAttempts}</strong>
            </div>
          </div>
          <EventTimeline
            events={result.events ?? noEvents}
            result
            sourceEvents={timeline?.events}
            scheduled={result.schedule !== undefined}
            timeBounds={selectedTimeBounds}
          />
        </section>
      ) : null}
    </div>
  )
}
