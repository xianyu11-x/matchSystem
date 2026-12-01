import { replayAbsoluteBaseNs, type ReplayFolderProgress } from './replayFolder'
import type { ReplayFolderRunInput } from './replayFolderRuns'
import { rewriteReplayUnsafeIntegers } from './replay'

type ObjectValue = Record<string, unknown>
interface LosslessDocument {
  value: ObjectValue
  marker: string
}

const MAX_TIMELINE_BYTES = 32 * 1024 * 1024
const MAX_OFFSET_NS = (1n << 63n) - 2n

function object(value: unknown, message: string): ObjectValue {
  if (!value || typeof value !== 'object' || Array.isArray(value)) throw new Error(message)
  return value as ObjectValue
}

/** 不用 Number 中转超出安全范围的整数，字符串本身保持原样。 */
function parseLossless(text: string): LosslessDocument {
  let marker = `__matchscope_integer_${Math.random().toString(36).slice(2)}__`
  while (text.includes(marker)) marker += '_'
  const converted = rewriteReplayUnsafeIntegers(
    text,
    (token) => `{${JSON.stringify(marker)}:${JSON.stringify(token)}}`,
  )
  return { value: object(JSON.parse(converted), '时间线不是 JSON 对象。'), marker }
}

function integer(value: unknown, marker: string, message: string): bigint {
  if (typeof value === 'bigint') return value
  if (typeof value === 'number' && Number.isSafeInteger(value)) return BigInt(value)
  if (value && typeof value === 'object' && !Array.isArray(value)) {
    const row = value as ObjectValue
    if (
      Object.keys(row).length === 1 &&
      typeof row[marker] === 'string' &&
      /^-?\d+$/.test(row[marker])
    )
      return BigInt(row[marker])
  }
  throw new Error(message)
}

function restore(value: unknown, marker: string): unknown {
  if (Array.isArray(value)) return value.map((item) => restore(item, marker))
  if (!value || typeof value !== 'object') return value
  const row = value as ObjectValue
  if (
    Object.keys(row).length === 1 &&
    typeof row[marker] === 'string' &&
    /^-?\d+$/.test(row[marker])
  )
    return BigInt(row[marker])
  return Object.fromEntries(Object.entries(row).map(([key, item]) => [key, restore(item, marker)]))
}

/** 自行写出 BigInt 数值，不能用展示用解析器再 JSON.stringify。 */
function stringifyLossless(value: unknown, canonical = false): string {
  if (typeof value === 'bigint') return value.toString()
  if (value === null || typeof value === 'string' || typeof value === 'boolean')
    return JSON.stringify(value)
  if (typeof value === 'number' && Number.isFinite(value)) return JSON.stringify(value)
  if (Array.isArray(value))
    return `[${value.map((item) => stringifyLossless(item, canonical)).join(',')}]`
  if (value && typeof value === 'object') {
    const row = value as ObjectValue
    const keys = Object.keys(row)
    if (canonical) keys.sort()
    return `{${keys.map((key) => `${JSON.stringify(key)}:${stringifyLossless(row[key], canonical)}`).join(',')}}`
  }
  throw new Error('时间线含无法编码的 JSON 值。')
}

function exactIdentity(value: unknown, marker: string): string {
  return stringifyLossless(restore(value, marker), true)
}

function readLogical(value: unknown) {
  const node = object(value, '事件缺少逻辑节点。')
  const rule = object(node.rule, '事件缺少规则身份。')
  if (
    typeof rule.ruleId !== 'string' ||
    !/^[1-9]\d*$/.test(rule.ruleId) ||
    (rule.namespace !== undefined && typeof rule.namespace !== 'string') ||
    typeof node.placementId !== 'string' ||
    !/^[1-9]\d*$/.test(node.placementId)
  )
    throw new Error('事件的逻辑节点身份无效。')
  return JSON.stringify([rule.namespace ?? '', rule.ruleId, node.placementId])
}

function sourceTime(event: ObjectValue, base: bigint, baseText: string, marker: string): bigint {
  if (
    typeof event.baseTime !== 'string' ||
    (event.baseTime !== baseText && replayAbsoluteBaseNs(event.baseTime) !== base)
  )
    throw new Error('分片事件基准时间不一致。')
  const offset = integer(event.offsetNs, marker, '分片事件偏移无效。')
  if (offset < 0n || offset > MAX_OFFSET_NS) throw new Error('分片事件偏移超出可回放范围。')
  return base + offset
}

interface ActiveTicket {
  newAddSequence: number
  snapshot: string
}

/** 逐片重建事件与事实。失败时不输出部分时间线。 */
export async function mergeReplayFolderRun(
  inputs: ReplayFolderRunInput[],
  onProgress?: (progress: ReplayFolderProgress) => void,
): Promise<string> {
  if (!inputs.length) throw new Error('未选择时间线分片。')
  const firstMeta = inputs[0].shard
  if (inputs.length > 1) {
    if (
      !firstMeta.sourceInstanceId ||
      firstMeta.part === undefined ||
      firstMeta.carryIn === undefined
    )
      throw new Error('缺少可信清单和承接票据，无法合并分片。')
    inputs.forEach(({ shard }, index) => {
      if (
        shard.datasetPath !== firstMeta.datasetPath ||
        shard.sourceInstanceId !== firstMeta.sourceInstanceId ||
        shard.part !== firstMeta.part! + index ||
        shard.carryIn === undefined
      )
        throw new Error(`分片来源或序号不连续：${shard.path}`)
    })
  }
  const total = inputs.length
  const totalBytes = inputs.reduce((sum, item) => sum + item.file.size, 0)
  let completedBytes = 0
  onProgress?.({ completed: 0, total, path: '', completedBytes, totalBytes })
  const outputEvents: ObjectValue[] = []
  const outputFacts: ObjectValue[] = []
  const active = new Map<string, ActiveTicket>()
  let outputBase: bigint | undefined
  let outputBaseText = ''
  let outputInstance = ''
  let sourceLogical = ''
  let sourcePhysical = ''
  let sourceRule = ''
  let sourceDescriptors = ''
  let previousEnd: bigint | undefined
  let newRound = 0
  let currentOutputRound = 0
  let currentOutputNow = 0n
  let header: ObjectValue | undefined
  const encoder = new TextEncoder()
  let fixedBytes = 0
  let eventBytes = 0
  let factBytes = 0

  const checkSize = () => {
    const bytes =
      fixedBytes +
      eventBytes +
      factBytes +
      Math.max(0, outputEvents.length - 1) +
      Math.max(0, outputFacts.length - 1)
    if (bytes > MAX_TIMELINE_BYTES)
      throw new Error('合并后的时间线超过 32 MiB 上限，请选择更短的连续分片。')
  }

  const emit = (raw: ObjectValue, marker: string, at: bigint, changes: ObjectValue = {}) => {
    if (outputBase === undefined) throw new Error('缺少流头。')
    const offset = at - outputBase
    if (offset < 0n || offset > MAX_OFFSET_NS) throw new Error('合并后的时间超出可回放范围。')
    const event = object(restore(raw, marker), '事件不是对象。')
    Object.assign(event, {
      instanceId: outputInstance,
      sequence: outputEvents.length + 1,
      baseTime: outputBaseText,
      offsetNs: offset,
      ...changes,
    })
    outputEvents.push(event)
    eventBytes += encoder.encode(stringifyLossless(event)).byteLength
    checkSize()
    return outputEvents.length
  }
  const anchor = (at: bigint, now: bigint) => {
    if (!header) throw new Error('缺少流头。')
    newRound++
    currentOutputRound = newRound
    currentOutputNow = now
    const event: ObjectValue = {
      version: 'match-timeline/v1',
      type: 'round_begin',
      logicalNode: header.logicalNode,
      instanceId: outputInstance,
      sequence: outputEvents.length + 1,
      baseTime: outputBaseText,
      offsetNs: at - outputBase!,
      round: newRound,
      now,
      seedAttempts: 0,
      initialEmpty: false,
    }
    if (header.physicalNodeId !== undefined) event.physicalNodeId = header.physicalNodeId
    if ((event.offsetNs as bigint) < 0n || (event.offsetNs as bigint) > MAX_OFFSET_NS)
      throw new Error('事实锚点超出可回放范围。')
    outputEvents.push(event)
    eventBytes += encoder.encode(stringifyLossless(event)).byteLength
    checkSize()
    return outputEvents.length
  }

  for (let shardIndex = 0; shardIndex < inputs.length; shardIndex++) {
    const { shard, file } = inputs[shardIndex]
    try {
      const rawText = await file.text()
      const { value: doc, marker } = parseLossless(rawText)
      if (
        doc.schemaVersion !== 'match-timeline/v1' ||
        doc.instanceId !== shard.instanceId ||
        !Array.isArray(doc.events) ||
        !doc.events.length ||
        (doc.facts !== undefined && !Array.isArray(doc.facts))
      )
        throw new Error('时间线格式或实例身份无效。')
      const events = doc.events.map((event) => object(event, '事件不是对象。'))
      const first = events[0]
      const last = events[events.length - 1]
      if (
        first.type !== 'stream_start' ||
        first.initialEmpty !== true ||
        integer(first.sequence, marker, '流头序号无效。') !== 1n ||
        integer(first.offsetNs, marker, '流头时间无效。') !== 0n ||
        typeof first.baseTime !== 'string' ||
        first.ruleJson === undefined ||
        last.type !== 'stream_end'
      )
        throw new Error('分片缺少可独立回放的空队列流头或流尾。')
      const base = replayAbsoluteBaseNs(first.baseTime)
      if (base === undefined) throw new Error('分片基准时间无效。')
      const logical = readLogical(first.logicalNode)
      const physical = exactIdentity(first.physicalNodeId ?? 0, marker)
      const rule = exactIdentity(first.ruleJson, marker)
      const descriptors = exactIdentity(first.providerDescriptors ?? null, marker)
      if (shardIndex === 0) {
        outputBase = base
        outputBaseText = first.baseTime
        outputInstance = shard.instanceId
        fixedBytes = encoder.encode(
          `{"schemaVersion":"match-timeline/v1","instanceId":${JSON.stringify(outputInstance)},"events":[],"facts":[]}`,
        ).byteLength
        sourceLogical = logical
        sourcePhysical = physical
        sourceRule = rule
        sourceDescriptors = descriptors
        header = object(restore(first, marker), '流头格式无效。')
      } else if (
        logical !== sourceLogical ||
        physical !== sourcePhysical ||
        rule !== sourceRule ||
        descriptors !== sourceDescriptors
      ) {
        throw new Error('相邻分片的节点、规则或 Provider 不一致。')
      }
      if (previousEnd !== undefined && base < previousEnd)
        throw new Error('相邻分片时间重叠或倒退。')
      if (shard.beginNs !== undefined && BigInt(shard.beginNs) !== base)
        throw new Error('分片起点与扫描清单不一致。')

      const factsAfter = new Map<string, ObjectValue[]>()
      let previousFactAfter = 0n
      for (const [index, item] of ((doc.facts ?? []) as unknown[]).entries()) {
        const fact = object(item, '事实记录不是对象。')
        const after = integer(fact.afterSequence, marker, '事实锚点无效。')
        const add = integer(fact.addSequence, marker, '事实的入池序号无效。')
        if (
          fact.instanceId !== shard.instanceId ||
          integer(fact.order, marker, '事实序号无效。') !== BigInt(index + 1) ||
          after < previousFactAfter ||
          after < add ||
          add < 1n ||
          after > BigInt(events.length)
        )
          throw new Error('事实记录顺序或实例关联无效。')
        previousFactAfter = after
        const key = after.toString()
        const list = factsAfter.get(key) ?? []
        list.push(fact)
        factsAfter.set(key, list)
      }
      const requiredRounds = new Set<string>()
      for (const event of events) {
        if (event.type === 'produce_match' && event.result !== 'no_match') {
          const round = integer(event.round, marker, '匹配调用轮次无效。')
          if (round > 0n) requiredRounds.add(round.toString())
        }
      }
      const carry = new Map(
        (shard.carryIn ?? []).map((item) => [item.shardAddSequence, item.ticketId]),
      )
      const carryPending = new Set(carry.keys())
      if (shardIndex > 0) {
        const expected = new Set(carry.values())
        if (
          expected.size !== carry.size ||
          expected.size !== active.size ||
          [...expected].some((id) => !active.has(id))
        )
          throw new Error('分片承接票据与上一片尾部活跃票据不一致。')
      }
      const localAdds = new Map<string, { sequence: number; ticketId: string }>()
      let previousAt: bigint | undefined
      let originalRound = 0n
      let originalNow = 0n
      for (const [index, event] of events.entries()) {
        const sequence = integer(event.sequence, marker, '事件序号无效。')
        if (
          event.version !== 'match-timeline/v1' ||
          event.instanceId !== shard.instanceId ||
          sequence !== BigInt(index + 1) ||
          readLogical(event.logicalNode) !== sourceLogical ||
          exactIdentity(event.physicalNodeId ?? 0, marker) !== sourcePhysical
        )
          throw new Error(`事件身份或序号不一致：第 ${index + 1} 条。`)
        const at = sourceTime(event, base, first.baseTime, marker)
        if (previousAt !== undefined && at < previousAt) throw new Error('分片事件时间倒退。')
        previousAt = at
        const factItems = factsAfter.get(sequence.toString()) ?? []
        let emitted: number | undefined
        const kind = event.type
        if (index === 0) {
          if (shardIndex === 0) emitted = emit(event, marker, at)
        } else if (kind === 'stream_start') {
          throw new Error('分片包含多个流头。')
        } else if (kind === 'stream_end') {
          if (index !== events.length - 1) throw new Error('分片流尾后仍有事件。')
          if (carryPending.size && shardIndex > 0) throw new Error('分片缺少清单声明的承接票据。')
          if (shardIndex === inputs.length - 1) emitted = emit(event, marker, at)
        } else if (kind === 'ticket_add') {
          const ticket = object(event.ticket, '入池事件缺少票据。')
          const ticketId = integer(ticket.TicketID, marker, '入池票据编号无效。').toString()
          if (ticketId === '0') throw new Error('入池票据编号无效。')
          const declared = shardIndex > 0 ? carry.get(sequence.toString()) : undefined
          if (declared !== undefined) {
            const old = active.get(ticketId)
            if (
              declared !== ticketId ||
              !old ||
              at !== base ||
              old.snapshot !== exactIdentity(ticket, marker)
            )
              throw new Error(`承接票据快照不一致：${ticketId}`)
            carryPending.delete(sequence.toString())
            localAdds.set(sequence.toString(), { sequence: old.newAddSequence, ticketId })
          } else {
            if (shardIndex > 0 && carryPending.size)
              throw new Error('承接票据未在分片起点完整恢复。')
            if (active.has(ticketId)) throw new Error(`票据重复入池：${ticketId}`)
            emitted = emit(event, marker, at)
            active.set(ticketId, {
              newAddSequence: emitted,
              snapshot: exactIdentity(ticket, marker),
            })
            localAdds.set(sequence.toString(), { sequence: emitted, ticketId })
          }
        } else if (kind === 'ticket_remove' || kind === 'ticket_withdraw') {
          if (shardIndex > 0 && carryPending.size) throw new Error('承接票据未在分片起点完整恢复。')
          const ticketId = integer(event.ticketId, marker, '退出票据编号无效。').toString()
          const add = integer(event.addSequence, marker, '退出票据的入池序号无效。').toString()
          const mapped = localAdds.get(add)
          if (
            !mapped ||
            mapped.ticketId !== ticketId ||
            active.get(ticketId)?.newAddSequence !== mapped.sequence
          )
            throw new Error(`退出事件缺少有效入池：${ticketId}`)
          emitted = emit(event, marker, at, { addSequence: mapped.sequence })
          active.delete(ticketId)
        } else if (kind === 'round_begin') {
          if (shardIndex > 0 && carryPending.size) throw new Error('承接票据未在分片起点完整恢复。')
          const round = integer(event.round, marker, '轮次编号无效。')
          if (round !== originalRound + 1n) throw new Error('源轮次不连续。')
          originalRound = round
          originalNow = integer(event.now, marker, '轮次逻辑时间无效。')
          if (requiredRounds.has(round.toString()) || factItems.length) {
            newRound++
            currentOutputRound = newRound
            currentOutputNow = originalNow
            emitted = emit(event, marker, at, { round: newRound })
          }
        } else if (kind === 'produce_match') {
          if (shardIndex > 0 && carryPending.size) throw new Error('承接票据未在分片起点完整恢复。')
          const round = integer(event.round, marker, '匹配轮次无效。')
          const now = integer(event.now, marker, '匹配逻辑时间无效。')
          const unstartedError = round === 0n && now === 0n && event.result === 'error'
          if (!unstartedError && (round !== originalRound || round === 0n || now !== originalNow))
            throw new Error('匹配调用缺少对应轮次或逻辑时间不一致。')
          if (event.result !== 'no_match' && event.result !== 'match' && event.result !== 'error')
            throw new Error('源匹配结果无效。')
          if (event.result !== 'no_match' || (typeof event.error === 'string' && event.error)) {
            if (!unstartedError && (!currentOutputRound || currentOutputNow !== now))
              anchor(at, now)
            emitted = emit(event, marker, at, { round: unstartedError ? 0 : currentOutputRound })
            if (event.result === 'match') {
              if (!Array.isArray(event.matchTicketIds) || !event.matchTicketIds.length)
                throw new Error('源成局缺少成员。')
              const ids = event.matchTicketIds.map((id) =>
                integer(id, marker, '成局票据编号无效。').toString(),
              )
              if (new Set(ids).size !== ids.length || ids.some((id) => !active.has(id)))
                throw new Error('源成局成员不在池或重复。')
              ids.forEach((id) => active.delete(id))
            }
          }
        } else {
          throw new Error(`不支持的源事件：${String(kind)}`)
        }
        if (factItems.length) {
          if (emitted === undefined) {
            const now =
              kind === 'produce_match' || kind === 'round_begin' ? originalNow : at / 1_000_000n
            emitted = anchor(at, now)
          }
          for (const rawFact of factItems) {
            const oldAdd = integer(rawFact.addSequence, marker, '事实入池序号无效。').toString()
            const ticketId = integer(rawFact.ticketId, marker, '事实票据编号无效。').toString()
            const mapped = localAdds.get(oldAdd)
            if (!mapped || mapped.ticketId !== ticketId)
              throw new Error('事实记录缺少对应的入池票据。')
            const fact = object(restore(rawFact, marker), '事实记录格式无效。')
            Object.assign(fact, {
              instanceId: outputInstance,
              order: outputFacts.length + 1,
              afterSequence: emitted,
              addSequence: mapped.sequence,
            })
            outputFacts.push(fact)
            factBytes += encoder.encode(stringifyLossless(fact)).byteLength
            checkSize()
          }
        }
      }
      if (carryPending.size && shardIndex > 0) throw new Error('分片缺少清单声明的承接票据。')
      if (
        previousAt === undefined ||
        (shard.endNs !== undefined && BigInt(shard.endNs) !== previousAt)
      )
        throw new Error('分片终点与扫描清单不一致。')
      previousEnd = previousAt
    } catch (error) {
      throw new Error(`${shard.path}：${error instanceof Error ? error.message : String(error)}`)
    }
    completedBytes += file.size
    onProgress?.({ completed: shardIndex + 1, total, path: shard.path, completedBytes, totalBytes })
  }
  const result = stringifyLossless({
    schemaVersion: 'match-timeline/v1',
    instanceId: outputInstance,
    events: outputEvents,
    facts: outputFacts,
  })
  if (encoder.encode(result).byteLength > MAX_TIMELINE_BYTES)
    throw new Error('合并后的时间线超过 32 MiB 上限，请选择更短的连续分片。')
  return result
}
