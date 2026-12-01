import { mergeReplayFolderRun } from './replayFolderRunsMerge'

const worker = self as unknown as {
  onmessage: ((event: MessageEvent) => void) | null
  postMessage: (message: unknown) => void
}

worker.onmessage = (message) => {
  void mergeReplayFolderRun(message.data, (progress) => {
    worker.postMessage({ type: 'progress', progress })
  })
    .then((timelineJson) => worker.postMessage({ type: 'complete', timelineJson }))
    .catch((error: unknown) =>
      worker.postMessage({
        type: 'error',
        message: error instanceof Error ? error.message : String(error),
      }),
    )
}
