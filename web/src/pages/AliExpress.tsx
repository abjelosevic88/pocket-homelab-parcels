// Import AliExpress orders: the bookmarklet sends the page you see on
// AliExpress here (or you paste it), Parcels shows what it found and adds
// the orders you tick. AliExpress has no way to let another program read a
// buyer's orders, so this is the one click it takes.
import { useEffect, useMemo, useRef, useState } from 'react'
import { Link } from 'react-router-dom'
import { api, V1 } from '../lib/api'
import { announceChange } from '../lib/data'
import { fmtDate, plural } from '../lib/format'
import { money, spacedNumber } from '../lib/parcels'
import { Card, Empty, copyText, errMsg, useToast } from '../components/ui'
import { Icon } from '../components/icons'

type AliOrder = {
  order_number: string; title: string; store: string; ordered_on: string; price: number | null; currency: string
  state: string; status: string; closed: boolean; tracking_number: string; carrier: string
  carrier_name: string; action: 'add' | 'update' | 'same' | 'skip'; why: string; parcel_id: number | null; parcel_title: string; url: string; wants_tracking: boolean; tracking_url: string
}
type Page = { text: string; url: string; cards: string[] }
type Seen = { chars: number; cards: number; numbers: number; page: string }

const ORDERS_URL = 'https://www.aliexpress.com/p/order/index.html'

// The bookmarklet: cuts the page into one block per order (the biggest box
// around each order number, or each "Order details" link, that holds no
// other order), opens this page and hands it the text once it says it is
// ready. Order numbers are found as runs of 15 to 19 digits, not between
// word edges: AliExpress glues the "Copy" button to them ("8190…012Copy").
// The orders list shows no tracking numbers, so this page then names the
// shipped orders it has none for, and the bookmarklet opens each one's
// tracking page in a hidden frame on AliExpress (same site, so it can read
// it) and sends its text back. Only text leaves AliExpress, and only to
// this Pocket Parcels.
function bookmarklet(origin: string): string {
  const code = `(function(){var B=${JSON.stringify(origin)};var L=/orderId=(\\d{12,20})/i;
function ids(t){var m=(t||'').match(/\\d+/g)||[],o=[];m.forEach(function(v){if(v.length>=15&&v.length<=19&&o.indexOf(v)<0)o.push(v)});return o}
function all(e){var o=ids(e.innerText);[].forEach.call(e.querySelectorAll('a[href]'),function(a){var m=L.exec(a.href);if(m&&o.indexOf(m[1])<0)o.push(m[1])});return o}
var cards=[],seen={},els=document.body.querySelectorAll('*');for(var i=0;i<els.length;i++){var e=els[i],id=null;
if(e.tagName==='A'){var lm=L.exec(e.href||'');if(lm)id=lm[1]}
if(!id){if(e.children.length>2||/^(SCRIPT|STYLE|NOSCRIPT|TEMPLATE)$/.test(e.tagName))continue;var t=e.textContent||'';if(t.length>80)continue;var m=ids(t);if(m.length!==1)continue;id=m[0]}
if(seen[id])continue;var c=e;
while(c.parentElement&&c.parentElement!==document.body){var p=c.parentElement;if(all(p).some(function(x){return x!==id}))break;c=p}seen[id]=1;
var l=[].map.call(c.querySelectorAll('a[href]'),function(a){return a.href});if(c.tagName==='A')l.push(c.href);l=l.filter(function(h){return /order/i.test(h)});cards.push((c.innerText||'')+'\\n'+l.join('\\n'))}
var d={kind:'pocket-parcels-aliexpress',v:2,url:location.href,text:(document.body.innerText||'').slice(0,900000),cards:cards};
var w=window.open(B+'/import/aliexpress?from=page','pocket-parcels-import');if(!w){alert('Pocket Parcels: allow pop-ups for this page, then click again.');return}
var box=null;function say(t){if(!t){if(box)box.remove();box=null;return}if(!box){box=document.createElement('div');box.style.cssText='position:fixed;z-index:2147483647;right:16px;bottom:16px;max-width:360px;background:#1f2328;color:#fff;font:14px/1.4 system-ui,sans-serif;padding:10px 14px;border-radius:10px;box-shadow:0 6px 24px rgba(0,0,0,.3)';document.body.appendChild(box)}box.textContent='Pocket Parcels: '+t}
function txt(doc){var o=[],tw=doc.createTreeWalker(doc.body,4),n;while((n=tw.nextNode())){var pe=n.parentElement;if(pe&&/^(SCRIPT|STYLE|NOSCRIPT|TEMPLATE)$/.test(pe.tagName))continue;var s=n.nodeValue.replace(/\\s+/g,' ').trim();if(s)o.push(s)}return o.join('\\n')}
function look(list,k){if(k>=list.length){say('');w.postMessage({kind:'pocket-parcels-tracking-done'},B);return}
var order=list[k],url=location.origin+'/p/tracking/index.html?_addShare=no&_login=yes&tradeOrderId='+order;say('looking up tracking numbers, '+(k+1)+' of '+list.length+'…');
var f=document.createElement('iframe');f.style.cssText='position:fixed;left:-4000px;top:0;width:1200px;height:900px;border:0';f.src=url;document.body.appendChild(f);
var n=0,last=-1,same=0,tm=setInterval(function(){n++;var t='';try{t=f.contentDocument&&f.contentDocument.body?txt(f.contentDocument):''}catch(x){}
if(t.length>200&&t.length===last)same++;else same=0;last=t.length;
if(same>=4&&n>=6||n>=40){clearInterval(tm);if(t)w.postMessage({kind:'pocket-parcels-tracking',order:order,url:url,text:t.slice(0,20000)},B);f.remove();look(list,k+1)}},500)}
var busy=0;window.addEventListener('message',function(e){if(e.source!==w||e.origin!==B)return;
if(e.data==='pocket-parcels-ready')w.postMessage(d,B);
else if(e.data&&e.data.kind==='pocket-parcels-track'&&!busy){busy=1;look((e.data.orders||[]).filter(function(x){return /^\\d{12,20}$/.test(x)}).slice(0,40),0)}})})()`
  return 'javascript:' + encodeURIComponent(code.replace(/\n/g, ''))
}

function pageDump(p: Page): string {
  return [p.url, p.text, ...p.cards.map((c, i) => `--- order box ${i + 1} ---\n${c}`)].filter(Boolean).join('\n\n')
}

function fromAliExpress(origin: string): boolean {
  try { return /(^|\.)aliexpress\.[a-z.]+$/.test(new URL(origin).hostname) } catch { return false }
}

export default function AliExpressImport() {
  const { toast } = useToast()
  const [orders, setOrders] = useState<AliOrder[] | null>(null)
  const [picked, setPicked] = useState<Set<string>>(new Set())
  const [paste, setPaste] = useState('')
  const [reading, setReading] = useState(false)
  const [saving, setSaving] = useState(false)
  const [seen, setSeen] = useState<{ info: Seen; page: Page } | null>(null)
  const [last, setLast] = useState<Page | null>(null)
  // tracking numbers the bookmarklet is looking up on AliExpress
  const [lookup, setLookup] = useState<{ total: number; got: number } | null>(null)
  const ali = useRef<{ win: Window; origin: string; asked: boolean; page: Page | null; extra: string[] } | null>(null)
  const [done, setDone] = useState<{ added: number; updated: number; parcels: number[] } | null>(null)
  const link = useRef<HTMLAnchorElement>(null)
  const bm = useMemo(() => bookmarklet(window.location.origin), [])
  const keyOf = (o: AliOrder) => o.order_number || '#' + o.tracking_number

  // React will not render a javascript: link, so it is set by hand
  useEffect(() => { link.current?.setAttribute('href', bm) }, [bm])

  const read = async (page: Page) => {
    setReading(true); setDone(null); setLast(page)
    try {
      const r = await api.post<{ orders: AliOrder[]; seen: Seen }>(`${V1}/import/aliexpress/read`, page)
      setOrders(r.orders)
      setSeen(r.orders.length === 0 && r.seen ? { info: r.seen, page } : null)
      setPicked(new Set(r.orders.filter(o => o.action === 'add' || o.action === 'update').map(keyOf)))
      if (r.orders.length === 0) toast('No AliExpress orders on that page', 'err')
      // shipped orders without a tracking number: ask the AliExpress tab
      // to read their tracking pages (once per page)
      const want = r.orders.filter(o => o.wants_tracking).map(o => o.order_number)
      const a = ali.current
      if (a && !a.asked && want.length > 0) {
        a.asked = true; a.page = page; a.extra = []
        setLookup({ total: Math.min(want.length, 40), got: 0 })
        try { a.win.postMessage({ kind: 'pocket-parcels-track', orders: want }, a.origin) } catch { setLookup(null) }
      }
    } catch (e) { toast(errMsg(e), 'err') } finally { setReading(false) }
  }

  // the bookmarklet's page arrives by message from the AliExpress tab
  useEffect(() => {
    const onMsg = (e: MessageEvent) => {
      const d = e.data
      if (!fromAliExpress(e.origin) || !d) return
      const a = ali.current
      if (d.kind === 'pocket-parcels-tracking' && a && a.page) {
        a.extra.push(`${String(d.text || '')}\n${String(d.url || '')}`)
        setLookup(l => l && { ...l, got: l.got + 1 })
        return
      }
      if (d.kind === 'pocket-parcels-tracking-done' && a && a.page) {
        const page = a.page, extra = a.extra
        a.page = null; setLookup(null)
        if (extra.length > 0) read({ ...page, cards: [...page.cards, ...extra] })
        return
      }
      if (d.kind !== 'pocket-parcels-aliexpress') return
      // a bookmarklet from before 0.4.5 cannot look tracking numbers up
      ali.current = d.v >= 2 && e.source ? { win: e.source as Window, origin: e.origin, asked: false, page: null, extra: [] } : null
      read({ text: String(d.text || ''), url: String(d.url || ''), cards: Array.isArray(d.cards) ? d.cards.map(String).slice(0, 500) : [] })
    }
    window.addEventListener('message', onMsg)
    try { window.opener?.postMessage('pocket-parcels-ready', '*') } catch { /* no AliExpress tab */ }
    return () => window.removeEventListener('message', onMsg)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  const chosen = (orders || []).filter(o => picked.has(keyOf(o)) && (o.action === 'add' || o.action === 'update'))
  const adds = chosen.filter(o => o.action === 'add').length, updates = chosen.length - adds
  const save = async () => {
    setSaving(true)
    try {
      const r = await api.post<{ added: number; updated: number; unchanged: number; skipped: number; parcels: number[] }>(`${V1}/import/aliexpress`, { orders: chosen })
      setDone(r); setOrders(null); setPaste('')
      toast(r.added + r.updated === 0 ? 'Nothing new' : [r.added && `Added ${plural(r.added, 'order')}`, r.updated && `updated ${plural(r.updated, 'parcel')}`].filter(Boolean).join(', '))
      announceChange()
    } catch (e) { toast(errMsg(e), 'err') } finally { setSaving(false) }
  }
  const toggle = (o: AliOrder) => setPicked(s => { const n = new Set(s); const k = keyOf(o); if (n.has(k)) n.delete(k); else n.add(k); return n })

  return (
    <div className="stack loose">
      <div className="page-header">
        <div className="grow"><Link to="/import" className="page-back muted small"><Icon name="chevron-left" size={14} />Import</Link><h1>Import AliExpress orders</h1><div className="sub">Bring in your orders from the AliExpress orders page: what is on its way, what has not shipped yet, and the tracking numbers once they are there. Read it again any time; only what is new changes.</div></div>
      </div>

      {done && <div className="callout ok"><Icon name="check-circle" size={15} /><div>
        {done.added + done.updated === 0 ? 'Everything on that page was already here.' : <>{[done.added && `Added ${plural(done.added, 'order')}`, done.updated && `updated ${plural(done.updated, 'parcel')}`].filter(Boolean).join(', ')}. </>}
        {' '}<Link to="/parcels">See your parcels</Link>. Orders without a tracking number get it from the order’s tracking page, from AliExpress’s shipping email in Pocket Mail, or when you type it in.
      </div></div>}

      {lookup && <div className="callout"><Icon name="search" size={15} /><div>Looking up tracking numbers on AliExpress: {lookup.got} of {lookup.total}. Keep the AliExpress tab open; the list updates when it is done.</div></div>}

      {orders && orders.length > 0 ? (
        <Card flush title={`${plural(orders.length, 'order')} on the page`} sub="Ticked ones are added or brought up to date"
          actions={<button type="button" className="btn primary" disabled={saving || chosen.length === 0} onClick={save}>
            <Icon name="plus" size={15} />{chosen.length === 0 ? 'Nothing to do' : [adds && `Add ${plural(adds, 'order')}`, updates && `Update ${updates}`].filter(Boolean).join(' · ')}</button>}>
          <div className="list">{orders.map(o => {
            const k = keyOf(o), can = o.action === 'add' || o.action === 'update'
            return (
              <label key={k} className={`list-row find-row ${can ? '' : 'is-quiet'}`}>
                <input type="checkbox" className="ali-check" checked={can && picked.has(k)} disabled={!can} onChange={() => toggle(o)} />
                <div className="grow row-main">
                  <span className="row-title"><span className="ellipsis">{o.title || (o.parcel_title) || `Order ${o.order_number}`}</span></span>
                  <span className="muted small ellipsis">{[o.store, o.order_number && `Order ${o.order_number}`, o.ordered_on && fmtDate(o.ordered_on), o.price != null && money(o.price, o.currency || 'USD')].filter(Boolean).join(' · ')}</span>
                  <span className="small ellipsis find-meta">
                    <span className={`badge ${o.action === 'add' ? 'accent' : o.action === 'update' ? 'ok' : ''}`}>{o.action === 'add' ? 'New' : o.action === 'update' ? 'Update' : o.action === 'same' ? 'Here' : 'Left out'}</span>
                    <span className="muted"> {o.action === 'update' ? `Adds ${o.why}` : o.why}{o.state && o.state !== o.why ? ` · AliExpress: ${o.state}` : ''}</span>
                    {o.tracking_number && <span className="mono"> · {spacedNumber(o.tracking_number)}</span>}
                  </span>
                </div>
                {o.parcel_id ? <Link to={`/parcels/${o.parcel_id}`} className="btn ghost sm" onClick={e => e.stopPropagation()}>Open</Link> : null}
              </label>)
          })}</div>
          {last && <div className="ali-report muted small">Something read wrong? <button type="button" className="link-btn" onClick={async () => toast(await copyText(pageDump(last)) ? 'Copied: remove your name and address before sending it' : 'Could not copy', 'ok')}>Copy what Parcels got</button> and send it with your report.</div>}
        </Card>
      ) : orders && <Card><Empty title="No orders found" icon="package">That page had no AliExpress order numbers. Open “My orders” on AliExpress (or an order’s tracking page) and try again.</Empty>
        {seen && <div className="stack ali-seen">
          <p className="muted small">What Parcels got{seen.info.page ? <> from <span className="mono">{seen.info.page}</span></> : ''}: {plural(seen.info.chars, 'character')} of text, {plural(seen.info.cards, 'order box', 'order boxes')}, {plural(seen.info.numbers, 'order-like number')}.
            {seen.info.chars < 200 ? ' Almost nothing came through: the page may not have finished loading.' : seen.info.numbers === 0 ? ' The page shows no order numbers, so it is probably not the orders list, or AliExpress hides them in this view.' : ' Order numbers are there but could not be read: the page is laid out in a way Parcels does not know yet.'}</p>
          <p className="muted small">To get this fixed, copy what Parcels got, remove your name and address, and send it with your report.</p>
          <div className="row"><button type="button" className="btn sm" onClick={async () => toast(await copyText(pageDump(seen.page)) ? 'Copied' : 'Could not copy', 'ok')}><Icon name="copy" size={15} />Copy what Parcels got</button></div>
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
            <li>Signed in on AliExpress, open <b>My orders</b>. Scroll down (or click “View more”) until every order you want is on the page.</li>
            <li>Click <b>Send to Pocket Parcels</b> in your bookmarks bar. This page opens with the orders it found; tick what to add.</li>
            <li>Tracking numbers: AliExpress shows them on each order’s <b>Track order</b> page — click the button there too, and the order gets its number. With Pocket Mail connected, AliExpress’s “shipped” emails fill them in by themselves.</li>
          </ol>
          <p className="muted small">The button only reads the page you are on and sends its text to this Pocket Parcels. Your AliExpress password and cookies never leave AliExpress.</p>
        </div>
      </Card>

      <Card title="Or paste the page" sub="On a phone, or without a bookmarks bar: on the AliExpress orders page select everything (Ctrl+A or ⌘A), copy it and paste it here.">
        <form className="stack" onSubmit={e => { e.preventDefault(); if (paste.trim()) read({ text: paste, url: '', cards: [] }) }}>
          <textarea value={paste} onChange={e => setPaste(e.target.value)} rows={6} placeholder={'Awaiting delivery\nOrder date: Nov 12, 2026\nOrder ID: 8187654321098765\n…'} spellCheck={false} />
          <div className="row"><span className="grow" /><button className="btn primary" disabled={reading || !paste.trim()}>{reading ? 'Reading…' : 'Find the orders'}</button></div>
        </form>
      </Card>
    </div>
  )
}
