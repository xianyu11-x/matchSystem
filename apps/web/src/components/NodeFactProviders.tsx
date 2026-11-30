import { useState } from 'react'
import { keyFromSelection } from '../lib/physicalNodes'
import { useLogicalNodeFacts } from '../lib/queries'
import type { ProviderDescriptorSet, ProviderDescriptorSource, TopologyNode } from '../types'

const sourceNames: Record<ProviderDescriptorSource, string> = {
  go: 'Go Provider',
  python: 'Python Provider',
  mixed: '混合：内置派生 + 外部 Provider',
}

export function ProviderDescriptors({ descriptors }: { descriptors: ProviderDescriptorSet }) {
  const entries = (['tick', 'object', 'match'] as const).flatMap((scope) => {
    const descriptor = descriptors[scope]
    return descriptor ? [{ scope, descriptor }] : []
  })
  if (!entries.length) return <p className="field-hint">此节点未声明 Provider 描述。</p>
  return (
    <ul>
      {entries.map(({ scope, descriptor }) => (
        <li key={scope}>
          {scope}：{descriptor.source ? sourceNames[descriptor.source] : '来源未知'} ·{' '}
          {descriptor.id} ({descriptor.version})
        </li>
      ))}
    </ul>
  )
}

export function NodeFactProviders({ node }: { node: TopologyNode }) {
  const [open, setOpen] = useState(false)
  const rule = keyFromSelection(node.ruleKey)
  const metadata = useLogicalNodeFacts(rule, node.placementId, open)
  if (!rule) return null
  return (
    <details onToggle={(event) => setOpen(event.currentTarget.open)}>
      <summary>Fact Provider 来源</summary>
      {open && metadata.isLoading ? <p>正在读取运行时信息…</p> : null}
      {open && metadata.isError ? (
        <p className="form-error">无法读取 Fact Provider 来源。</p>
      ) : null}
      {metadata.data ? (
        <ProviderDescriptors descriptors={metadata.data.providerDescriptors} />
      ) : null}
    </details>
  )
}
