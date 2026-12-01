import { scanReplayFolderSelection } from './replayFolder'

const worker = self as unknown as {
  onmessage: ((event: MessageEvent) => void) | null
  postMessage: (message: unknown) => void
}

worker.onmessage = (message) => {
  void scanReplayFolderSelection(message.data, (progress) => {
    worker.postMessage({ type: 'progress', progress })
  })
    .then((result) => worker.postMessage({ type: 'complete', result }))
    .catch((error: unknown) =>
      worker.postMessage({
        type: 'error',
        message: error instanceof Error ? error.message : String(error),
      }),
    )
}
