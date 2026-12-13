import { useEffect, useRef, useState } from 'preact/hooks'
import { createPortal } from 'preact/compat'
import type { Memory, Revision, ValidateBody } from '../types'
import { api } from '../api'
import { useAsync } from '../hooks'
import { refresh, readOnlySession, READ_ONLY_HINT } from '../store'
import { TierBadge } from './TierBadge'
import { MemoryTypeBadge } from './MemoryTypeBadge'
import {
  CONFIDENCE_SEED,
  authorshipLabel,
  citationLabel,
  confidenceState,
  fmtDate,
  fromLabel,
  isAutoTiered,
  isEmbedStuck,
  isPendingEmbed,
  isSeedImportance,
  memoryType,
  promotedFrom,
  relTime,
  validationLabel,
} from '../util'
import { IconClose, IconCopy, IconCheck, IconTrash } from '../icons'

interface Props {
  memory: Memory
  onClose: () => void
  wide?: boolean
  // Read-set provenance beyond memory.namespace (ScoredMemory.from /
  // BriefingItem.from) — omitted for a primary-namespace hit.
  from?: string
  // The namespace the fetch that produced `from` ran under, captured at fetch
  // time by the owning view — NOT the live namespace signal, which can move
  // (selector switch) while this drawer is still open and would silently
  // relabel a stale ancestor hit as "personal" (or vice versa).
  fromNs?: string
}

export function MemoryDrawer({ memory, onClose, wide, from, fromNs }: Props) {
  // Local copy so a write (a verdict, a revert) can replace it with the stored
  // row; a caller that swaps the prop while the drawer is open must not leave
  // the old row showing.
  const [m, setM] = useState(memory)
  useEffect(() => setM(memory), [memory])
  const [copied, setCopied] = useState(false)
  const [armed, setArmed] = useState(false) // delete confirmation (two-click)
  const [deleting, setDeleting] = useState(false)
  const [err, setErr] = useState<string | null>(null)
  const [reassignTo, setReassignTo] = useState('')
  const [reassigning, setReassigning] = useState(false)
  const [reason, setReason] = useState<'outdated' | 'refuted'>('outdated')
  const [judging, setJudging] = useState(false)
  // Revisions: histNonce refetches the list after a write; armedRev is the
  // seq of the entry awaiting its second (confirming) click.
  const [histNonce, setHistNonce] = useState(0)
  const [armedRev, setArmedRev] = useState<number | null>(null)
  const [reverting, setReverting] = useState(false)
  const armTimer = useRef<ReturnType<typeof setTimeout> | null>(null)
  useEffect(() => () => {
    if (armTimer.current) clearTimeout(armTimer.current)
  }, [])
  const hist = useAsync(() => api.history(m.id, m.namespace || undefined), [m.id, histNonce])
  // After a memory swap the previous memory's list stays in hist.data until
  // the refetch lands: show it only when it belongs to the memory shown now.
  const histRevisions = hist.data?.revisions ?? []
  const revisions = histRevisions.every((r) => r.memory_id === m.id) ? histRevisions : []
  // The confirm banner belongs to an armed entry still in the list.
  const armedShown = armedRev !== null && revisions.some((r) => r.seq === armedRev)

  const drawerRef = useRef<HTMLDivElement>(null)
  const closeRef = useRef<HTMLButtonElement>(null)

  const conf = m.confidence != null ? confidenceState(m.confidence) : null

  // Modal behavior: focus the drawer on open, trap Tab inside it, close on
  // Escape, and restore focus to whatever was focused before.
  useEffect(() => {
    const prev = document.activeElement as HTMLElement | null
    // preventScroll: the drawer starts off-screen (translateX(100%)); scrolling to
    // the focused child would jump the page during the slide-in.
    closeRef.current?.focus({ preventScroll: true })

    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        onClose()
        return
      }
      if (e.key !== 'Tab') return
      const root = drawerRef.current
      if (!root) return
      const f = root.querySelectorAll<HTMLElement>(
        'button, [href], input, textarea, [tabindex]:not([tabindex="-1"])',
      )
      if (f.length === 0) return
      const first = f[0]
      const last = f[f.length - 1]
      if (e.shiftKey && document.activeElement === first) {
        e.preventDefault()
        last.focus()
      } else if (!e.shiftKey && document.activeElement === last) {
        e.preventDefault()
        first.focus()
      }
    }
    document.addEventListener('keydown', onKey)
    return () => {
      document.removeEventListener('keydown', onKey)
      prev?.focus?.()
    }
  }, [onClose])

  const copyId = () => {
    Promise.resolve(navigator.clipboard?.writeText(m.id))
      .then(() => {
        setCopied(true)
        setTimeout(() => setCopied(false), 1200)
      })
      .catch(() => setErr('Could not copy to clipboard'))
  }

  const del = async () => {
    if (!armed) {
      setArmed(true)
      setTimeout(() => setArmed(false), 3000)
      return
    }
    setDeleting(true)
    setErr(null)
    try {
      // Scope the delete to the memory's own namespace — in "All namespaces" mode
      // the active namespace is empty and would otherwise hit the wrong namespace.
      await api.remove(m.id, m.namespace || undefined)
      refresh()
      onClose()
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
      setDeleting(false)
      setArmed(false)
    }
  }

  const reassign = async () => {
    const to = reassignTo.trim()
    if (!to) return
    setReassigning(true)
    setErr(null)
    try {
      // Scope to the memory's own namespace (the source) so "All namespaces" mode
      // targets the right record rather than the server default.
      await api.reassignMemory(m.id, to, m.namespace || undefined)
      refresh()
      onClose()
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
      setReassigning(false)
    }
  }

  // reload re-reads the stored row after a write, so the drawer shows the
  // memory as a fresh read returns it.
  const reload = async () => {
    setM(await api.get(m.id, m.namespace || undefined))
    setHistNonce((n) => n + 1)
    refresh()
  }

  const disarmRev = () => {
    if (armTimer.current) clearTimeout(armTimer.current)
    armTimer.current = null
    setArmedRev(null)
  }
  // An arm belongs to one memory's list: a swapped memory must not inherit it.
  useEffect(disarmRev, [m.id])

  // Revert is two-click per entry: the first click arms it for five seconds,
  // a second click on the same entry sends it. Arming another entry disarms
  // the first.
  const revert = async (r: Revision) => {
    if (armedRev !== r.seq) {
      if (armTimer.current) clearTimeout(armTimer.current)
      setArmedRev(r.seq)
      armTimer.current = setTimeout(() => {
        armTimer.current = null
        setArmedRev(null)
      }, 5000)
      return
    }
    disarmRev()
    setReverting(true)
    setErr(null)
    try {
      await api.revert(m.id, { revision: r.seq }, m.namespace || undefined)
      await reload()
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
      // The revision may have been pruned since the list loaded; refetch so a
      // stale entry disappears.
      setHistNonce((n) => n + 1)
    } finally {
      setReverting(false)
    }
  }

  // A verdict: confirm the memory, or mark it invalid with a reason. The
  // reason travels only with "invalid"; the server refuses one on a
  // confirmation.
  const judge = async (body: ValidateBody) => {
    setJudging(true)
    setErr(null)
    try {
      await api.validate(m.id, body, m.namespace || undefined)
      await reload()
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    } finally {
      setJudging(false)
    }
  }

  const metaEntries = m.metadata ? Object.entries(m.metadata) : []

  return createPortal(
    <>
      <div class="scrim" onClick={onClose} />
      <div class={`drawer${wide ? ' wide' : ''}`} role="dialog" aria-modal="true" aria-label="Memory detail" ref={drawerRef}>
        <div class="drawer-head">
          <TierBadge tier={m.tier} />
          <MemoryTypeBadge type={memoryType(m)} />
          {isAutoTiered(m) && (
            <span class="chip" title="Tier chosen by the write-time classifier — worth a glance">
              auto-tiered
            </span>
          )}
          {promotedFrom(m) && (
            <span class="chip" title="Distilled from a frequently-recalled short-term memory">
              promoted
            </span>
          )}
          {m.authorship === 'captured' && (
            <span class="chip" title="Stored by an automatic capture, not saved deliberately">
              captured
            </span>
          )}
          {m.authorship === 'imported' && (
            <span class="chip" title="Imported from another system">
              imported
            </span>
          )}
          {m.validation === 'invalid' && (
            <span class="chip stuck" title="Marked invalid: left out of recall, kept for the record">
              invalid
            </span>
          )}
          {m.validated_at && (
            <span class="chip" title="Confirmed against the current text">
              confirmed
            </span>
          )}
          {isEmbedStuck(m) ? (
            <span class="chip stuck" title="The embedder repair gave up on this memory — it stays keyword-only until the repair sweeper re-arms it or an operator intervenes">
              embed stuck
            </span>
          ) : isPendingEmbed(m) && (
            <span class="chip pending" title="Saved while the embedder was unreachable — keyword search only until the repair worker re-embeds it">
              awaiting embed
            </span>
          )}
          <span class="grow" />
          <button class="icon-btn" aria-label={copied ? 'Copied' : 'Copy ID'} onClick={copyId}>
            {copied ? <IconCheck /> : <IconCopy />}
          </button>
          <button
            class={`icon-btn ${armed ? 'danger-on' : ''}`}
            aria-label={armed ? 'Confirm delete' : 'Forget memory'}
            title={readOnlySession.value ? READ_ONLY_HINT : undefined}
            onClick={del}
            disabled={deleting || readOnlySession.value}
          >
            <IconTrash />
          </button>
          <button class="icon-btn" aria-label="Close" onClick={onClose} ref={closeRef}>
            <IconClose />
          </button>
        </div>
        <div class="drawer-body">
          {err && <div class="banner err" role="alert">{err}</div>}
          {armed && !err && (
            <div class="banner err" role="status">
              Click the trash again to permanently forget this memory.
            </div>
          )}

          {m.summary && (
            <>
              <h4>Summary</h4>
              <div class="prose">{m.summary}</div>
            </>
          )}

          <h4>Content</h4>
          <div class="prose">{m.content}</div>

          {m.tags && m.tags.length > 0 && (
            <>
              <h4>Tags</h4>
              <div class="tags">
                {m.tags.map((t) => (
                  <span class="chip" key={t}>
                    #{t}
                  </span>
                ))}
              </div>
            </>
          )}

          {m.citations && m.citations.length > 0 && (
            <>
              <h4>Citations</h4>
              <div style={{ display: 'grid', gap: '10px' }}>
                {m.citations.map((c, i) => (
                  <div key={i}>
                    <span class="mono">{citationLabel(c)}</span>
                    {c.symbol && (
                      <span class="mono" style={{ color: 'var(--muted)' }}>
                        {' '}
                        {c.symbol}
                      </span>
                    )}
                    {c.quote && (
                      <div class="prose mono" style={{ marginTop: '6px' }}>
                        {c.quote}
                      </div>
                    )}
                  </div>
                ))}
              </div>
            </>
          )}

          <h4>Attributes</h4>
          <div class="kv">
            <span class="key">id</span>
            <span class="val">{m.id}</span>
            <span class="key">namespace</span>
            <span class="val">{m.namespace}</span>
            <span class="key">authorship</span>
            <span class="val">{authorshipLabel(m)}</span>
            <span class="key">validation</span>
            <span class="val">{validationLabel(m)}</span>
            {m.validated_at && (
              <>
                <span class="key">validated</span>
                <span class="val">
                  {fmtDate(m.validated_at)} · {relTime(m.validated_at)}
                </span>
              </>
            )}
            {from && (
              <>
                <span class="key">in scope via</span>
                <span class="val">{fromLabel(from, fromNs ?? '')}</span>
              </>
            )}
            <span class="key">importance</span>
            <span
              class="val"
              title={isSeedImportance(m) ? `the ${m.tier}-tier default` : undefined}
            >
              {(m.importance ?? 0).toFixed(3)}
              {isSeedImportance(m) ? ' · tier default' : ''}
            </span>
            {m.confidence != null && (
              <>
                <span class="key">confidence</span>
                <span
                  class="val"
                  title={`Seeded at ${CONFIDENCE_SEED.toFixed(2)}; grows each time the fact is re-observed, decays when unused`}
                >
                  {m.confidence.toFixed(2)}
                  {conf === 'corroborated' ? ' · corroborated' : conf === 'seed' ? ' · seed' : ''}
                </span>
              </>
            )}
            <span class="key">access_count</span>
            <span class="val">{m.access_count}</span>
            <span class="key">created</span>
            <span class="val">{fmtDate(m.created_at)}</span>
            <span class="key">updated</span>
            <span class="val">{fmtDate(m.updated_at)}</span>
            <span class="key">last_seen</span>
            <span class="val">
              {fmtDate(m.last_accessed_at)} · {relTime(m.last_accessed_at)}
            </span>
            <span class="key">expires</span>
            <span class="val">{m.expires_at ? fmtDate(m.expires_at) : 'never'}</span>
            {m.superseded_by && (
              <>
                <span class="key">superseded_by</span>
                <span class="val">{m.superseded_by}</span>
              </>
            )}
            {promotedFrom(m) && (
              <>
                <span class="key">promoted_from</span>
                <span class="val">{promotedFrom(m)}</span>
              </>
            )}
            {m.valid_to && (
              <>
                <span class="key">valid</span>
                <span class="val">
                  {m.valid_from ? fmtDate(m.valid_from) : '—'} → {fmtDate(m.valid_to)}
                </span>
              </>
            )}
          </div>

          <h4>Verdict</h4>
          <div class="hint" style={{ marginBottom: '8px' }}>
            Confirm that this memory is still right, or mark it invalid so recall stops returning it. An invalid
            memory is kept and can be reopened.
          </div>
          <div style={{ display: 'flex', gap: '8px' }}>
            <button
              class="btn"
              style={{ whiteSpace: 'nowrap' }}
              onClick={() => judge({ verdict: 'confirmed' })}
              title={readOnlySession.value ? READ_ONLY_HINT : undefined}
              disabled={judging || readOnlySession.value}
            >
              {m.validation === 'invalid' ? 'Confirm and reopen' : 'Confirm'}
            </button>
            <select
              class="select"
              aria-label="Reason"
              style={{ flex: 1, minWidth: 0 }}
              value={reason}
              onChange={(e) => setReason((e.target as HTMLSelectElement).value as 'outdated' | 'refuted')}
              title={readOnlySession.value ? READ_ONLY_HINT : undefined}
              disabled={judging || readOnlySession.value}
            >
              <option value="outdated">outdated</option>
              <option value="refuted">refuted</option>
            </select>
            <button
              class="btn"
              style={{ whiteSpace: 'nowrap' }}
              onClick={() => judge({ verdict: 'invalid', reason })}
              title={readOnlySession.value ? READ_ONLY_HINT : undefined}
              disabled={judging || m.validation === 'invalid' || readOnlySession.value}
            >
              Mark invalid
            </button>
          </div>

          <h4>Revisions</h4>
          {hist.error && (
            <div class="hint" style={{ marginBottom: '8px' }}>
              Could not load revisions: {hist.error}
            </div>
          )}
          {!hist.error && !hist.loading && revisions.length === 0 && (
            <div class="hint">No earlier versions. A revision is saved when the content or summary changes.</div>
          )}
          {armedShown && (
            <div class="banner warn" role="status">
              Reverting replaces this memory's content, summary, tags, importance and citations with this revision.
              The current text is saved as a new revision. Click Confirm revert to continue.
            </div>
          )}
          {revisions.length > 0 && (
            <div style={{ display: 'grid', gap: '12px' }}>
              {revisions.map((r) => (
                <div key={r.seq}>
                  <div style={{ display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap', marginBottom: '6px' }}>
                    <span class="mono">#{r.seq}</span>
                    <span class="mono" style={{ color: 'var(--muted)' }}>
                      {fmtDate(r.changed_at)}
                    </span>
                    <span class="chip">{r.cause}</span>
                    {r.actor && <span class="mono" style={{ color: 'var(--muted)' }}>{r.actor}</span>}
                    <span style={{ flex: 1 }} />
                    <button
                      class="btn ghost"
                      style={{ whiteSpace: 'nowrap' }}
                      onClick={() => revert(r)}
                      title={readOnlySession.value ? READ_ONLY_HINT : undefined}
                      disabled={reverting || hist.loading || readOnlySession.value}
                    >
                      {armedRev === r.seq ? 'Confirm revert' : 'Revert'}
                    </button>
                  </div>
                  <div class="prose">
                    {r.content.length > 240 ? `${r.content.slice(0, 240)}…` : r.content}
                  </div>
                </div>
              ))}
            </div>
          )}

          <h4>Reassign</h4>
          <div class="hint" style={{ marginBottom: '8px' }}>
            Move this memory to another namespace.
          </div>
          <div style={{ display: 'flex', gap: '8px' }}>
            <input
              class="input"
              type="text"
              placeholder="target namespace"
              value={reassignTo}
              onInput={(e) => setReassignTo((e.target as HTMLInputElement).value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') reassign()
              }}
              style={{ flex: 1 }}
            />
            <button
              class="btn primary"
              onClick={reassign}
              title={readOnlySession.value ? READ_ONLY_HINT : undefined}
              disabled={reassigning || reassignTo.trim().length === 0 || readOnlySession.value}
            >
              Reassign
            </button>
          </div>

          {metaEntries.length > 0 && (
            <>
              <h4>Metadata</h4>
              <pre class="json">{JSON.stringify(m.metadata, null, 2)}</pre>
            </>
          )}
        </div>
      </div>
    </>,
    document.body,
  )
}
