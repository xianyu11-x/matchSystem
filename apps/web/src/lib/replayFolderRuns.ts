import type { ReplayFolderGroup, ReplayFolderProgress, ReplayFolderShard } from './replayFolder'

export interface ReplayFolderRun {
  id: string
  shards: ReplayFolderShard[]
}

export interface ReplayFolderRunInput {
  shard: ReplayFolderShard
  file: File
}

type WorkerReply =
  | { type: 'progress'; progress: ReplayFolderProgress }
  | { type: 'complete'; timelineJson: string }
  | { type: 'error'; message: string }

/** 只有清单证明同源、分片序号连续且时间不倒退时，才提供多片输入。 */
export function getReplayFolderRuns(group: ReplayFolderGroup): ReplayFolderRun[] {
  const proven = new Map<string, ReplayFolderShard[]>()
  const unproven: ReplayFolderShard[] = []
  for (const shard of group.shards) {
    if (
      shard.datasetPath !== group.datasetPath ||
      !shard.sourceInstanceId ||
      !Number.isSafeInteger(shard.part) ||
      (shard.part ?? 0) < 1 ||
      shard.carryIn === undefined ||
      shard.beginNs === undefined ||
      shard.endNs === undefined
    ) {
      unproven.push(shard)
      continue
    }
    const items = proven.get(shard.sourceInstanceId) ?? []
    items.push(shard)
    proven.set(shard.sourceInstanceId, items)
  }
  const runs: ReplayFolderRun[] = []
  const add = (shards: ReplayFolderShard[]) => {
    if (shards.length)
      runs.push({
        id: JSON.stringify([
          group.key,
          shards[0].sourceInstanceId ?? '',
          shards.map((s) => s.fileIndex),
        ]),
        shards,
      })
  }
  for (const shards of proven.values()) {
    const counts = new Map<number, number>()
    for (const shard of shards) counts.set(shard.part!, (counts.get(shard.part!) ?? 0) + 1)
    shards.sort((a, b) => a.part! - b.part! || a.fileIndex - b.fileIndex)
    let current: ReplayFolderShard[] = []
    for (const shard of shards) {
      const previous = current.at(-1)
      const duplicate = counts.get(shard.part!) !== 1
      if (
        duplicate ||
        (previous &&
          (shard.part !== previous.part! + 1 || BigInt(shard.beginNs!) < BigInt(previous.endNs!)))
      ) {
        add(current)
        current = []
      }
      if (duplicate) add([shard])
      else current.push(shard)
    }
    add(current)
  }
  for (const shard of unproven) add([shard])
  return runs
}

/** 在 Worker 内逐片重建连续输入，取消时结束 Worker 并释放当前文件。 */
export async function readReplayFolderRun(
  files: File[],
  run: ReplayFolderRun,
  onProgress?: (progress: ReplayFolderProgress) => void,
  signal?: AbortSignal,
): Promise<string> {
  if (signal?.aborted) throw new DOMException('已取消分片合并。', 'AbortError')
  if (!run.shards.length) throw new Error('未选择时间线分片。')
  const inputs = run.shards.map((shard) => {
    const file = files[shard.fileIndex]
    if (!file) throw new Error(`无法读取分片：${shard.path}`)
    return { shard, file }
  })
  return new Promise((resolve, reject) => {
    const worker = new Worker(new URL('./replayFolderRuns.worker.ts', import.meta.url), {
      type: 'module',
    })
    const cleanup = () => {
      signal?.removeEventListener('abort', abort)
      worker.terminate()
    }
    const abort = () => {
      cleanup()
      reject(new DOMException('已取消分片合并。', 'AbortError'))
    }
    signal?.addEventListener('abort', abort, { once: true })
    worker.onmessage = (message: MessageEvent<WorkerReply>) => {
      if (message.data.type === 'progress') onProgress?.(message.data.progress)
      else if (message.data.type === 'complete') {
        cleanup()
        resolve(message.data.timelineJson)
      } else {
        cleanup()
        reject(new Error(message.data.message))
      }
    }
    worker.onerror = (event) => {
      cleanup()
      reject(new Error(event.message || '合并时间线失败。'))
    }
    worker.onmessageerror = () => {
      cleanup()
      reject(new Error('无法读取合并结果。'))
    }
    try {
      worker.postMessage(inputs)
    } catch (error) {
      cleanup()
      reject(error)
    }
  })
}
