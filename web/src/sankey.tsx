import { sankey, sankeyLinkHorizontal } from 'd3-sankey'
import { useEffect, useMemo, useRef, useState } from 'react'
import type { Entry } from './api'
import { useApp } from './context'
import { money } from './format'
import { useFitsWindow } from './ui'

type Tone = 'income' | 'fixed' | 'variable' | 'neutral'
interface Node { id: string; name: string; side: 'left' | 'mid' | 'right'; filter?: string }
interface Link { source: string; target: string; value: number; tone: Tone }

export type GroupBy = 'category' | 'person'
const MAX_NODES = 9

/** Key under which an entry is grouped; also used to filter the list. */
export const groupKey = (e: Entry, by: GroupBy) => `${e.kind}:${by}:${(by === 'person' ? e.user_id : e.category_id) ?? 0}`

export function buildFlow(entries: Entry[], by: GroupBy, nameOf: (e: Entry) => string) {
  const income = entries.filter((e) => e.kind === 'income')
  const expense = entries.filter((e) => e.kind === 'expense')
  const total = (list: Entry[]) => list.reduce((n, e) => n + e.amount, 0)
  const sumIn = total(income)
  const sumOut = total(expense)
  const nodes: Node[] = [{ id: 'mid', name: 'Verfügbar', side: 'mid' }]
  const links: Link[] = []

  const grouped = (list: Entry[]) => {
    const groups = [...Map.groupBy(list, (e) => groupKey(e, by))]
      .map(([id, items]) => ({ id, name: nameOf(items[0]), items, filter: id as string | undefined }))
      .sort((a, b) => total(b.items) - total(a.items))
    if (groups.length <= MAX_NODES) return groups
    const rest = groups.splice(MAX_NODES - 1)
    return [...groups, { id: rest[0].id.split(':')[0] + ':rest', name: `${rest.length} weitere`, items: rest.flatMap((g) => g.items), filter: undefined }]
  }
  for (const g of grouped(income)) {
    nodes.push({ id: g.id, name: g.name, side: 'left', filter: g.filter })
    links.push({ source: g.id, target: 'mid', value: total(g.items), tone: 'income' })
  }
  if (sumOut > sumIn) {
    nodes.push({ id: 'gap', name: 'Nicht gedeckt', side: 'left' })
    links.push({ source: 'gap', target: 'mid', value: sumOut - sumIn, tone: 'neutral' })
  }
  for (const g of grouped(expense)) {
    nodes.push({ id: g.id, name: g.name, side: 'right', filter: g.filter })
    const fixed = total(g.items.filter((e) => e.contract_id))
    const variable = total(g.items) - fixed
    if (fixed) links.push({ source: 'mid', target: g.id, value: fixed, tone: 'fixed' })
    if (variable) links.push({ source: 'mid', target: g.id, value: variable, tone: 'variable' })
  }
  if (sumIn > sumOut) {
    nodes.push({ id: 'left', name: 'Übrig', side: 'right' })
    links.push({ source: 'mid', target: 'left', value: sumIn - sumOut, tone: 'neutral' })
  }
  return { nodes, links, sumIn, sumOut }
}

const toneName: Record<Tone, string> = { income: 'Eingänge', fixed: 'Verträge', variable: 'Sonstige Ausgaben', neutral: '' }

export function Sankey({ entries, by, selected, onSelect }: {
  entries: Entry[]
  by: GroupBy
  selected: string | null
  onSelect: (filter: string | null, name: string) => void
}) {
  const { categories, personName } = useApp()
  const box = useRef<HTMLDivElement>(null)
  const [{ width, room }, setSize] = useState({ width: 0, room: 0 })
  const fits = useFitsWindow()
  const [tip, setTip] = useState<{ x: number; y: number; title: string; value: string } | null>(null)

  useEffect(() => {
    const ro = new ResizeObserver(([e]) => setSize({ width: Math.floor(e.contentRect.width), room: Math.floor(e.contentRect.height) }))
    ro.observe(box.current!)
    return () => ro.disconnect()
  }, [])

  const flow = useMemo(
    () =>
      buildFlow(entries, by, (e) =>
        by === 'person' ? personName(e.user_id) : (categories.find((c) => c.id === e.category_id)?.name ?? 'Ohne Kategorie'),
      ),
    [entries, by, categories, personName],
  )

  const GAP = 30 // room for a two-line label per node
  const rows = Math.max(...(['left', 'right'] as const).map((s) => flow.nodes.filter((n) => n.side === s).length))
  // On large screens the chart takes the height that is left, so the page need not scroll.
  const least = Math.max(200, rows * GAP + 46)
  const height = fits ? Math.max(least, room) : Math.max(240, rows * GAP + 150)

  const graph = useMemo(() => {
    if (!width) return null
    return sankey<Node, Link>()
      .nodeId((n) => n.id)
      .nodeWidth(10)
      .nodePadding(GAP)
      .nodeAlign((n) => ({ left: 0, mid: 1, right: 2 })[n.side])
      .nodeSort(null!)
      .linkSort(null!)
      .extent([[0, 16], [width, height - 16]])({
      nodes: flow.nodes.map((n) => ({ ...n })),
      links: flow.links.map((l) => ({ ...l })),
    })
  }, [flow, width, height])

  const path = sankeyLinkHorizontal<Node, Link>()
  const maxChars = Math.max(9, Math.floor((width / 2 - 40) / 8))
  const cut = (s: string) => (s.length > maxChars ? s.slice(0, maxChars - 1) + '…' : s)
  const tones = (['income', 'fixed', 'variable'] as const).filter((t) => flow.links.some((l) => l.tone === t))

  const hover = (title: string, value: number) => ({
    onPointerMove: (e: React.PointerEvent) => {
      if (e.pointerType !== 'mouse') return
      const r = box.current!.getBoundingClientRect()
      setTip({ x: Math.min(e.clientX - r.left, r.width - 170), y: e.clientY - r.top, title, value: money(value) })
    },
    onPointerLeave: () => setTip(null),
  })

  return (
    <div className="sankey-box">
      <div className="sankey" ref={box} style={fits ? { minHeight: least } : { height }}>
        {graph && (
          <svg width={width} height={height} role="group" aria-label={`Geldfluss: ${money(flow.sumIn)} Eingänge, ${money(flow.sumOut)} Ausgänge`}>
            <g fill="none">
              {graph.links.map((l, i) => {
                const s = l.source as Node
                const t = l.target as Node
                const other = s.id === 'mid' ? t : s
                const dim = selected && other.filter !== selected
                return (
                  <path
                    key={i}
                    d={path(l)!}
                    className={`flow tone-${l.tone}${dim ? ' dim' : ''}`}
                    strokeWidth={Math.max(1.5, l.width ?? 0)}
                    {...hover(toneName[l.tone] && s.id === 'mid' ? `${other.name} · ${toneName[l.tone]}` : other.name, l.value)}
                  />
                )
              })}
            </g>
            {graph.nodes.map((n) => {
              const y0 = n.y0!
              const h = Math.max(2, n.y1! - y0)
              const cy = y0 + h / 2
              const tone = n.side === 'left' && n.id !== 'gap' ? 'income' : 'node'
              const click = n.filter ? () => onSelect(selected === n.filter ? null : n.filter!, n.name) : undefined
              return (
                <g
                  key={n.id}
                  className={'sankey-node' + (click ? ' clickable' : '') + (selected && n.filter !== selected && n.side !== 'mid' ? ' dim' : '')}
                  {...(click && {
                    role: 'button',
                    tabIndex: 0,
                    'aria-pressed': selected === n.filter,
                    'aria-label': `${n.name}: ${money(n.value!)}`,
                    onClick: click,
                    onKeyDown: (e: React.KeyboardEvent) => {
                      if (e.key === 'Enter' || e.key === ' ') {
                        e.preventDefault()
                        click()
                      }
                    },
                  })}
                  {...hover(n.name, n.value!)}
                >
                  <rect x={n.x0} y={y0} width={n.x1! - n.x0!} height={h} rx={3} className={`bar tone-${tone}`} />
                  {n.side === 'mid' ? null : (
                    <>
                      <rect
                        x={n.side === 'left' ? n.x0 : n.x1! - width * 0.42}
                        y={Math.min(y0, cy - 20)}
                        width={width * 0.42}
                        height={Math.max(h, 40)}
                        fill="transparent"
                      />
                      <text x={n.side === 'left' ? n.x1! + 8 : n.x0! - 8} y={cy} textAnchor={n.side === 'left' ? 'start' : 'end'}>
                        <tspan dy="-0.15em">{cut(n.name)}</tspan>
                        <tspan className="amount" x={n.side === 'left' ? n.x1! + 8 : n.x0! - 8} dy="1.2em">
                          {money(n.value!, true)}
                        </tspan>
                      </text>
                    </>
                  )}
                </g>
              )
            })}
          </svg>
        )}
        {tip && (
          <div className="tooltip" style={{ left: tip.x + 12, top: tip.y + 12 }}>
            <strong>{tip.value}</strong>
            {tip.title}
          </div>
        )}
      </div>
      <ul className="legend">
        {tones.map((t) => (
          <li key={t}>
            <i className={`tone-${t}`} />
            {toneName[t]}
          </li>
        ))}
      </ul>
    </div>
  )
}
