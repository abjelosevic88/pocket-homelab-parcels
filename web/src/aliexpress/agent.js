// Runs on AliExpress, in the person's own browser, as the body of
// function(port): the bookmarklet (a few fixed lines, see bookmarklet.ts)
// opens Pocket Parcels, Parcels sends this file back, and the bookmarklet
// runs it. So what is here is always the version of the Parcels that is
// asked, and the bookmark never has to be dragged again.
//
// It takes from AliExpress only what is data, never what is wording:
//
//  1. The orders the page holds. The orders page is a React app fed by
//     mtop.aliexpress.trade.buyer.order.list; each order card is rendered
//     from an object with orderId, orderLines[].itemTitle, storeName,
//     totalPriceText, currencyCode. Those objects are read where they are:
//     in the page's component tree, and in the first answer the page keeps
//     (window.__INIT_DATA_CALLBACK__). If neither is there (a redesign, the
//     phone site), the order numbers are read off the page by their shape:
//     a run of 15 to 19 digits, or orderId= in a link.
//  2. Each order's tracking number, asked for the way AliExpress's own
//     pages ask: window.lib.mtop.request to mtop.ae.ld.querydetail (the
//     tracking page's call; the number is mailNo), else to
//     mtop.aliexpress.trade.buyer.order.detail with channel "tracking" (the
//     orders page's own "Track" pop-up; the number is trackingNumber).
//
// Nothing is read from labels, states or buttons' words, so the language
// AliExpress speaks and the names it gives things do not matter. Only what
// is found leaves the page, and only to the Pocket Parcels that sent this.
//
// port: { post(message), on(handler), origin }.

var W = window, D = document
var ORDER = /^\d{12,20}$/
var ITEM_LINK = /\/item\/\d+/
var ORDER_LINK = /(?:trade)?order_?ids?=(\d{12,20})/i

function isObj(v) { return v !== null && typeof v === 'object' }
function str(v) { return typeof v === 'string' ? v : typeof v === 'number' ? String(v) : '' }
function plain(v) { return str(v).replace(/<[^>]*>/g, ' ').replace(/\s+/g, ' ').trim() }

// ---- what AliExpress knows of the person's settings (its own cookie) ----
function cookiePart(key) {
  var m = /(?:^|;\s*)aep_usuc_f=([^;]*)/.exec(D.cookie || '')
  if (!m) return ''
  var r = new RegExp('(?:^|&)' + key + '=([^&]*)').exec(m[1])
  return r ? r[1] : ''
}

// ---- a moment given as a number, among an object's own fields ----
function momentIn(o) {
  var now = Date.now() + 864e5
  for (var k in o) {
    if (!/date|time|gmt/i.test(k)) continue
    var n = typeof o[k] === 'number' ? o[k] : /^\d{10,13}$/.test(o[k]) ? Number(o[k]) : 0
    if (n > 1262304000 && n < 1e11) n *= 1000
    if (n > 1262304000000 && n < now) return n
  }
  return 0
}

// ---- a day as it is written, in whatever language. The browser knows the
// month names of every language (Intl), so none are listed here: the names
// are made for the language of the page, of AliExpress's setting and of the
// browser, and looked for in the text. ----
function locales() {
  var out = []
  ;[D.documentElement.lang, cookiePart('b_locale').replace('_', '-'), navigator.language].concat(navigator.languages || [], ['en']).forEach(function (l) {
    if (!l) return
    try { l = Intl.getCanonicalLocales(l)[0] } catch (e) { return }
    ;[l, l.split('-')[0]].forEach(function (x) { if (out.indexOf(x) < 0) out.push(x) })
  })
  return out
}
var monthTable = null
function months() {
  if (monthTable) return monthTable
  monthTable = []
  locales().forEach(function (loc) {
    // each month alone and as it is written next to a day (many languages
    // change its ending there), long and short
    ;[{ month: 'long' }, { month: 'short' }, { month: 'long', day: 'numeric' }, { month: 'short', day: 'numeric' }].forEach(function (opt) {
      try {
        opt.timeZone = 'UTC'
        var f = new Intl.DateTimeFormat(loc, opt)
        for (var m = 0; m < 12; m++) f.formatToParts(new Date(Date.UTC(2021, m, 15))).forEach(function (part) {
          var name = part.value.toLowerCase().replace(/\.$/, '')
          if (part.type === 'month' && !/\d/.test(name) && name.length >= (/^[a-z]+$/.test(name) ? 3 : 2)) monthTable.push([name, m + 1])
        })
      } catch (e) { /* a language this browser does not know */ }
    })
  })
  monthTable.sort(function (a, b) { return b[0].length - a[0].length })
  return monthTable
}
// does this language write the day before the month, in numbers?
function dayFirst() {
  try {
    var parts = new Intl.DateTimeFormat(locales()[0], { timeZone: 'UTC' }).formatToParts(new Date(Date.UTC(2021, 10, 25))).filter(function (x) { return x.type === 'day' || x.type === 'month' })
    return !(parts[0] && parts[0].type === 'month')
  } catch (e) { return true }
}
function iso(y, m, d) {
  var t = new Date(Date.UTC(y, m - 1, d))
  if (!(m >= 1 && m <= 12 && d >= 1 && d <= 31) || t.getUTCMonth() !== m - 1 || t.getTime() > Date.now() + 2 * 864e5) return ''
  return y + '-' + pad(m) + '-' + pad(d)
}
function dayOf(text) {
  var t = String(text || '').toLowerCase().replace(/\d{1,2}:\d{2}(:\d{2})?/g, ' ')
  if (!t || t.length > 200) return ''
  var raw = t.match(/\d+/g) || [], yi = -1
  for (var i = 0; i < raw.length; i++) if (raw[i].length === 4 && +raw[i] >= 2005 && +raw[i] <= 2100) { yi = i; break }
  if (yi < 0) return ''
  var y = +raw[yi]
  var small = function (v) { return v !== undefined && v.length <= 2 }
  // a month by its name, and the day next to it
  // (first as a word of its own; then glued to a word before it, as Hebrew writes "in December")
  var table = months()
  for (var pass = 0; pass < 2; pass++) for (var k = 0; k < table.length; k++) {
    var at = t.indexOf(table[k][0])
    if (at < 0 || pass === 0 && at > 0 && /\p{L}/u.test(t[at - 1])) continue
    var d = small(raw[yi - 1]) ? raw[yi - 1] : small(raw[yi + 1]) ? raw[yi + 1] : ''
    return d ? iso(y, table[k][1], +d) : ''
  }
  // all in numbers: the year first (2026-11-30, 2026年11月30日), else the two before it
  if (small(raw[yi + 1]) && small(raw[yi + 2]) && !small(raw[yi - 1])) return iso(y, +raw[yi + 1], +raw[yi + 2])
  if (!small(raw[yi - 1]) || !small(raw[yi - 2])) return ''
  var a = +raw[yi - 2], b = +raw[yi - 1]
  if (a > 12) return iso(y, b, a)
  if (b > 12) return iso(y, a, b)
  return dayFirst() ? iso(y, b, a) : iso(y, a, b)
}
function pad(n) { return (n < 10 ? '0' : '') + n }

// ---- codes: the values AliExpress's systems use for states and buttons
// (FINISH, WAIT_BUYER_ACCEPT_GOODS, TRACKING…), the same in every language.
// What a code means is decided in Parcels (track/aliexpress.go); here they
// are only gathered, with where they were found for the report. ----
var CODE = /^[A-Z][A-Z0-9]*(_[A-Z0-9]+)*$/
var NOT_CODE_KEY = /zip|post|phone|mobile|country|province|city|addr|name|title|nick|mail|currency|lang|locale|region|site|unit|symbol/i
function codesIn(v, path, out, seen, depth) {
  if (!isObj(v) || depth > 5) return out
  var keys = Array.isArray(v) ? v.slice(0, 20).map(function (_, i) { return i }) : Object.keys(v).slice(0, 80)
  keys.forEach(function (k) {
    var x = v[k], at = Array.isArray(v) ? path : path ? path + '.' + k : String(k)
    if (typeof x === 'string') {
      if (x.length < 4 || x.length > 40 || !CODE.test(x) || /\d{4}/.test(x) || NOT_CODE_KEY.test(String(k))) return
      if (out.indexOf(x) < 0) out.push(x)
      if (seen) { var l = seen[at] || (seen[at] = []); if (l.indexOf(x) < 0 && l.length < 20) l.push(x) }
    } else if (isObj(x) && !/^(orderLines|itemList|skuList|progressNodeList)$/.test(String(k))) codesIn(x, at, out, seen, depth + 1)
  })
  return out
}
var diagCodes = {}, diagStatuses = {}
// each order's lines (ids and quantities) and total, to find what each line cost
var ORDER_LINES = {}

// ---- 1. the orders the page holds ----

// an order as the orders page keeps it: { orderId, orderLines: [...] }
function orderData(v) {
  if (!isObj(v)) return null
  var id = str(v.orderId)
  return ORDER.test(id) && Array.isArray(v.orderLines) ? v : null
}

function fromData(d, src) {
  var lines = d.orderLines.filter(isObj)
  var buttons = Array.isArray(d.buttons) ? d.buttons.map(function (b) { return isObj(b) ? str(b.type) : '' }).filter(Boolean) : []
  var codes = codesIn(d, '', [], diagCodes, 0)
  // the order's status as a number (utParams.args.orderStatus): sent as a
  // code, and listed in the report with the buttons it comes with, so what
  // each number means can be learnt
  var num = isObj(d.utParams) && isObj(d.utParams.args) ? d.utParams.args.orderStatus : undefined
  if (typeof num === 'number' || /^\d{1,4}$/.test(str(num))) {
    codes.push('ORDER_STATUS_' + num)
    var seenWith = diagStatuses[num] || (diagStatuses[num] = [])
    buttons.forEach(function (b) { if (seenWith.indexOf(b) < 0) seenWith.push(b) })
  }
  // what the order holds, line by line: name, variant, quantity, price of
  // one, picture and link, as the order card has them
  var held = lines.slice(0, 50).map(function (l) {
    var variant = Array.isArray(l.skuAttrs) ? l.skuAttrs.map(function (a) { return isObj(a) ? plain(a.text || a.name) : '' }).filter(Boolean).join(', ') : ''
    return { title: plain(l.itemTitle), variant: variant, quantity: Number(l.quantity) || 1, price: plain(l.itemPriceText), image: str(l.itemImgUrl), url: str(l.itemDetailUrl), product_id: str(l.productId), sku_id: str(l.skuId), line_id: str(l.orderLineId) }
  }).filter(function (l) { return l.title })
  ORDER_LINES[str(d.orderId)] = { lines: held, total: cents(plain(d.totalPriceText)) }
  return {
    lines: held,
    order_number: str(d.orderId), title: plain(lines[0] && lines[0].itemTitle), items: lines.length, store: plain(d.storeName),
    total: plain(d.totalPriceText), currency: str(d.currencyCode), date: plain(d.orderDateText), day: dayOf(d.orderDateText), ordered_ms: momentIn(d), buttons: buttons, codes: codes.slice(0, 60), src: src,
  }
}

function fiberOf(el) {
  for (var k in el) if (k.indexOf('__reactFiber$') === 0 || k.indexOf('__reactInternalInstance$') === 0) return el[k]
  return null
}

// every order object in the page's component trees, in the order they show
function ordersInTree(diag) {
  var out = [], seen = {}, roots = [], met = new WeakSet()
  var els = D.body.getElementsByTagName('*')
  for (var i = 0; i < els.length && i < 30000; i++) {
    var f = fiberOf(els[i])
    while (f && !met.has(f)) { met.add(f); if (!f.return) roots.push(f); f = f.return }
  }
  if (!roots.length) return out
  diag.react = true
  function take(d) {
    if (!d || seen[d.orderId]) return
    seen[d.orderId] = 1
    if (!diag.sample) diag.sample = shape(d, 0)
    out.push(fromData(d, 'page data'))
  }
  var n = 0
  roots.forEach(function (root) {
    var stack = [root]
    while (stack.length && n++ < 600000) {
      var f = stack.pop()
      if (f.sibling) stack.push(f.sibling)
      if (f.child) stack.push(f.child)
      var p = f.memoizedProps
      if (!isObj(p) || Array.isArray(p)) continue
      // the order is the props themselves, or one of them, or its "fields"
      take(orderData(p))
      var c = 0
      for (var k in p) {
        if (c++ > 40) break
        var v = p[k]
        if (!isObj(v) || k === 'children') continue
        take(orderData(v) || orderData(v.fields))
      }
    }
  })
  return out
}

// the orders in the first answer the page got and keeps for its own scripts
function ordersInFirstAnswer(diag, done) {
  var out = [], fired = false
  function end() { if (!fired) { fired = true; done(out) } }
  if (typeof W.__INIT_DATA_CALLBACK__ !== 'function') return end()
  setTimeout(end, 1500)
  try {
    W.__INIT_DATA_CALLBACK__(function (r) {
      try {
        var data = r && r.data && r.data.data
        if (isObj(data)) {
          diag.first_answer = true
          for (var k in data) {
            var d = isObj(data[k]) ? orderData(data[k].fields) : null
            if (!d) continue
            if (!diag.sample) diag.sample = shape(d, 0)
            out.push(fromData(d, 'first answer'))
          }
          for (var h in data) if (isObj(data[h]) && isObj(data[h].fields) && data[h].fields.statusTabList) diag.tabs = shape(data[h].fields.statusTabList, 0, 'statusTabList')
        }
      } catch (e) { diag.first_answer_error = String(e) }
      end()
    }, end)
  } catch (e) { end() }
}

// the order numbers the page shows, by their shape, each with its box
function ordersOnPage() {
  function ids(t) {
    var m = (t || '').match(/\d+/g) || [], o = []
    m.forEach(function (v) { if (v.length >= 15 && v.length <= 19 && o.indexOf(v) < 0) o.push(v) })
    return o
  }
  function all(e) {
    var o = ids(e.innerText)
    ;[].forEach.call(e.querySelectorAll('a[href]'), function (a) { var m = ORDER_LINK.exec(a.href); if (m && o.indexOf(m[1]) < 0) o.push(m[1]) })
    return o
  }
  var out = [], seen = {}, els = D.body.querySelectorAll('*')
  for (var i = 0; i < els.length; i++) {
    var e = els[i], id = null
    if (e.tagName === 'A') { var lm = ORDER_LINK.exec(e.href || ''); if (lm) id = lm[1] }
    if (!id) {
      if (e.children.length > 2 || /^(SCRIPT|STYLE|NOSCRIPT|TEMPLATE)$/.test(e.tagName)) continue
      var t = e.textContent || ''
      if (t.length > 80) continue
      var m = ids(t)
      if (m.length !== 1) continue
      id = m[0]
    }
    if (seen[id]) continue
    seen[id] = 1
    // the biggest box around it that holds no other order
    var c = e
    while (c.parentElement && c.parentElement !== D.body) {
      var p = c.parentElement
      if (all(p).some(function (x) { return x !== id })) break
      c = p
    }
    // the thing ordered: the words of a link to an item's page
    var title = ''
    ;[].forEach.call(c.querySelectorAll('a[href]'), function (a) {
      var w = plain(a.textContent || a.getAttribute('title') || '')
      if (ITEM_LINK.test(a.href) && w.length > title.length) title = w
    })
    if (!title) [].forEach.call(c.querySelectorAll('img[alt]'), function (im) { var w = plain(im.alt); if (w.length > title.length && w.length > 12) title = w })
    // the day it was ordered: the first line of the box that reads as a day
    var text = (c.innerText || '').slice(0, 6000), day = ''
    text.split('\n').some(function (line) { day = dayOf(line); return !!day })
    out.push({ order_number: id, title: title, day: day, card: text, src: 'page text' })
  }
  return out
}

// ---- a value's structure without what it says: field names, kinds of
// values, and codes (UPPER_CASE words, short values of type/status/code
// fields). It goes into the report a person can copy when something reads
// wrong, so the reader can be fitted without their orders being sent. ----
function isCode(k, x) {
  if (typeof x !== 'string' || x.length < 2 || x.length > 40 || !/^[A-Za-z][A-Za-z0-9_]*$/.test(x) || /\d{4}/.test(x)) return false
  if (/zip|post|phone|mobile|country|province|city|addr|name|title|nick|mail|id$/i.test(k)) return false
  return /^[A-Z0-9]+(_[A-Z0-9]+)+$/.test(x) || /(type|code|status|state|tab|tag|scene|node|channel)$/i.test(k)
}

function shape(v, depth, key) {
  if (v === null || v === undefined) return null
  if (typeof v === 'boolean') return 'yes/no'
  if (typeof v === 'number') return v > 1262304000000 && v < 4102444800000 ? 'moment' : 'number'
  if (typeof v === 'string') {
    if (isCode(key || '', v)) return v
    if (/^\d+$/.test(v)) return v.length + ' digits'
    if (/^(https?:)?\/\//.test(v)) return 'link'
    return 'text ' + v.length
  }
  if (depth > 9) return '…'
  if (Array.isArray(v)) return v.length ? [shape(v[0], depth + 1, key), '× ' + v.length] : []
  var o = {}, n = 0
  for (var k in v) {
    if (n++ > 70) { o['…'] = 'more'; break }
    o[k.replace(/\d{6,}/g, function (m) { return '<' + m.length + ' digits>' })] = shape(v[k], depth + 1, k)
  }
  return o
}

// ---- 2. each order's tracking number, asked as AliExpress's pages ask ----

function mtop(api, data) {
  return new Promise(function (resolve, reject) {
    // AliExpress's helper has its own time limit; this one is for when it never answers at all
    setTimeout(function () { reject({ ret: ['no answer in 20 seconds'] }) }, 20000)
    try {
      W.lib.mtop.request({ api: api, type: 'GET', v: '1.0', needLogin: true, timeout: 15000, dataType: 'originaljsonp', data: data }).then(resolve, reject)
    } catch (e) { reject(e) }
  })
}

function why(e) {
  if (isObj(e) && Array.isArray(e.ret)) return e.ret.join(', ').slice(0, 200)
  if (isObj(e) && e.message) return String(e.message).slice(0, 200)
  return String(e).slice(0, 200)
}

function steps(list) {
  var out = []
  if (!Array.isArray(list)) return out
  list.slice(0, 40).forEach(function (d) {
    if (!isObj(d)) return
    var ms = typeof d.time === 'number' ? d.time : /^\d{10,13}$/.test(d.time) ? Number(d.time) : 0
    if (ms > 0 && ms < 1e11) ms *= 1000
    var rich = Array.isArray(d.nodeDescRichTextList) && isObj(d.nodeDescRichTextList[0]) ? d.nodeDescRichTextList[0].richText : ''
    var text = plain(d.trackingDetailDesc) || plain(rich) || plain(d.trackingName) || plain(d.nodeDesc)
    if (ms && text) out.push({ ms: ms, text: text.slice(0, 300), place: plain(d.detailedLocation).slice(0, 120) })
  })
  return out
}

// every value of a field with one of these names, anywhere in an answer
function fieldsNamed(v, names, out, depth) {
  if (!isObj(v) || depth > 12) return out
  for (var k in v) {
    var x = v[k]
    if (names.indexOf(k) >= 0 && (typeof x === 'string' || typeof x === 'number') && String(x).length >= 6 && String(x).length <= 40) { if (out.indexOf(String(x)) < 0) out.push(String(x)) }
    else if (isObj(x)) fieldsNamed(x, names, out, depth + 1)
  }
  return out
}

var NUMBER_FIELDS = ['mailNo', 'trackingNumber', 'logisticsNo']

// the tracking page's data: data.module.trackingDetailLineList[].mailNo
function packagesOfTracking(r) {
  var mod = r && r.data && r.data.module, out = []
  var lines = isObj(mod) && Array.isArray(mod.trackingDetailLineList) ? mod.trackingDetailLineList : []
  lines.forEach(function (l) {
    if (!isObj(l) || !str(l.mailNo)) return
    var partner = isObj(l.logisticsCpInfo) ? plain(l.logisticsCpInfo.cpName) : '', service = plain(l.logisticsCarrierName)
    // the codes of its latest step (not of the whole bar of steps, which
    // also names the ones still to come)
    var latest = null
    if (Array.isArray(l.detailList)) l.detailList.forEach(function (x) { if (isObj(x) && (!latest || Number(x.time) > Number(latest.time))) latest = x })
    var codes = latest ? codesIn(latest, 'step', [], null, 0).filter(function (c) { return !/^(PROGRESS|NORMAL)$/.test(c) }) : []
    if (latest && isObj(latest.latestNodeResourceInfoDTO) && isObj(latest.latestNodeResourceInfoDTO.latestNodeProgressBarDTO)) {
      var cur = latest.latestNodeResourceInfoDTO.latestNodeProgressBarDTO.currentNode
      if (typeof cur === 'string' && CODE.test(cur) && codes.indexOf(cur) < 0) codes.push(cur)
    }
    codes.forEach(function (c) { var at = diagCodes['package step'] || (diagCodes['package step'] = []); if (at.indexOf(c) < 0 && at.length < 30) at.push(c) })
    // the products in this package (an order can come in several)
    var products = Array.isArray(l.packageItemList) ? l.packageItemList.map(function (x) { return isObj(x) ? str(x.itemId || x.productId) : '' }).filter(Boolean).slice(0, 50) : []
    out.push({ number: str(l.mailNo), service: service && partner && service !== partner ? service + ' (' + partner + ')' : service || partner, codes: codes.slice(0, 30), items: products, events: steps(l.detailList) })
  })
  if (!out.length) fieldsNamed(r && r.data, NUMBER_FIELDS, [], 0).forEach(function (n) { out.push({ number: n, service: '', events: [] }) })
  return out
}

// the orders page's "Track" pop-up: data.data[detail_logistic_package_block…].fields.packageInfoList[].trackingNumber
function packagesOfDetail(r) {
  var data = r && r.data && r.data.data, out = []
  if (isObj(data)) for (var k in data) {
    if (k.indexOf('detail_logistic_package_block') < 0 || !isObj(data[k]) || !isObj(data[k].fields)) continue
    var list = data[k].fields.packageInfoList
    if (Array.isArray(list)) list.forEach(function (p) { if (isObj(p) && str(p.trackingNumber)) out.push({ number: str(p.trackingNumber), service: '', events: [] }) })
  }
  if (!out.length) fieldsNamed(r && r.data, NUMBER_FIELDS, [], 0).forEach(function (n) { out.push({ number: n, service: '', events: [] }) })
  return out
}

function trackOne(order, diag) {
  var region = cookiePart('region') || 'US'
  if (region === 'CN') region = 'US'
  var locale = cookiePart('b_locale') || 'en_US'
  var off = -new Date().getTimezoneOffset(), abs = Math.abs(off)
  var zone = /([A-Z]+[+-][0-9]+)/.exec(new Date().toString())
  return mtop('mtop.ae.ld.querydetail', {
    tradeOrderId: order, terminalType: 'PC', needPageDisplayInfo: true, timeZone: 'GMT' + (off >= 0 ? '+' : '-') + pad(Math.floor(abs / 60)) + ':' + pad(abs % 60),
    _lang: (locale.split('_')[0] || 'en') + '_' + region, _currency: cookiePart('c_tp') || 'USD',
  }).then(function (r) {
    var packages = packagesOfTracking(r)
    if (!diag.tracking || packages.length && !diag.tracking_found) { diag.tracking = shape(r && r.data, 0); diag.tracking_found = packages.length > 0 }
    // an answer of another make than the tracking page's: ask the other way
    if (!packages.length && !(r && r.data && isObj(r.data.module))) throw { ret: ['no module in the answer'] }
    return { order_number: order, packages: packages, via: 'tracking' }
  }).catch(function (first) {
    if (stops(why(first))) return { order_number: order, packages: [], error: why(first) }
    return mtop('mtop.aliexpress.trade.buyer.order.detail', { tradeOrderId: order, timeZone: zone ? zone[1] : undefined, clientPlatform: 'pc', channel: 'tracking', shipToCountry: region, _lang: locale }).then(function (r) {
      if (!diag.detail) diag.detail = shape(r && r.data, 0)
      return { order_number: order, packages: packagesOfDetail(r), via: 'order' }
    }).catch(function (second) {
      return { order_number: order, packages: [], error: why(first) + ' / ' + why(second) }
    })
  })
}

// ---- 3. what each line of an order cost, after coupons ----
// The orders page gives each line's price before coupons and the order's
// total after them. The order's details answer holds the lines again: the
// objects that name a line's id are that line, and a money field of theirs
// whose values add up to the order's total is what each line cost. No
// field is named here: the one that adds up is taken, and the report says
// which fields there were.

// an amount of money written as a price ("CA$3.05", "3,05 $CA", "US $1.25",
// "1.234,56 €") in cents; null for anything else
function cents(s) {
  s = str(s).trim()
  if (!s || s.length > 30 || /^\d+$/.test(s) || !/\d/.test(s) || /[a-z]{4,}/i.test(s) || /[-:\/%]/.test(s)) return null
  var m = /(\d[\d\s.,\u00a0\u202f']*)/.exec(s)
  if (!m) return null
  var n = m[1].replace(/[\s\u00a0\u202f']/g, '').replace(/[.,]$/, '')
  var dec = /[.,](\d{1,2})$/.exec(n)
  var whole = (dec ? n.slice(0, -dec[0].length) : n).replace(/[.,]/g, '')
  if (!/^\d{1,9}$/.test(whole)) return null
  return Number(whole) * 100 + (dec ? Number((dec[1] + '0').slice(0, 2)) : 0)
}

var PRICE_KEY = /price|amount|fee|pay|cost|total|money/i

// the money fields of a line's object, by path, down a few levels
function moneyOf(v, path, out, depth, lineIds) {
  if (!isObj(v) || depth > 3) return out
  for (var k in v) {
    var x = v[k], p = path ? path + '.' + k : k
    // a price shows its money ("$", "€", "CA$", "zł") or sits under a price-like name
    if (typeof x === 'string') { var c = cents(x); if (c !== null && (/[^\d\s.,'\u00a0\u202f]/.test(x) || PRICE_KEY.test(k))) out[p] = c }
    else if (typeof x === 'number' && PRICE_KEY.test(k) && x >= 0 && x < 1e7) out[p + ' (number)'] = Math.round(x * 100)
    else if (isObj(x) && !Array.isArray(x) && !namesLine(x, lineIds)) moneyOf(x, p, out, depth + 1, lineIds)
  }
  return out
}

// which of the lines an object names among its own fields
function namesLine(v, lineIds) {
  for (var k in v) { var s = str(v[k]); if (s && lineIds[s] !== undefined) return lineIds[s] + 1 }
  return 0
}

function linePrices(order) {
  var known = ORDER_LINES[order]
  if (!known || known.lines.length < 2 || known.total === null) return Promise.resolve(null)
  var lineIds = {}
  known.lines.forEach(function (l, i) { [l.line_id, l.sku_id].forEach(function (id) { if (id && id.length >= 6) lineIds[id] = i }) })
  // a product id names its line only when no other line has the same product
  known.lines.forEach(function (l, i) { if (l.product_id && known.lines.filter(function (x) { return x.product_id === l.product_id }).length === 1 && lineIds[l.product_id] === undefined) lineIds[l.product_id] = i })
  var region = cookiePart('region') || 'US', locale = cookiePart('b_locale') || 'en_US'
  var zone = /([A-Z]+[+-][0-9]+)/.exec(new Date().toString())
  return mtop('mtop.aliexpress.trade.buyer.order.detail', { tradeOrderId: order, timeZone: zone ? zone[1] : undefined, clientPlatform: 'pc', channel: 'tracking', shipToCountry: region === 'CN' ? 'US' : region, _lang: locale }).then(function (r) {
    // every object naming exactly one line, with its money fields
    var per = known.lines.map(function () { return {} }), met = new WeakSet()
    ;(function walk(v, depth) {
      if (!isObj(v) || depth > 14 || met.has(v)) return
      met.add(v)
      var at = Array.isArray(v) ? 0 : namesLine(v, lineIds)
      if (at) { var f = moneyOf(v, '', {}, 0, lineIds); for (var k in f) if (per[at - 1][k] === undefined) per[at - 1][k] = f[k] }
      for (var key in v) walk(v[key], depth + 1)
    })(r && r.data, 0)
    // a field every line has whose values add up to the order's total
    var fields = {}, pick = null
    Object.keys(per[0]).forEach(function (k) {
      if (!per.every(function (f) { return f[k] !== undefined })) return
      var sum = 0, times = 0
      per.forEach(function (f, i) { sum += f[k]; times += f[k] * (known.lines[i].quantity || 1) })
      var how = sum === known.total ? 'adds up to the total' : times === known.total ? 'times quantity adds up to the total' : sum < known.total ? 'less than the total' : 'more than the total'
      fields[k] = how
      if (!pick && how.indexOf('adds up') >= 0) pick = { key: k, times: how.indexOf('times') === 0 }
    })
    if (!diag.line_prices) diag.line_prices = { lines: known.lines.length, found: per.map(function (f) { return Object.keys(f).length }), fields: fields, taken: pick ? pick.key : '', answer: shape(r && r.data, 0) }
    if (!pick) return null
    return known.lines.map(function (l, i) { return { product_id: l.product_id, sku_id: l.sku_id, paid: per[i][pick.key] * (pick.times ? (l.quantity || 1) : 1) } })
  }, function (e) {
    if (!diag.line_prices) diag.line_prices = { error: why(e) }
    return null
  })
}

// answers after which asking again would only annoy AliExpress: not signed
// in, or it wants a person to prove they are one
function stops(reason) { return /SESSION|LOGIN|SID_INVALID|AUTH_REJECT|ILLEGAL_ACCESS|USER_VALIDATE|RGV587|punish|FLOW_LIMIT|FAIL_SYS_TOKEN_EMPTY/i.test(reason) }

// ---- a line at the corner of the AliExpress page while it works ----
var box = null
function say(t) {
  if (!t) { if (box) box.remove(); box = null; return }
  if (!box) {
    box = D.createElement('div')
    box.style.cssText = 'position:fixed;z-index:2147483647;right:16px;bottom:16px;max-width:360px;background:#1f2328;color:#fff;font:14px/1.4 system-ui,sans-serif;padding:10px 14px;border-radius:10px;box-shadow:0 6px 24px rgba(0,0,0,.3)'
    D.body.appendChild(box)
  }
  box.textContent = 'Pocket Parcels: ' + t
}

// ---- go ----
var diag = { v: 3, page: location.host + location.pathname, mtop: !!(W.lib && W.lib.mtop && typeof W.lib.mtop.request === 'function'), react: false, first_answer: false }
var busy = false

port.on(function (m) {
  if (!m || m.kind !== 'pocket-parcels-track' || busy) return
  var list = (Array.isArray(m.orders) ? m.orders : []).filter(function (x) { return ORDER.test(x) }).slice(0, 60)
  // orders whose lines' prices after coupons are wanted, asked after the tracking numbers
  var prices = (Array.isArray(m.prices) ? m.prices : []).filter(function (x) { return ORDER.test(x) }).slice(0, 20)
  prices.forEach(function (o) { if (list.indexOf(o) < 0) list.push(o) })
  var tracking = (Array.isArray(m.orders) ? m.orders : []).slice(0, 60)
  if (!diag.mtop) {
    port.post({ kind: 'pocket-parcels-tracking-done', diag: diag, error: 'This AliExpress page has nothing to ask for tracking numbers with. Open My orders on www.aliexpress.com and click the button there.' })
    return
  }
  busy = true
  var k = 0, stopped = ''
  function next() {
    if (k >= list.length) { busy = false; say(''); port.post({ kind: 'pocket-parcels-tracking-done', diag: diag, error: stopped }); return }
    var order = list[k++]
    if (stopped) { port.post({ kind: 'pocket-parcels-tracked', result: { order_number: order, packages: [], error: stopped }, done: k, total: list.length }); return next() }
    say('getting tracking numbers, ' + k + ' of ' + list.length + '…')
    var asked = tracking.indexOf(order) >= 0 ? trackOne(order, diag) : Promise.resolve({ order_number: order, packages: [], prices_only: true })
    asked.then(function (res) {
      if (res.error && stops(res.error)) stopped = res.error
      if (stopped || prices.indexOf(order) < 0) return res
      return new Promise(function (ok) { setTimeout(ok, 300) }).then(function () { return linePrices(order) }).then(function (paid) { if (paid) res.lines_paid = paid; return res })
    }).then(function (res) {
      port.post({ kind: 'pocket-parcels-tracked', result: res, done: k, total: list.length })
      setTimeout(next, 300)
    })
  }
  next()
})

ordersInFirstAnswer(diag, function (first) {
  var tree = []
  try { tree = ordersInTree(diag) } catch (e) { diag.tree_error = String(e) }
  var shown = []
  try { shown = ordersOnPage() } catch (e) { diag.page_error = String(e) }
  // one list. The page's data says which orders there are; what the page
  // shows only fills in a name. Without data, what the page shows is all.
  var orders = [], at = {}
  ;[tree, first].forEach(function (list) {
    list.forEach(function (o) {
      if (at[o.order_number] === undefined) { at[o.order_number] = orders.length; orders.push(o); return }
      var have = orders[at[o.order_number]]
      for (var f in o) if (f !== 'src' && (have[f] === undefined || have[f] === '' || have[f] === 0)) have[f] = o[f]
    })
  })
  var data = orders.length > 0
  shown.forEach(function (o) {
    if (at[o.order_number] !== undefined) { var have = orders[at[o.order_number]]; if (!have.title) have.title = o.title; return }
    if (!data) { at[o.order_number] = orders.length; orders.push(o) }
  })
  // the page of one order (its tracking or details page): its address names it
  var named = ORDER_LINK.exec(location.search)
  if (named && at[named[1]] === undefined && !data) orders.unshift({ order_number: named[1], title: '', src: 'page address' })
  diag.codes = diagCodes
  diag.statuses = diagStatuses
  diag.found = { page_data: tree.length, first_answer: first.length, page_text: shown.length }
  var d = { kind: 'pocket-parcels-orders', v: 3, url: location.href, orders: orders.slice(0, 500), diag: diag }
  // nothing found: send the page's words, so Parcels can say what it got
  if (!orders.length) d.text = (D.body.innerText || '').slice(0, 200000)
  port.post(d)
})
