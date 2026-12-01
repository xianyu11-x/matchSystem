import { createElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { expect, it } from 'vitest'
import {
  buildFolderTimelineRows,
  buildReplayTimelineRows,
  EventTimeline,
  formatReplayAbsoluteTime,
  parseReplaySchedule,
  ReplayEventDetail,
} from './Replay'
import type { ReplayEvent } from '../lib/replay'
import type { ReplayFolderEvent } from '../lib/replayFolder'

function textContent(markup: string) {
  return markup.replace(/<[^>]*>/g, ' ').replace(/\s+/g, ' ')
}

it('按原始偏移和顺序映射轮次、调用及穿插的票据事件', () => {
  const events: ReplayEvent[] = [
    { sequence: 1, type: 'round_begin', round: 1, now: 0, offsetNs: 0 },
    {
      sequence: 2,
      type: 'produce_match',
      round: 1,
      now: 0,
      offsetNs: '9007199254740992',
      seedAttempts: 0,
      result: 'no_match',
    },
    {
      sequence: 3,
      type: 'ticket_withdraw',
      offsetNs: '9007199254740992',
      ticket: { TicketID: '18446744073709551615' },
    },
    {
      sequence: 4,
      type: 'produce_match',
      round: 1,
      now: 0,
      offsetNs: '9007199254740993',
      seedAttempts: 2,
      result: 'match',
    },
  ]
  const rows = buildReplayTimelineRows(events)
  expect(rows.map(({ event, call, offsetNs }) => [event.sequence, call, offsetNs])).toEqual([
    [1, undefined, 0],
    [2, 1, '9007199254740992'],
    [3, undefined, '9007199254740992'],
    [4, 2, '9007199254740993'],
  ])
  expect(rows.map((row) => row.kind)).toEqual(events.map((event) => event.type))
  expect(rows[2].label).toContain('票据主动退出 · 票据 18446744073709551615')
  const call = textContent(
    renderToStaticMarkup(createElement(ReplayEventDetail, { row: rows[1], result: false })),
  )
  expect(call).toContain('第 1 轮')
  expect(call).toContain('now=0')
  expect(call).toContain('尝试种子 0')
  expect(call).toContain('+9007199254.740992 ms')
  const withdrawal = textContent(
    renderToStaticMarkup(createElement(ReplayEventDetail, { row: rows[2], result: false })),
  )
  expect(withdrawal).toContain('最近轮次 第 1 轮')
  expect(withdrawal).toContain('票据 18446744073709551615')
})

it('映射全部事件并保留同刻事件各自的身份，缺失时间不伪造偏移', () => {
  const events: ReplayEvent[] = Array.from({ length: 101 }, (_, index) => ({
    sequence: index + 1,
    type: 'ticket_add',
    offsetNs: index === 100 ? undefined : 0,
    ticketId: index + 1,
  }))
  const rows = buildReplayTimelineRows(events)
  expect(rows).toHaveLength(101)
  expect(new Set(rows.map((row) => row.id)).size).toBe(101)
  expect(rows[0].offsetNs).toBe(0)
  expect(rows[99].offsetNs).toBe(0)
  expect(rows[100].offsetNs).toBeUndefined()
  expect(rows[100].label).toContain('票据 101')
  const markup = renderToStaticMarkup(createElement(EventTimeline, { events }))
  expect(markup).not.toContain('aria-label="事件详情"')
  expect(markup).not.toContain('查看完整事件')
})

it('选中结果后按序号对照源规则，保留两侧成员、种子次数及零值', () => {
  const source: ReplayEvent[] = [
    {
      sequence: 3,
      type: 'produce_match',
      round: 1,
      now: 100,
      result: 'match',
      seedAttempts: 2,
      matchTicketIds: ['11', '12'],
    },
  ]
  const events: ReplayEvent[] = [
    {
      sequence: '3',
      type: 'produce_match',
      round: '1',
      now: '100',
      offsetNs: '1000',
      status: 'matched',
      seedAttempts: 0,
      ticketIds: ['9', '10'],
    },
  ]
  const [row] = buildReplayTimelineRows(events, source, true)
  const details = textContent(
    renderToStaticMarkup(createElement(ReplayEventDetail, { row, result: true })),
  )
  expect(row.label).toContain('已成局')
  expect(details).toContain('尝试种子 0')
  expect(details).toContain('执行结果 已成局')
  expect(details).toContain('成员 9, 10')
  expect(details).toContain('源调用：已成局 · 尝试种子 2 · 成员 11, 12')
  expect(details).toContain('查看完整事件')
  expect(details).toContain('查看完整源事件')
})

it('仅折叠明确未成局的匹配调用，源或候选成局及错误始终保留', () => {
  const source: ReplayEvent[] = [
    { sequence: 1, type: 'produce_match', result: 'no_match' },
    { sequence: 2, type: 'produce_match', result: 'match' },
    { sequence: 3, type: 'produce_match', result: 'no_match', error: '源错误' },
    { sequence: 4, type: 'produce_match', result: 'no_match' },
  ]
  const result: ReplayEvent[] = [
    { sequence: 1, type: 'produce_match', status: 'no_match' },
    { sequence: 2, type: 'produce_match', status: 'no_match' },
    { sequence: 3, type: 'produce_match', status: 'no_match' },
    { sequence: 4, type: 'produce_match', status: 'matched' },
    { sequence: 5, type: 'produce_match', status: 'error' },
    { sequence: 6, type: 'produce_match', status: 'unknown' },
  ]
  expect(buildReplayTimelineRows(source).map((row) => row.focus)).toEqual([
    false,
    true,
    true,
    false,
  ])
  expect(buildReplayTimelineRows(result, source, true).map((row) => row.focus)).toEqual([
    false,
    true,
    true,
    true,
    true,
    true,
  ])
})

it('目录事件按绝对纳秒定位并保留来源，格式化保留纳秒精度', () => {
  const events: ReplayFolderEvent[] = [
    {
      sequence: 1,
      type: 'ticket_add',
      ticketId: '99',
      rowId: 'file0-seq7',
      sourceSequence: '7',
      sourceOffsetNs: '123',
      absoluteTimeNs: '1700000000123456789',
      windowInitial: true,
      shardIndex: 0,
    },
    {
      sequence: 2,
      type: 'produce_match',
      result: 'match',
      rowId: 'file1-seq8',
      sourceSequence: '8',
      shardIndex: 1,
    },
  ]
  const rows = buildFolderTimelineRows(events)
  expect(rows.map((row) => [row.id, row.offsetNs, row.folderEvent.shardIndex])).toEqual([
    ['file0-seq7', '1700000000123456789', 0],
    ['file1-seq8', undefined, 1],
  ])
  expect(rows[0].label).toContain('票据 99')
  expect(rows[0].label).toContain('窗口初始票据')
  expect(formatReplayAbsoluteTime(1_700_000_000_123_456_789n)).toMatch(
    /\.123456789 UTC[+-]\d{2}:\d{2}$/,
  )
  expect(formatReplayAbsoluteTime(-1n)).toMatch(/\.999999999 UTC[+-]\d{2}:\d{2}$/)
})

it('节拍结果仅按显式源序号对照，合成调用保留真实轮内调用位置', () => {
  const source: ReplayEvent[] = [
    { sequence: 1, type: 'produce_match', result: 'match', matchTicketIds: ['source'] },
    { sequence: 5, type: 'ticket_add', ticketId: '42' },
  ]
  const result: ReplayEvent[] = [
    { sequence: '1', type: 'produce_match', status: 'matched', callInRound: 9, ticketIds: ['new'] },
    { sequence: '2', type: 'ticket_add', status: 'applied', sourceSequence: '5' },
  ]
  const rows = buildReplayTimelineRows(result, source, true, true)
  expect(rows[0].source).toBeUndefined()
  expect(rows[0].call).toBe(9)
  expect(rows[0].label).toContain('匹配调用 9')
  expect(rows[1].source).toBe(source[1])
  expect(rows[1].label).toContain('票据 42')
  const details = textContent(
    renderToStaticMarkup(createElement(ReplayEventDetail, { row: rows[0], result: true })),
  )
  expect(details).toContain('成员 new')
  expect(details).not.toContain('源调用')
  expect(details).not.toContain('source')
})

it('节拍参数保留可选边界并校验整数、范围及先后顺序', () => {
  const input = { intervalMs: '200', maxCallsPerRound: '10', startOffsetMs: '', endOffsetMs: '' }
  expect(parseReplaySchedule(input).value).toEqual({ intervalMs: 200, maxCallsPerRound: 10 })
  expect(
    parseReplaySchedule({ ...input, startOffsetMs: '0', endOffsetMs: '100' }, 100).value,
  ).toEqual({
    intervalMs: 200,
    maxCallsPerRound: 10,
    startOffsetMs: 0,
    endOffsetMs: 100,
  })
  expect(parseReplaySchedule({ ...input, intervalMs: '0' }).error).toBeTruthy()
  expect(parseReplaySchedule({ ...input, intervalMs: '1.5' }).error).toBeTruthy()
  expect(parseReplaySchedule({ ...input, maxCallsPerRound: '101' }).error).toBeTruthy()
  expect(parseReplaySchedule({ ...input, startOffsetMs: '-1' }).error).toBeTruthy()
  expect(
    parseReplaySchedule({ ...input, startOffsetMs: '101', endOffsetMs: '100' }).error,
  ).toBeTruthy()
  expect(parseReplaySchedule({ ...input, endOffsetMs: '101' }, 100).error).toBeTruthy()
})
