// Import AliExpress orders. AliExpress gives buyers no way to let another
// program read their orders, so they come from the person's own browser: a
// bookmark clicked on AliExpress hands this page the orders AliExpress's
// page holds and each order's tracking number (aliexpress/agent.js), or the
// person pastes the page. Parcels shows what it found, asks the carrier
// where each parcel is, and adds what the person ticks.
import { useEffect, useMemo, useRef, useState } from 'react'
import { Link } from 'react-router-dom'
import { api, V1 } from '../lib/api'
import { announceChange } from '../lib/data'
import { fmtDate, plural } from '../lib/format'
import { money, spacedNumber } from '../lib/parcels'
import { Card, Empty, copyText, errMsg, useToast } from '../components/ui'
import { Icon } from '../components/icons'
import { AGENT_CODE, bookmarklet } from '../aliexpress/bookmarklet'

type AliEvent = { at: string; text: string; place: string }
type AliOrder = {
  order_number: string; title: string; store: string; ordered_on: string; price: number | null; currency: string
  tracking_number: string; carrier: string; service: string; package: number; packages: number; checked: boolean; state: string; events: AliEvent[] | null
  carrier_name: string; action: 'add' | 'update' | 'same'; tick: boolean; why: string; status: string; status_text: string; status_at: string
  parcel_id: number | null; parcel_title: string; url: string; wants_tracking: boolean; fills?: boolean; wants_prices?: boolean
  // the orders the package holds when AliExpress sent several together
  parts: { order_number: string; title: string; store: string }[] | null
}
// an order as the AliExpress page holds it, and what AliExpress answered about its packages
type PageOrder = { order_number: string; [k: string]: unknown }
type Tracked = { order_number: string; packages: { number: string; service: string; events: { ms: number; text: string; place: string }[] }[]; error?: string; via?: string; prices_only?: boolean; lines_paid?: { product_id: string; sku_id: string; paid: number }[] }
type Page = { url: string; text: string; cards: string[]; orders: PageOrder[]; tracking: Tracked[] }
type Seen = { chars: number; cards: number; data: number; asked: number; numbers: number; page: string }

const ORDERS_URL = 'https://www.aliexpress.com/p/order/index.html'
// how many orders AliExpress is asked about in one go (agent.js has the same)
const ASK_AT_MOST = 60

function fromAliExpress(origin: string): boolean {
  try { return /(^|\.)aliexpress\.[a-z.]+$/.test(new URL(origin).hostname) } catch { return false }
}

// What a person can copy into a report when something read wrong: how the
// page was read and what kind of data came, not the orders themselves. Only
// when nothing was found at all does the page's text go with it.
function report(p: Page, seen: Seen | null, diag: unknown, found: AliOrder[]): string {
  const digits = (s: string) => (s ? `${s.length} characters` : 'none')
  const out = {
    pocket_parcels: 'aliexpress import, bookmark v3', seen, read: diag,
    asked: p.tracking.map(t => ({ via: t.via, error: t.error, packages: t.packages.map(k => ({ number: digits(k.number), service: k.service, steps: k.events.length })) })),
    result: found.map(o => ({ action: o.action, ticked: o.tick, why: o.why, number: digits(o.tracking_number), carrier_says: o.status, title: o.title ? 'yes' : 'no', store: o.store ? 'yes' : 'no', day: o.ordered_on ? 'yes' : 'no', price: o.price != null ? 'yes' : 'no', package: o.packages ? `${o.package}/${o.packages}` : undefined })),
  }
  const parts = [JSON.stringify(out, null, 1)]
  if (found.length === 0) parts.push([p.url, p.text, ...p.cards.map((c, i) => `--- order box ${i + 1} ---\n${c}`)].filter(Boolean).join('\n\n'))
  return parts.join('\n\n')
}

export default function AliExpressImport() {
  const { toast } = useToast()
  const [orders, setOrders] = useState<AliOrder[] | null>(null)
  const [picked, setPicked] = useState<Set<string>>(new Set())
  const [paste, setPaste] = useState('')
  const [reading, setReading] = useState(false)
  const [saving, setSaving] = useState(false)
  const [seen, setSeen] = useState<Seen | null>(null)
  const [follows, setFollows] = useState(true)
  const [last, setLast] = useState<Page | null>(null)
  // AliExpress being asked for tracking numbers, and what stopped it if anything did
  const [lookup, setLookup] = useState<{ total: number; got: number } | null>(null)
  const [trouble, setTrouble] = useState('')
  const [oldBookmark, setOldBookmark] = useState(false)
  const [waiting, setWaiting] = useState(false)
  const ali = useRef<{ win: Window; origin: string; asked: boolean; page: Page | null; got: Tracked[]; diag: unknown } | null>(null)
  const [done, setDone] = useState<{ added: number; updated: number; parcels: number[] } | null>(null)
  const link = useRef<HTMLAnchorElement>(null)
  // the AliExpress tab can be closed or sent to its sign-in page mid-way: do not wait for it for ever
  const watch = useRef(0)
  const bm = useMemo(() => bookmarklet(window.location.origin), [])
  const keyOf = (o: AliOrder) => `${o.order_number}#${o.tracking_number}`
  // ticks the person changed, by order: kept when the list refreshes as
  // tracking numbers arrive
  const touched = useRef<Map<string, boolean>>(new Map())
  // orders added while AliExpress was still being asked: what it answers
  // afterwards (their tracking numbers) goes into them without asking again
  const added = useRef<Set<string>>(new Set())
  const ordersOf = (o: AliOrder) => (o.parts && o.parts.length > 1 ? o.parts.map(p => p.order_number) : [o.order_number])

  // React will not render a javascript: link, so it is set by hand
  useEffect(() => { link.current?.setAttribute('href', bm) }, [bm])

  const read = async (page: Page, answered = false) => {
    setReading(true); setLast(page)
    if (!answered) setDone(null)
    try {
      let r = await api.post<{ orders: AliOrder[]; seen: Seen; follows: boolean }>(`${V1}/import/aliexpress/read`, page)
      // AliExpress answered after some orders were added: bring those up to date now
      // (their tracking numbers, and the other packages of an order that came in several)
      // and parcels added earlier that were waiting for their number, even when the
      // page they were added on was closed before AliExpress answered
      const follow = answered ? r.orders.filter(o => o.action !== 'same' && (o.fills || ordersOf(o).some(n => added.current.has(n)))) : []
      if (follow.length > 0) {
        try {
          const u = await api.post<{ updated: number; added?: number }>(`${V1}/import/aliexpress`, { orders: follow })
          if (u.updated + (u.added || 0) > 0) { toast(`Tracking numbers added to ${plural(u.updated + (u.added || 0), 'parcel')}`); announceChange() }
          r = await api.post<{ orders: AliOrder[]; seen: Seen; follows: boolean }>(`${V1}/import/aliexpress/read`, page)
        } catch (e) { toast(errMsg(e), 'err') }
      }
      setOrders(r.orders); setSeen(r.seen || null); setFollows(r.follows !== false)
      setPicked(new Set(r.orders.filter(o => { const t = touched.current.get(o.order_number); return t === undefined ? o.tick : t }).map(keyOf)))
      if (r.orders.length === 0) toast('No AliExpress orders on that page', 'err')
      // orders without a tracking number: ask AliExpress, in its own tab, once per page
      const want = r.orders.filter(o => o.wants_tracking).map(o => o.order_number)
      // and, for orders of several items, what each item cost after coupons
      const prices = [...new Set(r.orders.filter(o => o.wants_prices).flatMap(ordersOf))].slice(0, 20)
      const a = ali.current
      if (a && !a.asked && (want.length > 0 || prices.length > 0)) {
        a.asked = true; a.page = page; a.got = []
        setLookup({ total: Math.min(new Set([...want, ...prices]).size, ASK_AT_MOST), got: 0 })
        try { a.win.postMessage({ kind: 'pocket-parcels-track', orders: want, prices }, a.origin); arm() } catch { setLookup(null) }
      }
    } catch (e) { toast(errMsg(e), 'err') } finally { setReading(false) }
  }

  // what AliExpress answered so far is read; the rest is given up on
  const finish = (why: string) => {
    window.clearTimeout(watch.current)
    const a = ali.current
    if (!a || !a.page) return
    const page = a.page, got = a.got
    a.page = null; setLookup(null)
    // every question refused: say so, with AliExpress's own reason
    const refused = got.length > 0 && got.every(g => g.error) ? String(got[0].error).slice(0, 200) : ''
    if (why || refused) setTrouble(why || refused)
    read({ ...page, tracking: got }, true)
  }
  const arm = () => { window.clearTimeout(watch.current); watch.current = window.setTimeout(() => finish('no answer from the AliExpress tab'), 150000) }

  // the AliExpress tab talks to this page by message
  useEffect(() => {
    const onMsg = (e: MessageEvent) => {
      const d = e.data
      if (!fromAliExpress(e.origin) || !d || typeof d !== 'object') return
      const a = ali.current
      switch (d.kind) {
        case 'pocket-parcels-hello':
          // the bookmark is there and waits for the reader: send it
          if (!e.source) return
          ali.current = { win: e.source as Window, origin: e.origin, asked: false, page: null, got: [], diag: null }
          setOldBookmark(false); setTrouble(''); setWaiting(true)
          ;(e.source as Window).postMessage({ kind: 'pocket-parcels-run', code: AGENT_CODE }, e.origin)
          return
        case 'pocket-parcels-orders':
          if (!a) return
          a.diag = d.diag; setWaiting(false)
          read({ url: String(d.url || ''), text: String(d.text || ''), cards: [], orders: Array.isArray(d.orders) ? d.orders.slice(0, 500) : [], tracking: [] })
          return
        case 'pocket-parcels-tracked':
          if (!a || !a.page || !d.result) return
          a.got.push(d.result as Tracked)
          setLookup(l => l && { ...l, got: Math.min(l.total, a.got.length) })
          arm()
          return
        case 'pocket-parcels-tracking-done':
          if (!a || !a.page) return
          a.diag = d.diag || a.diag
          finish(d.error ? String(d.error) : '')
          return
        case 'pocket-parcels-error':
          setWaiting(false); setTrouble(String(d.error || 'The reader could not run on that page'))
          return
        case 'pocket-parcels-aliexpress':
          // a bookmark from before 0.5: it sends the page's text and cannot
          // ask AliExpress for tracking numbers
          ali.current = null; setOldBookmark(true)
          read({ url: String(d.url || ''), text: String(d.text || ''), cards: Array.isArray(d.cards) ? d.cards.map(String).slice(0, 500) : [], orders: [], tracking: [] })
          return
      }
    }
    window.addEventListener('message', onMsg)
    try { window.opener?.postMessage('pocket-parcels-ready', '*') } catch { /* no AliExpress tab */ }
    return () => { window.removeEventListener('message', onMsg); window.clearTimeout(watch.current) }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  const chosen = (orders || []).filter(o => picked.has(keyOf(o)) && o.action !== 'same')
  const adds = chosen.filter(o => o.action === 'add').length, updates = chosen.length - adds
  const save = async () => {
    setSaving(true)
    try {
      const r = await api.post<{ added: number; updated: number; unchanged: number; skipped: number; parcels: number[] }>(`${V1}/import/aliexpress`, { orders: chosen })
      chosen.forEach(o => ordersOf(o).forEach(n => added.current.add(n)))
      setDone(r); setOrders(null); setPaste(''); setOldBookmark(false); setTrouble('')
      toast(r.added + r.updated === 0 ? 'Nothing new' : [r.added && `Added ${plural(r.added, 'parcel')}`, r.updated && `updated ${plural(r.updated, 'parcel')}`].filter(Boolean).join(', '))
      announceChange()
    } catch (e) { toast(errMsg(e), 'err') } finally { setSaving(false) }
  }
  const toggle = (o: AliOrder) => setPicked(s => {
    const n = new Set(s), k = keyOf(o), on = !n.has(k)
    if (on) n.add(k); else n.delete(k)
    touched.current.set(o.order_number, on)
    return n
  })
  const copyReport = async () => {
    if (!last) return
    const text = report(last, seen, ali.current?.diag ?? null, orders || [])
    toast(await copyText(text) ? ((orders || []).length ? 'Copied: it says how the page was read, not what you ordered' : 'Copied: remove your name and address before sending it') : 'Could not copy', 'ok')
  }
  const signedOut = /SESSION|LOGIN|SID_INVALID/i.test(trouble)

  return (
    <div className="stack loose">
      <div className="page-header">
        <div className="grow"><Link to="/import" className="page-back muted small"><Icon name="chevron-left" size={14} />Import</Link><h1>Import AliExpress orders</h1><div className="sub">Bring in your orders from the AliExpress orders page, each with its tracking number. Where a parcel is comes from the carrier, so it reads the same in any language. Read the page again any time; only what is new changes.</div></div>
      </div>

      {done && <div className="callout ok"><Icon name="check-circle" size={15} /><div>
        {done.added + done.updated === 0 ? 'Everything on that page was already here.' : <>{[done.added && `Added ${plural(done.added, 'parcel')}`, done.updated && `updated ${plural(done.updated, 'parcel')}`].filter(Boolean).join(', ')}. </>}
        {' '}<Link to="/parcels">See your parcels</Link>. An order AliExpress has not shipped yet gets its tracking number when you click the bookmark again later.
      </div></div>}

      {waiting && !orders && <div className="callout"><Icon name="search" size={15} /><div>Reading your orders on AliExpress…</div></div>}
      {lookup && <div className="callout"><Icon name="search" size={15} /><div>Getting tracking numbers from AliExpress: {lookup.got} of {lookup.total}. {done ? 'They go into the parcels you just added by themselves.' : 'You can add your orders now: numbers that arrive afterwards go into them by themselves.'} Keep the AliExpress tab open until this is done.</div></div>}
      {oldBookmark && <div className="callout warn"><Icon name="alert" size={15} /><div>That was the bookmark from an older Pocket Parcels. It still reads the page, but it cannot get tracking numbers. Delete it and drag the button below to your bookmarks bar instead; this is the last time, the new one updates itself.</div></div>}
      {trouble && <div className="callout warn"><Icon name="alert" size={15} /><div>
        {signedOut ? 'AliExpress says you are not signed in, so it gave no tracking numbers. Sign in on AliExpress and click the bookmark again.' : 'AliExpress stopped answering before every tracking number was there. Wait a little, reload My orders and click the bookmark again; what is here already is kept.'}
        {' '}<span className="muted small">({trouble})</span>
      </div></div>}

      {orders && orders.length > 0 ? (
        <Card flush title={`${plural(orders.length, 'parcel')} on the page`} sub="Ticked ones are added or brought up to date. Parcels that already arrived are left unticked; tick them to keep a record."
          actions={<button type="button" className="btn primary" disabled={saving || reading || chosen.length === 0} onClick={save}>
            <Icon name="plus" size={15} />{chosen.length === 0 ? 'Nothing to do' : [adds && `Add ${adds}`, updates && `Update ${updates}`].filter(Boolean).join(' · ')}</button>}>
          <div className="list">{orders.map(o => {
            const k = keyOf(o), can = o.action !== 'same'
            const says = o.status_text ? `${o.status_text}${o.status_at ? ` (${fmtDate(o.status_at.slice(0, 10))})` : ''}` : ''
            return (
              <label key={k} className={`list-row find-row ${can ? '' : 'is-quiet'}`}>
                <input type="checkbox" className="ali-check" checked={can && picked.has(k)} disabled={!can} onChange={() => toggle(o)} />
                <div className="grow row-main">
                  <span className="row-title"><span className="ellipsis">{o.title || o.parcel_title || `Order ${o.order_number}`}{o.packages > 1 ? ` (package ${o.package} of ${o.packages})` : ''}</span></span>
                  <span className="muted small ellipsis">{[o.store, o.parts && o.parts.length > 1 ? `${o.parts.length} orders sent together: ${o.parts.map(p => p.order_number).join(', ')}` : o.order_number && `Order ${o.order_number}`, o.ordered_on && fmtDate(o.ordered_on), o.price != null && o.package <= 1 && money(o.price, o.currency || 'USD')].filter(Boolean).join(' · ')}</span>
                  <span className="small ellipsis find-meta">
                    <span className={`badge ${o.action === 'add' ? (o.tick ? 'accent' : '') : o.action === 'update' ? 'ok' : ''}`}>{o.action === 'add' ? 'New' : o.action === 'update' ? 'Update' : 'Here'}</span>
                    <span className="muted"> {o.action === 'update' ? (/^(marks|closes)/.test(o.why) ? o.why.charAt(0).toUpperCase() + o.why.slice(1) : `Adds ${o.why}`) : o.why}{says ? ` · ${says}` : ''}</span>
                    {o.tracking_number && <span className="mono"> · {spacedNumber(o.tracking_number)}</span>}
                    {o.service && <span className="muted"> · {o.service}</span>}
                  </span>
                </div>
                {o.parcel_id ? <Link to={`/parcels/${o.parcel_id}`} className="btn ghost sm" onClick={e => e.stopPropagation()}>Open</Link> : null}
              </label>)
          })}</div>
          {!follows && <div className="ali-report muted small">Tracking is switched off in <Link to="/settings">Settings</Link>, so Parcels cannot ask the carrier which of these already arrived.</div>}
          {last && <div className="ali-report muted small">Something read wrong? <button type="button" className="link-btn" onClick={copyReport}>Copy what Parcels got</button> and send it with your report.</div>}
        </Card>
      ) : orders && <Card><Empty title="No orders found" icon="package">That page had no AliExpress order numbers. Open “My orders” on AliExpress (or an order’s tracking page) and try again.</Empty>
        {seen && <div className="stack ali-seen">
          <p className="muted small">What Parcels got{seen.page ? <> from <span className="mono">{seen.page}</span></> : ''}: {plural(seen.data, 'order')} as data, {plural(seen.chars, 'character')} of text, {plural(seen.numbers, 'order-like number')}.
            {seen.chars < 200 ? ' Almost nothing came through: the page may not have finished loading, or you are not signed in there.' : seen.numbers === 0 ? ' The page shows no order numbers, so it is probably not the orders list.' : ' Order numbers are there but could not be read.'}</p>
          <p className="muted small">To get this fixed, copy what Parcels got, remove your name and address, and send it with your report.</p>
          <div className="row"><button type="button" className="btn sm" onClick={copyReport}><Icon name="copy" size={15} />Copy what Parcels got</button></div>
        </div>}
      </Card>}

      <Card title="One click on AliExpress" sub="Once: drag the button to your bookmarks bar. Then on AliExpress, open My orders and click it.">
        <div className="stack">
          <div className="row wrap">
            <a ref={link} className="btn primary bookmarklet" draggable onClick={e => { e.preventDefault(); toast('Drag the button to your bookmarks bar, then click it on AliExpress') }}>
              <Icon name="package" size={15} />Send to Pocket Parcels</a>
            <button type="button" className="btn" onClick={async () => toast(await copyText(bm) ? 'Copied — make a bookmark and paste it as its address' : 'Could not copy', 'ok')}><Icon name="copy" size={15} />Copy it instead</button>
            <a className="btn ghost" href={ORDERS_URL} target="_blank" rel="noreferrer"><Icon name="external" size={15} />My orders on AliExpress</a>
          </div>
          <ol className="muted small ali-steps">
            <li>Signed in on AliExpress, open <b>My orders</b>. Click “View more” until every order you want is on the page.</li>
            <li>Click <b>Send to Pocket Parcels</b> in your bookmarks bar. This page opens with your orders, and gets each one’s tracking number from AliExpress while you watch.</li>
            <li>Tick what to add. Parcels then follows them with the carrier; click the bookmark again another day to bring in new orders and new tracking numbers.</li>
          </ol>
          <p className="muted small">The bookmark works only on the page you click it on, and talks only to this Pocket Parcels: it loads its reader from here, so it stays up to date by itself. It sends the order numbers, names, prices and tracking numbers it finds. Your AliExpress password and cookies never leave AliExpress.</p>
        </div>
      </Card>

      <Card title="Or paste the page" sub="On a phone, or without a bookmarks bar: on the AliExpress orders page (or an order’s tracking page) select everything (Ctrl+A or ⌘A), copy it and paste it here.">
        <form className="stack" onSubmit={e => { e.preventDefault(); if (paste.trim()) { ali.current = null; read({ text: paste, url: '', cards: [], orders: [], tracking: [] }) } }}>
          <textarea value={paste} onChange={e => setPaste(e.target.value)} rows={6} placeholder={'Paste the page here. Parcels finds the order numbers (and tracking numbers, where the page shows them) by their shape.'} spellCheck={false} />
          <div className="row"><span className="grow" /><button className="btn primary" disabled={reading || !paste.trim()}>{reading ? 'Reading…' : 'Find the orders'}</button></div>
        </form>
      </Card>
    </div>
  )
}
